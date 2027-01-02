package spool

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/laraowl/laraowl-go/internal/buffer"
)

func Directory(variable, prefix string, scope ...string) (string, error) {
	base := os.Getenv(variable)
	if base == "" {
		return "", nil
	}
	path := Path(base, prefix, scope...)
	if err := os.MkdirAll(path, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("private flow directory required")
	}
	return path, nil
}

type Store struct {
	Path   string
	diskMu sync.Mutex
}

// Only transient failures enter the optional bounded telemetry spool.
// The filename preserves the batch ID across restarts.
func (c *Store) Save(id string, body []byte) bool {
	if c.Path == "" {
		return false
	}
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	entries, err := os.ReadDir(c.Path)
	if err != nil || len(entries) >= 64 {
		return false
	}
	total := int64(len(body))
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			total += info.Size()
		}
	}
	if total > 32<<20 {
		return false
	}
	tmp, err := os.CreateTemp(c.Path, ".batch-")
	if err != nil {
		return false
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(body)
	if err == nil {
		err = tmp.Sync()
	}
	return tmp.Close() == nil && err == nil && os.Rename(tmp.Name(), filepath.Join(c.Path, id+".json")) == nil
}

func (c *Store) Remove(id string) { _ = os.Remove(filepath.Join(c.Path, id+".json")) }

func (c *Store) Replay(send func(string, []byte, int, bool)) {
	files, _ := os.ReadDir(c.Path)
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || len(id) != 36 || strings.Trim(id, "0123456789abcdef-") != "" {
			continue
		}
		info, err := f.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > buffer.MaxBytes+64 {
			continue
		}
		if time.Since(info.ModTime()) >= 24*time.Hour {
			c.Remove(id)
			continue
		}
		body, err := os.ReadFile(filepath.Join(c.Path, f.Name()))
		var b struct{ Records []json.RawMessage }
		if err != nil || json.Unmarshal(body, &b) != nil || len(b.Records) == 0 || len(b.Records) > buffer.MaxRecords {
			continue
		}
		send(id, body, len(b.Records), true)
	}
}

// Path computes the scoped directory without creating it.
func Path(base, prefix string, scope ...string) string {
	return filepath.Join(base, prefix+fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(scope, "\x00")))))
}
