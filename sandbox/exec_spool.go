package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultExecSpoolTTL      = 7 * 24 * time.Hour
	defaultExecSpoolMaxBytes = 256 << 20
	execSpoolSweepInterval   = time.Minute
)

// execSpool persists completed exec results so a runner process restart can
// still answer a retried tool call with the original result instead of running
// the command a second time. Files are 0600 under
// <dir>/<task-id>/<exec-id>.json and are removed with the task.
type execSpool struct {
	dir      string
	ttl      time.Duration
	maxBytes int64

	mu        sync.Mutex
	lastSweep time.Time
}

type execSpoolEntry struct {
	TaskID      string       `json:"task_id"`
	ExecID      string       `json:"exec_id"`
	CompletedAt time.Time    `json:"completed_at"`
	Response    ExecResponse `json:"response"`
}

func newExecSpool(dir string, ttl time.Duration, maxBytes int64) (*execSpool, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("exec spool directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve exec spool directory: %w", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("create exec spool directory: %w", err)
	}
	if ttl <= 0 {
		ttl = defaultExecSpoolTTL
	}
	if maxBytes <= 0 {
		maxBytes = defaultExecSpoolMaxBytes
	}
	sp := &execSpool{dir: abs, ttl: ttl, maxBytes: maxBytes, lastSweep: time.Now()}
	go sp.sweep()
	return sp, nil
}

func (s *execSpool) path(taskID, execID string) (string, error) {
	if err := ValidateTaskID(taskID); err != nil {
		return "", err
	}
	if !validExecID(execID) {
		return "", fmt.Errorf("%w: invalid exec_id", ErrBadRequest)
	}
	return filepath.Join(s.dir, taskID, execID+".json"), nil
}

func (s *execSpool) load(taskID, execID string, now time.Time) (ExecResponse, bool) {
	if s == nil {
		return ExecResponse{}, false
	}
	p, err := s.path(taskID, execID)
	if err != nil {
		return ExecResponse{}, false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return ExecResponse{}, false
	}
	var entry execSpoolEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return ExecResponse{}, false
	}
	if entry.TaskID != taskID || entry.ExecID != execID {
		return ExecResponse{}, false
	}
	if now.Sub(entry.CompletedAt) >= s.ttl {
		_ = os.Remove(p)
		return ExecResponse{}, false
	}
	return entry.Response, true
}

func (s *execSpool) store(taskID, execID string, resp ExecResponse, now time.Time) error {
	if s == nil {
		return nil
	}
	p, err := s.path(taskID, execID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(execSpoolEntry{
		TaskID: taskID, ExecID: execID, CompletedAt: now, Response: resp,
	})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".exec-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, p); err != nil {
		return err
	}
	s.maybeSweep(now)
	return nil
}

// dropTask removes every remembered result for one task. Callers invoke it
// after the task's container and workspace are deleted.
func (s *execSpool) dropTask(taskID string) {
	if s == nil || ValidateTaskID(taskID) != nil {
		return
	}
	_ = os.RemoveAll(filepath.Join(s.dir, taskID))
}

func (s *execSpool) maybeSweep(now time.Time) {
	s.mu.Lock()
	if now.Sub(s.lastSweep) < execSpoolSweepInterval {
		s.mu.Unlock()
		return
	}
	s.lastSweep = now
	s.mu.Unlock()
	go s.sweep()
}

type spoolFile struct {
	path    string
	modTime time.Time
	size    int64
}

func (s *execSpool) sweep() {
	if s == nil {
		return
	}
	now := time.Now()
	var files []spoolFile
	var total int64
	_ = filepath.WalkDir(s.dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if now.Sub(info.ModTime()) >= s.ttl {
			_ = os.Remove(p)
			return nil
		}
		files = append(files, spoolFile{path: p, modTime: info.ModTime(), size: info.Size()})
		total += info.Size()
		return nil
	})
	if total <= s.maxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, f := range files {
		if total <= s.maxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
}
