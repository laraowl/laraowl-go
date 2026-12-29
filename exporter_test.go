package laraowl

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

func TestExportContract(t *testing.T) {
	raw, err := os.ReadFile("testdata/spans.json")
	if err != nil {
		t.Fatal(err)
	}
	type input struct {
		Name, Kind string
		Attrs      map[string]string
		Events     []struct {
			Name  string
			Attrs map[string]string
		}
	}
	var spans []input
	if err = json.Unmarshal(raw, &spans); err != nil {
		t.Fatal(err)
	}
	c, err := New(config())
	if err != nil {
		t.Fatal(err)
	}
	var records []record
	c.sender.HTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		var payload struct{ Records []record }
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		records = append(records, payload.Records...)
		return reply(200)
	})
	provider := c.Provider()
	tr := provider.Tracer("test")
	attributes := func(values map[string]string) []attribute.KeyValue {
		var out []attribute.KeyValue
		for k, v := range values {
			out = append(out, attribute.String(k, v))
		}
		return out
	}
	kinds := map[string]trace.SpanKind{"server": trace.SpanKindServer, "consumer": trace.SpanKindConsumer, "client": trace.SpanKindClient, "internal": trace.SpanKindInternal}
	for _, s := range spans {
		_, sp := tr.Start(context.Background(), s.Name, trace.WithSpanKind(kinds[s.Kind]), trace.WithAttributes(attributes(s.Attrs)...))
		for _, ev := range s.Events {
			sp.AddEvent(ev.Name, trace.WithAttributes(attributes(ev.Attrs)...))
		}
		sp.End()
	}
	if err := c.Audit(SecurityAudit{Hashes: map[string]string{"manifest": strings.Repeat("a", 64)}, SessionSecure: true, Dependencies: 10}); err != nil {
		t.Fatal(err)
	}
	if err := provider.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(records)
	if err != nil || !strings.Contains(string(data), "catalog:42") || strings.Contains(string(data), "SECRET") || len(records) != 17 || c.Stats().Dropped != 0 {
		t.Fatal(err, c.Stats())
	}
	for _, event := range records {
		if event["t"] == "custom-event" {
			props, _ := json.Marshal(event["properties"])
			if string(props) != `{"currency":"USD"}` {
				t.Fatal("unexpected custom properties")
			}
		}
	}
	if dir := os.Getenv("OWL_CONTRACT_RUN"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "go.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFlow(t *testing.T) {
	c, err := New(config())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	defer c.Close(ctx)
	calls := 0
	c.sender.HTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		calls++
		path := strings.TrimPrefix(req.URL.Path, "/api/flows/")
		if path != "events" && path != "health" {
			t.Fatal(path)
		}
		var data record
		if err := json.NewDecoder(req.Body).Decode(&data); err != nil {
			t.Fatal(err)
		}
		if data["service"] != "orders-go" || data["records"] != nil {
			t.Fatal(data)
		}
		if dir := os.Getenv("OWL_CONTRACT_RUN"); dir != "" {
			raw, _ := json.Marshal(data)
			if err := os.WriteFile(filepath.Join(dir, "go-"+path+".flow"), raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
		return reply(200)
	})
	f := FlowEvent{RunID: "test-1", EventID: "go1", Step: "started", TraceID: upstream[3:35], OccurredAt: time.Now(), Attempt: 1}
	if err := c.Flow(ctx, f); err != nil {
		t.Fatal(err)
	}
	f.Step = "bad"
	if c.Flow(ctx, f) == nil || c.FlowHealth(ctx, true) != nil || calls != 2 {
		t.Fatal(calls)
	}
}
