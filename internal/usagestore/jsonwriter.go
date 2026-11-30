package usagestore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// JSONWriter appends usage records as JSON Lines (one JSON object per line)
// to a local file. It is safe for concurrent use and survives process restarts
// as long as the file is stored on a persistent volume.
type JSONWriter struct {
	path      string
	file      *os.File
	enc       *json.Encoder
	mu        sync.Mutex
	firstFail atomic.Bool
}

// TakeFirstFailure reports whether this is the first write failure observed.
// It is used by the store to escalate the first error to a visible log level.
func (w *JSONWriter) TakeFirstFailure() bool {
	if w == nil {
		return false
	}
	return w.firstFail.CompareAndSwap(false, true)
}

// NewJSONWriter opens (or creates) the JSON Lines file at path.
func NewJSONWriter(path string) (*JSONWriter, error) {
	path = filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("jsonwriter: create directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("jsonwriter: open file: %w", err)
	}
	return &JSONWriter{
		path: path,
		file: file,
		enc:  json.NewEncoder(file),
	}, nil
}

// Write serializes the record as a single JSON line and appends it to the file.
func (w *JSONWriter) Write(_ context.Context, r Record) error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return fmt.Errorf("jsonwriter: closed")
	}
	r.deriveTPS()
	return w.enc.Encode(r)
}

// PurgeBefore removes records older than cutoff by atomically rewriting the
// JSON Lines file. It returns the number of removed records.
func (w *JSONWriter) PurgeBefore(_ context.Context, cutoff time.Time) (int64, error) {
	if w == nil {
		return 0, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return 0, fmt.Errorf("jsonwriter: closed")
	}
	if err := w.file.Close(); err != nil {
		w.file = nil
		w.enc = nil
		return 0, err
	}
	w.file = nil
	w.enc = nil

	removed, rewriteErr := w.rewriteWithoutOlderThan(cutoff)
	if reopenErr := w.reopenLocked(); reopenErr != nil && rewriteErr == nil {
		rewriteErr = reopenErr
	}
	return removed, rewriteErr
}

func (w *JSONWriter) rewriteWithoutOlderThan(cutoff time.Time) (int64, error) {
	data, err := os.ReadFile(w.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
		data = nil
	}
	cutoffMs := cutoff.UnixMilli()
	kept := make([]byte, 0, len(data))
	var removed int64
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var record Record
		if err := json.Unmarshal(line, &record); err != nil {
			// Keep unreadable lines rather than dropping data silently.
			kept = append(kept, line...)
			kept = append(kept, '\n')
			continue
		}
		if !record.TS.IsZero() && record.TS.UnixMilli() < cutoffMs {
			removed++
			continue
		}
		kept = append(kept, line...)
		kept = append(kept, '\n')
	}
	tmp := w.path + ".tmp"
	if err := os.WriteFile(tmp, kept, 0o644); err != nil {
		return removed, err
	}
	if err := os.Rename(tmp, w.path); err != nil {
		_ = os.Remove(tmp)
		return removed, err
	}
	return removed, nil
}

func (w *JSONWriter) reopenLocked() error {
	file, err := os.OpenFile(w.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	w.file = file
	w.enc = json.NewEncoder(file)
	return nil
}

// Close flushes and closes the underlying file.
func (w *JSONWriter) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
