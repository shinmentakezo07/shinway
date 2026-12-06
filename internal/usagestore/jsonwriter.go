package usagestore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	src, errOpen := os.Open(w.path)
	if errOpen != nil {
		if errors.Is(errOpen, os.ErrNotExist) {
			return 0, nil
		}
		return 0, errOpen
	}
	defer src.Close()

	mode := os.FileMode(0o644)
	if info, errStat := src.Stat(); errStat == nil {
		mode = info.Mode().Perm()
	}
	tmp, errCreate := os.CreateTemp(filepath.Dir(w.path), "."+filepath.Base(w.path)+".tmp-*")
	if errCreate != nil {
		return 0, errCreate
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if errChmod := tmp.Chmod(mode); errChmod != nil {
		cleanup()
		return 0, errChmod
	}

	reader := bufio.NewReaderSize(src, 256<<10)
	writer := bufio.NewWriterSize(tmp, 256<<10)
	cutoffMs := cutoff.UnixMilli()
	var removed int64
	for {
		line, errRead := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				keep := true
				var record Record
				if errUnmarshal := json.Unmarshal(trimmed, &record); errUnmarshal == nil {
					if !record.TS.IsZero() && record.TS.UnixMilli() < cutoffMs {
						removed++
						keep = false
					}
				}
				if keep {
					if _, errWrite := writer.Write(line); errWrite != nil {
						cleanup()
						return removed, errWrite
					}
					if line[len(line)-1] != '\n' {
						if errWrite := writer.WriteByte('\n'); errWrite != nil {
							cleanup()
							return removed, errWrite
						}
					}
				}
			}
		}
		if errRead != nil {
			if errors.Is(errRead, io.EOF) {
				break
			}
			cleanup()
			return removed, errRead
		}
	}
	if errFlush := writer.Flush(); errFlush != nil {
		cleanup()
		return removed, errFlush
	}
	if errSync := tmp.Sync(); errSync != nil {
		cleanup()
		return removed, errSync
	}
	if errClose := tmp.Close(); errClose != nil {
		_ = os.Remove(tmpName)
		return removed, errClose
	}
	if errClose := src.Close(); errClose != nil {
		_ = os.Remove(tmpName)
		return removed, errClose
	}
	if errRename := os.Rename(tmpName, w.path); errRename != nil {
		_ = os.Remove(tmpName)
		return removed, errRename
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
