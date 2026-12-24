package source

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// Checkpoint is the read position in one container's log file: the offset
// just after the last complete line handed to the pipeline.
type Checkpoint struct {
	Inode  uint64 `json:"inode"`
	Offset int64  `json:"offset"`
}

// Checkpoints persists read positions so a restart resumes where it stopped.
//
// A checkpoint records what was read and passed to the pipeline, not what
// the backend acknowledged. Records still in the queue when the process dies
// are therefore lost (delivery is best-effort, see the architecture notes).
type Checkpoints struct {
	mu    sync.Mutex
	path  string
	m     map[string]Checkpoint
	dirty bool
}

// LoadCheckpoints reads <dir>/checkpoints.json. A missing file is not an
// error. On a corrupt file it returns an empty, usable store together with an
// error the caller should log.
func LoadCheckpoints(dir string) (*Checkpoints, error) {
	c := &Checkpoints{path: filepath.Join(dir, "checkpoints.json"), m: make(map[string]Checkpoint)}
	b, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("read checkpoints: %w", err)
	}
	if err := json.Unmarshal(b, &c.m); err != nil {
		c.m = make(map[string]Checkpoint)
		return c, fmt.Errorf("checkpoint file %s is corrupt, starting without checkpoints: %w", c.path, err)
	}
	return c, nil
}

func (c *Checkpoints) Get(id string) (Checkpoint, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp, ok := c.m[id]
	return cp, ok
}

func (c *Checkpoints) Set(id string, cp Checkpoint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.m[id]; ok && old == cp {
		return
	}
	c.m[id] = cp
	c.dirty = true
}

func (c *Checkpoints) Delete(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[id]; ok {
		delete(c.m, id)
		c.dirty = true
	}
}

// Flush writes the file atomically (temp file, fsync, rename). It does
// nothing when nothing changed.
func (c *Checkpoints) Flush() error {
	c.mu.Lock()
	if !c.dirty {
		c.mu.Unlock()
		return nil
	}
	b, err := json.Marshal(c.m)
	c.dirty = false
	c.mu.Unlock()
	if err != nil {
		return err
	}

	if err := writeAtomic(c.path, b); err != nil {
		c.mu.Lock()
		c.dirty = true
		c.mu.Unlock()
		return fmt.Errorf("write checkpoints: %w", err)
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
