package laraowl

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"sync/atomic"
	"testing"
	"time"
)

func TestBatching(t *testing.T) {
	t.Setenv("LARAOWL_TOKEN", "test-token")
	t.Setenv("LARAOWL_SERVER_URL", "")
	t.Setenv("LARAOWL_SERVICE_NAME", "")
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.config.ServerURL != "https://app.laraowl.com/api/records" || c.sender.HTTP.Timeout != 5*time.Second || cap(c.queue) != 5000 {
		t.Fatal("incorrect defaults")
	}
	var active, peak, calls atomic.Int32
	unblock := make(chan struct{})
	c.sender.HTTP.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		n := active.Add(1)
		defer active.Add(-1)
		calls.Add(1)
		if n == 2 && peak.CompareAndSwap(0, n) {
			close(unblock)
		}
		if n > 2 {
			t.Error("exceeded two sends")
		}
		select {
		case <-unblock:
		case <-time.After(3 * time.Second):
			t.Error("sequential")
		}
		gz, err := gzip.NewReader(r.Body)
		if err != nil || r.Header.Get("Content-Encoding") != "gzip" {
			t.Error("not compressed")
			return reply(400)
		}
		defer gz.Close()
		var b struct{ Records []record }
		if json.NewDecoder(gz).Decode(&b) != nil || len(b.Records) != 500 {
			t.Error("wrong batch")
		}
		return reply(200)
	})
	for i := 0; i < 1500; i++ {
		c.Start("GET", "/capacity", "").Finish(200)
	}
	c.Close(context.Background())
	if c.Stats() != (Stats{1500, 0}) || calls.Load() != 3 || peak.Load() != 2 {
		t.Fatal(c.Stats(), calls.Load(), peak.Load())
	}
}

func TestFlushDeadlineAnd415(t *testing.T) {
	c, _ := New(config())
	received := make(chan bool, 1)
	var id string
	c.sender.HTTP.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if id == "" {
			id = r.Header.Get("X-Laraowl-Batch-Id")
			if r.Header.Get("Content-Encoding") != "gzip" {
				t.Error("expected gzip")
			}
			return reply(415)
		}
		body, _ := io.ReadAll(r.Body)
		received <- json.Valid(body) && id == r.Header.Get("X-Laraowl-Batch-Id") && r.Header.Get("Content-Encoding") == ""
		return reply(200)
	})
	start := time.Now()
	for i := 0; i < 100; i++ {
		c.Start("GET", "/capacity", "").Finish(200)
	}
	select {
	case ok := <-received:
		if !ok || time.Since(start) < 900*time.Millisecond {
			t.Error("incorrect fallback or deadline")
		}
	case <-time.After(3 * time.Second):
		t.Error("flush timeout")
	}
	c.Close(context.Background())
}
