package laraowl

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/laraowl/laraowl-go/internal/metrics"
	"github.com/laraowl/laraowl-go/internal/privacy"
)

func TestParityMetrics(t *testing.T) {
	c := &Client{}
	root := c.Start("GET", "/", "")
	mid := &Request{trace: root.trace, span: "sub", parent: root.span}
	child := &Request{trace: root.trace, span: "leaf", parent: "sub"}
	c.metrics.Merge(child.trace, child.span, child.parent, record{"t": "query"}, nil)
	c.metrics.Merge(mid.trace, mid.span, mid.parent, record{"t": "cache-event"}, map[string]int64{"logs": 2})
	e := record{"t": "request"}
	c.metrics.Merge(root.trace, root.span, root.parent, e, nil)
	if e["queries"] != int64(1) || e["cache_events"] != int64(1) || e["logs"] != int64(2) {
		t.Fatal(e)
	}
	t.Setenv("LARAOWL_SAMPLE_REQUESTS", "0")
	if metrics.Sample(e) {
		t.Fatal("sampling")
	}
	t.Setenv("LARAOWL_KEEP_HTTP_ERRORS", "true")
	e["status_code"] = 500
	if !metrics.Sample(e) {
		t.Fatal("lost error")
	}
	t.Setenv("LARAOWL_CAPTURE_SQL", "true")
	if privacy.QueryShape("select * from users where id = ?", "safe") == "safe" || privacy.QueryShape("select 'private'", "safe") != "safe" {
		t.Fatal("sql")
	}
}

func TestFlowSpoolAndRetry(t *testing.T) {
	t.Setenv("LARAOWL_FLOW_SPOOL", t.TempDir())
	t.Setenv("LARAOWL_QUEUE_RETRY", "true")
	c, err := New(config())
	if err != nil {
		t.Fatal(err)
	}
	c.stopReplay()
	<-c.replayDone
	defer c.Close(context.Background())
	calls := 0
	c.sender.HTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) { calls++; return reply(503) })
	err = c.Flow(context.Background(), FlowEvent{RunID: "one", EventID: "two", Step: "started", OccurredAt: time.Now(), Attempt: 1})
	if err == nil || calls != 20 {
		t.Fatal(err, calls)
	}
	entries, _ := os.ReadDir(c.spool)
	if len(entries) != 1 {
		t.Fatal(entries)
	}
	b, _ := os.ReadFile(c.spool + "/" + entries[0].Name())
	if strings.Contains(string(b), config().Token) {
		t.Fatal("secret persisted")
	}
	c.sender.HTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) { return reply(200) })
	if err = c.ReplayFlows(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries, _ = os.ReadDir(c.spool)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
}

func TestProcessSettings(t *testing.T) {
	t.Setenv("LARAOWL_ENABLED", "false")
	disabled, err := FromEnv()
	if err != nil || disabled.Close(context.Background()) != nil || !disabled.closed {
		t.Fatal("monitoring should be off")
	}
	t.Setenv("LARAOWL_ENABLED", "true")
	t.Setenv("LARAOWL_INGEST_BUFFER", "37")
	t.Setenv("LARAOWL_INGEST_TIMEOUT", "0.75")
	n, timeout := ingestLimits()
	if n != 37 || timeout != 750*time.Millisecond {
		t.Fatal(n, timeout)
	}
	t.Setenv("LARAOWL_CAPTURE_IP", "true")
	t.Setenv("LARAOWL_CAPTURE_CONTEXT", "true")
	t.Setenv("LARAOWL_CAPTURE_QUERY_STRING", "true")
	t.Setenv("LARAOWL_CAPTURE_PAYLOAD", "true")
	t.Setenv("LARAOWL_PAYLOAD_FIELDS", "page,quantity,pin,token,enabled")
	t.Setenv("LARAOWL_REDACT_FIELDS", "PIN")
	t.Setenv("LARAOWL_REDACT_HEADERS", "Accept")
	e := record{"url": "/orders"}
	projectRequest(e, attrs{"laraowl.query": "token=42&page=4&pin=7&debug=1&quantity=secret", "laraowl.ip": "192.0.2.1", "laraowl.context.enabled": "true", "laraowl.payload.pin": "2", "laraowl.payload.quantity": "8"})
	if e["url"] != "/orders?page=4" || e["ip"] != "192.0.2.1" || e["context"].(record)["enabled"] != true || len(e["payload"].(record)) != 1 || e["payload"].(record)["quantity"] != int64(8) || privacy.HeaderLabel("accept", "application/json") != "" {
		t.Fatal(e)
	}
}
