package laraowl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/laraowl/laraowl-go/internal/spool"
)

func diskDirectory(cfg Config, variable, prefix string) (string, error) {
	return spool.Directory(variable, prefix, cfg.ServerURL, cfg.Service, cfg.Environment, cfg.Token)
}

// One private directory per destination. Only the validated flow body is
// persisted. Stable event IDs let the receiver deduplicate crash replays.
func flowDirectory(cfg Config) (string, error) {
	return diskDirectory(cfg, "LARAOWL_FLOW_SPOOL", "go-")
}

func (c *Client) storeFlow(data record) (string, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	file := filepath.Join(c.spool, fmt.Sprintf("%x.json", sha256.Sum256(b)))
	tmp, err := os.CreateTemp(c.spool, ".event-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), file)
	}
	return file, err
}

func (c *Client) sendStored(ctx context.Context, file string, data record) bool {
	if c.post(ctx, strings.TrimSuffix(c.config.ServerURL, "/records")+"/flows/events", data) {
		_ = os.Remove(file)
		return true
	}
	return false
}

// ReplayFlows runs automatically on startup and once a minute. Operators may
// also request a drain after network recovery.
func (c *Client) ReplayFlows(ctx context.Context) error {
	if c.spool == "" {
		return nil
	}
	c.flowMu.Lock()
	defer c.flowMu.Unlock()
	entries, err := os.ReadDir(c.spool)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		file := filepath.Join(c.spool, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > 8192 {
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var data record
		if fmt.Sprintf("%x.json", sha256.Sum256(b)) != entry.Name() || json.Unmarshal(b, &data) != nil || data["service"] != c.config.Service || data["environment"] != c.config.Environment {
			_ = os.Rename(file, file+".invalid")
			continue
		}
		if !c.sendStored(ctx, file, data) {
			return errors.New("flow not acknowledged")
		}
	}
	return nil
}

func (c *Client) replayLoop(ctx context.Context) {
	defer close(c.replayDone)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		_ = c.ReplayFlows(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
