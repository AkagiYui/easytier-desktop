package diagnostics

import (
	"bufio"
	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/domain"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Journal persists already-redacted entries in a fixed-size private rolling log.
type Journal struct {
	mu       sync.Mutex
	dir      string
	maxBytes int64
	backups  int
	file     *os.File
	size     int64
}

// OpenJournal validates every managed path and recovers a bounded recent tail.
func OpenJournal(dir string, maxBytes int64, backups int) (*Journal, []domain.Log, error) {
	if maxBytes < 1024 || maxBytes > 1<<20 || backups < 1 || backups > 8 {
		return nil, nil, errors.New("invalid log policy")
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, nil, e
	}
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() || !configstore.PrivatePermissions(dir, st) {
		return nil, nil, errors.New("unsafe log directory")
	}
	j := &Journal{dir: dir, maxBytes: maxBytes, backups: backups}
	var tail []domain.Log
	for i := backups; i >= 0; i-- {
		p := j.path(i)
		st, e := os.Lstat(p)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || !st.Mode().IsRegular() || !configstore.PrivatePermissions(p, st) || st.Size() > maxBytes {
			return nil, nil, errors.New("unsafe log file")
		}
		f, e := os.Open(p)
		if e != nil {
			return nil, nil, e
		}
		scan := bufio.NewScanner(f)
		scan.Buffer(make([]byte, 1024), 8192)
		for scan.Scan() {
			var entry domain.Log
			if json.Unmarshal(scan.Bytes(), &entry) == nil && len(entry.Message) <= 2048 {
				tail = append(tail, entry)
				if len(tail) > 256 {
					tail = tail[len(tail)-256:]
				}
			}
		}
		e = scan.Err()
		_ = f.Close()
		if e != nil {
			return nil, nil, e
		}
	}
	if e = j.open(); e != nil {
		return nil, nil, e
	}
	return j, tail, nil
}
func (j *Journal) path(index int) string {
	if index == 0 {
		return filepath.Join(j.dir, "events.jsonl")
	}
	return filepath.Join(j.dir, fmt.Sprintf("events.%d.jsonl", index))
}
func (j *Journal) open() error {
	f, e := os.OpenFile(j.path(0), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	st, e := f.Stat()
	if e != nil {
		f.Close()
		return e
	}
	j.file = f
	j.size = st.Size()
	return nil
}
func (j *Journal) rotate() error {
	if e := j.file.Sync(); e != nil {
		return e
	}
	if e := j.file.Close(); e != nil {
		return e
	}
	j.file = nil
	for i := j.backups; i >= 1; i-- {
		src := j.path(i - 1)
		dst := j.path(i)
		if _, e := os.Lstat(src); errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e := os.Rename(src, dst); e != nil {
			return e
		}
	}
	return j.open()
}

// Append writes only bounded product records and propagates full-disk or rotation failures.
func (j *Journal) Append(entry domain.Log) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	b, e := json.Marshal(entry)
	if e != nil {
		return e
	}
	b = append(b, '\n')
	if len(b) > 8192 || int64(len(b)) > j.maxBytes {
		return errors.New("log record exceeds limit")
	}
	if j.file == nil {
		return errors.New("log journal unavailable")
	}
	if j.size+int64(len(b)) > j.maxBytes {
		if e = j.rotate(); e != nil {
			return e
		}
	}
	n, e := j.file.Write(b)
	j.size += int64(n)
	if e != nil {
		return e
	}
	if n != len(b) {
		return errors.New("short log write")
	}
	return j.file.Sync()
}

// Close flushes the current file; persisted files remain bounded for the next Helper.
func (j *Journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.file == nil {
		return nil
	}
	e := j.file.Sync()
	ce := j.file.Close()
	j.file = nil
	if e != nil {
		return e
	}
	return ce
}
