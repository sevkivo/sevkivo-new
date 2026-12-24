package investigator

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Store interface {
	Save(Report) error
	Get(string) (Report, error)
}

type FileStore struct {
	dir string
	mu  sync.Mutex
}

func NewFileStore(dir string) (*FileStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create investigation store: %w", err)
	}
	return &FileStore{dir: dir}, nil
}

func (s *FileStore) Save(report Report) error {
	if !safeIncidentID.MatchString(report.IncidentID) {
		return errors.New("invalid incident ID for persistence")
	}
	data, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode investigation: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, report.IncidentID+".json")
	tmp, err := os.CreateTemp(s.dir, ".investigation-*.tmp")
	if err != nil {
		return fmt.Errorf("create investigation record: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("secure investigation record: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write investigation record: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync investigation record: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close investigation record: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("publish investigation record: %w", err)
	}
	return nil
}

func (s *FileStore) Get(id string) (Report, error) {
	if !safeIncidentID.MatchString(id) {
		return Report{}, os.ErrNotExist
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(filepath.Join(s.dir, id+".json"))
	if err != nil {
		return Report{}, err
	}
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		return Report{}, fmt.Errorf("decode investigation record: %w", err)
	}
	if report.IncidentID != id {
		return Report{}, errors.New("investigation record ID does not match its filename")
	}
	return report, nil
}

func (s *FileStore) RecoverInterrupted() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return fmt.Errorf("read investigation store: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		report, err := s.Get(id)
		if err != nil {
			return fmt.Errorf("recover investigation %q: %w", id, err)
		}
		switch report.Status {
		case "accepted", "collecting_evidence", "analyzing":
			report.Status = "failed"
			report.Phase = "failed"
			report.Errors = append(report.Errors, "Investigation was interrupted by a service restart.")
			report.UpdatedAt = time.Now().UTC()
			if err := s.Save(report); err != nil {
				return fmt.Errorf("persist interrupted investigation %q: %w", id, err)
			}
		}
	}
	return nil
}

func GenerateID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate incident ID: %w", err)
	}
	return "inc-" + strings.ToLower(hex.EncodeToString(b[:])), nil
}
