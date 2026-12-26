package transport

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"
	"time"
)

type Sender struct {
	HTTP  *http.Client
	Token string
	plain atomic.Bool
}

func extendedRetry() bool {
	v := os.Getenv("LARAOWL_QUEUE_RETRY")
	return v == "1" || v == "true"
}

// Send returns acknowledgement and whether the failure permits replay.
func (c *Sender) Send(ctx context.Context, url string, raw []byte, id string, telemetry bool) (bool, bool) {
	if id == "" {
		return false, false
	}
	body := raw
	compressed := false
	if telemetry && !c.plain.Load() && len(raw) >= 16384 {
		var buf bytes.Buffer
		w, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		_, err := w.Write(raw)
		if w.Close() == nil && err == nil && buf.Len() < len(raw) {
			body = buf.Bytes()
			compressed = true
		}
	}
	attempts := 3
	if extendedRetry() {
		attempts = 20
	}
	for attempt := 0; attempt < attempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return false, true
		}
		if compressed {
			req.Header.Set("Content-Encoding", "gzip")
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Laraowl-Batch-Id", id)
		res, err := c.HTTP.Do(req)
		delay := time.Duration(attempt+1) * 100 * time.Millisecond
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			res.Body.Close()
			if res.StatusCode == 200 {
				return true, false
			}
			if compressed && res.StatusCode == 415 {
				c.plain.Store(true)
				compressed = false
				body = raw
				attempt--
				continue
			}
			if res.StatusCode != 429 && res.StatusCode != 408 && res.StatusCode < 500 {
				return false, false
			}
			if value := res.Header.Get("Retry-After"); value != "" {
				if seconds, err := strconv.ParseUint(value, 10, 64); err == nil {
					if seconds > 2 && attempts == 3 || seconds > 300 {
						return false, true
					}
					delay = time.Duration(seconds) * time.Second
				} else if date, err := http.ParseTime(value); err == nil {
					delay = time.Until(date)
					if delay > 2*time.Second && attempts == 3 || delay > 5*time.Minute {
						return false, true
					}
				} else {
					return false, true
				}
			}
		}
		if attempt+1 < attempts {
			select {
			case <-ctx.Done():
				return false, true
			case <-time.After(delay):
			}
		}
	}
	return false, true
}
