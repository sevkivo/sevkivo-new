package source

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/delivery-plus/obs-agent/internal/metrics"
	"github.com/delivery-plus/obs-agent/internal/model"
)

// Emit hands one raw line to the pipeline. It returns false when ctx ended
// and the line was not accepted; the tailer then stops without advancing.
type Emit func(ctx context.Context, raw model.Raw) bool

type openMode int

const (
	openInitial openMode = iota // first open: use checkpoint or start_at
	openRetry                   // reopen after an error: continue at the last offset
	openRotated                 // the file was rotated: start at the beginning
)

// state is the tailer's position. Only the tailer goroutine touches it.
type state struct {
	f          *os.File
	ino        uint64
	offset     int64 // just after the last fully consumed line
	saved      int64 // offset last written to the checkpoint store, -1 = none
	lineBytes  int64 // bytes of the line in progress (pending or being discarded)
	pending    []byte
	discarding bool // current line exceeded MaxLineBytes; skip until newline
}

func (s *state) close() {
	if s.f != nil {
		s.f.Close()
		s.f = nil
	}
	s.pending = s.pending[:0]
	s.discarding = false
	s.lineBytes = 0
}

type tailer struct {
	c            container
	startAt      string // "end" or "beginning"; only used by the first open
	pollInterval time.Duration
	maxLine      int
	cp           *Checkpoints
	emit         Emit
	log          *slog.Logger
	linesRead    *metrics.Counter
	tooLong      *metrics.Counter
}

func (t *tailer) run(ctx context.Context) {
	st := &state{saved: -1}
	defer st.close()
	buf := make([]byte, 64*1024)
	mode := openInitial

	for ctx.Err() == nil {
		if st.f == nil {
			if err := t.open(st, mode); err != nil {
				t.log.Debug("cannot open log file", "container", t.c.Name, "path", t.c.LogPath, "err", err)
				if !sleep(ctx, t.pollInterval*4) {
					return
				}
				continue
			}
			mode = openRetry
		}

		// Look for rotation BEFORE draining: whatever was written to the old
		// file before the rename is still read by the drain below.
		rotated := t.rotated(st)
		n, err := t.readAvailable(ctx, st, buf)
		t.save(st)
		if err != nil {
			t.log.Warn("read failed, reopening", "container", t.c.Name, "err", err)
			st.close()
			if rotated {
				// The path already points at a new file: do not carry the old
				// file's offset over to it (openRetry would seek into it).
				st.offset = 0
				mode = openRotated
			}
			if !sleep(ctx, t.pollInterval*4) {
				return
			}
			continue
		}
		if rotated {
			t.log.Debug("log file rotated", "container", t.c.Name)
			st.close()
			st.offset = 0
			mode = openRotated
			continue
		}
		if n == 0 && !sleep(ctx, t.pollInterval) {
			return
		}
	}
}

func (t *tailer) open(st *state, mode openMode) error {
	f, err := os.Open(t.c.LogPath)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	ino := inodeOf(fi)

	var off int64
	switch mode {
	case openRotated:
		off = 0
	case openRetry:
		if st.offset <= fi.Size() {
			off = st.offset
		}
	default: // openInitial
		cp, ok := t.cp.Get(t.c.ID)
		switch {
		case ok && cp.Inode == ino && cp.Offset <= fi.Size():
			off = cp.Offset
		case ok:
			off = 0 // rotated or truncated while the agent was down
		case t.startAt == "end":
			off = fi.Size()
		}
	}
	if off > 0 {
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			f.Close()
			return err
		}
	}
	st.f, st.ino, st.offset, st.saved = f, ino, off, -1
	st.pending, st.discarding, st.lineBytes = st.pending[:0], false, 0
	return nil
}

// rotated reports whether the path now points at a different file than the
// one we have open.
func (t *tailer) rotated(st *state) bool {
	cur, err := os.Stat(t.c.LogPath)
	if err != nil {
		return false // gone: keep the open handle until discovery drops us
	}
	mine, err := st.f.Stat()
	if err != nil {
		return false
	}
	return !os.SameFile(cur, mine)
}

// readAvailable reads until EOF, emitting complete lines. It returns the
// number of bytes read, so the caller can tell whether it made progress.
func (t *tailer) readAvailable(ctx context.Context, st *state, buf []byte) (int, error) {
	// Truncated in place (not something Docker does, but cheap to handle).
	if fi, err := st.f.Stat(); err == nil && fi.Size() < st.offset {
		if _, err := st.f.Seek(0, io.SeekStart); err != nil {
			return 0, err
		}
		st.offset, st.saved = 0, -1
		st.pending, st.discarding, st.lineBytes = st.pending[:0], false, 0
	}

	total := 0
	for ctx.Err() == nil {
		n, err := st.f.Read(buf)
		if n > 0 {
			total += n
			if !t.consume(ctx, st, buf[:n]) {
				return total, nil
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return total, nil
			}
			return total, err
		}
		if n == 0 {
			return total, nil
		}
	}
	return total, nil
}

// consume splits chunk into lines. It returns false if emit refused a line
// because ctx ended; the offset then still points at the start of that line.
func (t *tailer) consume(ctx context.Context, st *state, chunk []byte) bool {
	for len(chunk) > 0 {
		i := bytes.IndexByte(chunk, '\n')
		if i < 0 { // no newline yet: keep the partial line for the next read
			st.lineBytes += int64(len(chunk))
			if st.discarding {
				return true
			}
			st.pending = append(st.pending, chunk...)
			if len(st.pending) > t.maxLine {
				st.pending = st.pending[:0]
				st.discarding = true
				t.tooLong.Inc()
			}
			return true
		}

		segment := chunk[:i]
		chunk = chunk[i+1:]
		if st.discarding {
			st.discarding = false
		} else {
			line := segment
			if len(st.pending) > 0 {
				line = append(st.pending, segment...)
			}
			switch {
			case len(line) > t.maxLine:
				t.tooLong.Inc()
			case len(line) > 0:
				data := make([]byte, len(line)) // the read buffer is reused
				copy(data, line)
				raw := model.Raw{
					Source:      "docker-files",
					ContainerID: t.c.ID,
					Line:        data,
					ObservedAt:  time.Now(),
					Meta:        t.c.Meta,
				}
				if !t.emit(ctx, raw) {
					return false
				}
				t.linesRead.Inc()
			}
			st.pending = st.pending[:0]
		}
		st.offset += st.lineBytes + int64(i) + 1
		st.lineBytes = 0
	}
	return true
}

func (t *tailer) save(st *state) {
	if st.f == nil || st.offset == st.saved {
		return
	}
	t.cp.Set(t.c.ID, Checkpoint{Inode: st.ino, Offset: st.offset})
	st.saved = st.offset
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
