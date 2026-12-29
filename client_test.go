package laraowl

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/laraowl/laraowl-go/internal/privacy"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(code int) (*http.Response, error) {
	return &http.Response{StatusCode: code, Header: http.Header{"Retry-After": {"0"}}, Body: http.NoBody}, nil
}

func config() Config {
	return Config{ServerURL: "https://example.invalid/", Token: "test-token", Service: "orders-go", Environment: "testing", Deploy: "r1", TrustTraceparent: true}
}

const upstream = "00-0123456789abcdef0123456789abcdef-1111111111111111-01"

func TestRequestAndRetry(t *testing.T) {
	c, err := New(config())
	if err != nil {
		t.Fatal(err)
	}
	var original, id string
	var records []record
	calls := 0
	c.sender.HTTP.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		batch := r.Header.Get("X-Laraowl-Batch-Id")
		if r.URL.String() != "https://example.invalid/api/records" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("Content-Type") != "application/json" || len(batch) != 36 || strings.Contains(string(raw), "test-token") {
			t.Error("invalid HTTP envelope")
		}
		if calls == 1 {
			original, id = string(raw), batch
			return reply(429)
		}
		if calls == 2 && (string(raw) != original || id != batch) {
			t.Error("retry changed")
		}
		var payload struct{ Records []record }
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Error(err)
		}
		records = append(records, payload.Records...)
		if dir := os.Getenv("OWL_TEST_CAPTURE"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, "go-"+batch+".json"), raw, 0600); err != nil {
				t.Error(err)
			}
		}
		return reply(200)
	})
	header := upstream
	if dir := os.Getenv("OWL_TEST_CAPTURE"); dir != "" {
		data, err := os.ReadFile(filepath.Join(dir, "php.txt"))
		if err != nil {
			t.Fatal(err)
		}
		header = string(data)
	}
	scope := c.Start("GET", "/orders/{id}", header)
	if dir := os.Getenv("OWL_TEST_CAPTURE"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "parent.txt"), []byte(scope.Traceparent()), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scope.Exception("OrderUnavailable")
	scope.Finish(503)
	scope.Finish(200)
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.Stats() != (Stats{2, 0}) || len(records) != 2 || calls < 2 {
		t.Fatal(c.Stats())
	}
	a, b := records[0], records[1]
	if a["t"] != "exception" || b["t"] != "request" || b["status_code"] != float64(503) || a["span"] != b["span"] || a["event_id"] == b["event_id"] || b["trace_id"] != upstream[3:35] || b["parent_span"] != header[36:52] {
		t.Fatal(records)
	}
}

func TestRejectionAndShutdown(t *testing.T) {
	cfg := config()
	cfg.TrustTraceparent = false
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	c.sender.HTTP.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		data, _ := io.ReadAll(r.Body)
		if strings.Contains(string(data), "private") || strings.Contains(string(data), "parent_span") {
			t.Error("unsafe metadata")
		}
		return reply(401)
	})
	c.Start("GET", "/orders/{id}", upstream).Exception("private user@example.com")
	c.Close(context.Background())
	c.Start("GET", "/", upstream).Finish(200)
	c.Close(context.Background())
	if calls != 1 || c.Stats() != (Stats{0, 2}) {
		t.Fatal(calls, c.Stats())
	}
}

func TestOverflowDoesNotBlock(t *testing.T) {
	t.Setenv("LARAOWL_INGEST_BUFFER", "128")
	c, err := New(config())
	if err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	c.sender.HTTP.Transport = roundTrip(func(*http.Request) (*http.Response, error) { <-block; return reply(200) })
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 300; j++ {
				c.Start("POST", "/orders", "").Finish(0)
			}
		}()
	}
	wg.Wait()
	close(block)
	c.Close(context.Background())
	s := c.Stats()
	if s.Sent == 0 || s.Dropped == 0 || s.Sent+s.Dropped != 2400 {
		t.Fatal(s)
	}
}

func TestValidate(t *testing.T) {
	for _, server := range []string{"http://example.com", "https://user:pw@example.com", "https://example.com/?key=bad", "file:///tmp"} {
		cfg := config()
		cfg.ServerURL = server
		if _, err := New(cfg); err == nil {
			t.Error(server)
		}
	}
	c, err := New(config())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	if r := c.Start("GET", "/", "00-00000000000000000000000000000000-1111111111111111-01"); r.parent != "" {
		t.Fatal("invalid parent")
	}
}

func TestPrivateDiagnosticsBeforeQueue(t *testing.T) {
	t.Setenv("LARAOWL_CAPTURE_HEADERS", "false")
	t.Setenv("LARAOWL_CAPTURE_PAYLOAD", "true")
	t.Setenv("LARAOWL_PAYLOAD_FIELDS", "quantity,password,large")
	t.Setenv("LARAOWL_CAPTURE_STACK", "false")
	t.Setenv("LARAOWL_CAPTURE_EXCEPTION_MESSAGES", "false")
	c := &Client{queue: make(chan []byte, 1)}
	c.Start("POST", "/orders", "").ReportError("CheckoutError", io.EOF, true, map[string]any{"quantity": 4, "password": 98, "private": 1, "large": 123456789123})
	var e record
	if err := json.Unmarshal(<-c.queue, &e); err != nil {
		t.Fatal(err)
	}
	if len(e["payload"].(map[string]any)) != 1 || e["stack"] != nil || e["message"] == "EOF" {
		t.Fatal("private context escaped")
	}
	headers := record{"t": "request", "headers": record{"accept": "application/json"}, "response_headers": record{"content-length": "12"}}
	privacy.Prepare(headers)
	if headers["headers"] != nil || headers["response_headers"] != nil {
		t.Fatal("headers escaped")
	}
}

func TestMaskIngestKeys(t *testing.T) {
	token := "owl_ing_" + strings.Repeat("a", 48)
	raw, _ := json.Marshal([]any{map[string]string{"a": "á_" + token + "_prod", "b": "owl_ing_?" + token, "c": "owl_ing_short"}})
	maskIngestKeys(raw)
	if !json.Valid(raw) || strings.Contains(string(raw), token) || !strings.Contains(string(raw), "owl_ing_short") {
		t.Fatal("invalid key masking")
	}
}
func BenchmarkMaskNormalRecord(b *testing.B) {
	raw := []byte(strings.Repeat("orders-service ", 70))
	b.ReportAllocs()
	for b.Loop() {
		maskIngestKeys(raw)
	}
}
