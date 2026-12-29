package laraowl

import (
	"context"
	"strings"
	"time"

	"github.com/laraowl/laraowl-go/internal/metrics"
	"github.com/laraowl/laraowl-go/internal/privacy"
	"github.com/laraowl/laraowl-go/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type attrs = telemetry.Attributes

// Provider plugs into laravel.Options.TracerProvider. Use it instead of the
// HTTP middleware. The synchronous processor only enqueues in local memory.
func (c *Client) Provider() *sdk.TracerProvider {
	return sdk.NewTracerProvider(sdk.WithSyncer(&exporter{c}))
}

type exporter struct{ client *Client }

func (x *exporter) Shutdown(ctx context.Context) error { return x.client.Close(ctx) }

func (x *exporter) ExportSpans(_ context.Context, spans []sdk.ReadOnlySpan) error {
	for _, s := range spans {
		x.capture(s)
	}
	return nil
}

var stageKeys = []string{"bootstrap", "before_middleware", "action", "render", "after_middleware", "sending", "terminating"}

func outcome(failed bool) string {
	if failed {
		return "failed"
	}
	return "processed"
}

func (x *exporter) capture(s sdk.ReadOnlySpan) {
	sc := s.SpanContext()
	if !sc.IsValid() {
		return
	}
	r := Request{client: x.client, trace: sc.TraceID().String(), span: sc.SpanID().String(), start: s.StartTime()}
	if p := s.Parent(); p.IsValid() {
		r.parent = p.SpanID().String()
	}
	a := telemetry.ReadAttrs(s.Attributes())
	name := s.Name()
	failed := s.Status().Code == codes.Error
	e := r.event("", r.start)
	e["duration"] = max(int64(0), s.EndTime().Sub(r.start).Microseconds())
	e["execution_id"] = r.span
	switch {
	case s.SpanKind() == trace.SpanKindServer && a["http.request.method"] != "":
		requestAttributes(e, a)
		path := a["http.route"]
		if path == "" || strings.Contains(strings.ReplaceAll(path, "?}", "}"), "?") || strings.Contains(path, "://") || strings.ContainsAny(path, "#\r\n") {
			path = "/[unknown]"
		}
		e["t"], e["method"], e["route_path"], e["url"], e["status_code"] = "request", a.Get("http.request.method", "OTHER"), path, path, a.Number("http.response.status_code", 0)
		projectRequest(e, a)
	case s.SpanKind() == trace.SpanKindClient && a["http.request.method"] != "":
		host := a.Get("server.address", "unknown")
		e["t"], e["method"], e["host"], e["url"], e["status_code"] = "outgoing-request", a.Get("http.request.method", "OTHER"), host, host, a.Number("http.response.status_code", 0)
	case strings.HasPrefix(name, "cache."):
		action := telemetry.Label(strings.TrimPrefix(name, "cache."), "operation")
		switch {
		case failed && action == "forget":
			action = "delete-failure"
		case failed && (action == "put" || action == "set"):
			action = "write-failure"
		case failed:
			action = "failed"
		case a["cache.hit"] == "true":
			action = "hit"
		case a["cache.hit"] == "false":
			action = "miss"
		case action == "put" || action == "set":
			action = "write"
		case action == "forget":
			action = "delete"
		}
		e["t"], e["type"], e["store"], e["key"] = "cache-event", action, a.Get("cache.store", "default"), a.Get("cache.key", "[redacted]")
	case a["db.system.name"] != "":
		sql := strings.TrimSpace(a.Get("db.operation.name", "QUERY") + " " + a.Get("db.collection.name", ""))
		e["t"], e["sql"], e["connection"], e["connection_type"] = "query", privacy.QueryShape(a["db.query.text"], sql), a.Get("db.system.name", "default"), a.Get("db.system.name", "default")
	case name == "mail.send":
		e["t"], e["mailer"], e["class"], e["to"], e["failed"] = "mail", a.Get("mail.mailer", "default"), "Mail", a.Number("mail.recipients", 0), failed
	case name == "sms.send" || name == "notification.send":
		e["t"], e["channel"], e["class"], e["failed"] = "notification", a.Get("channel", strings.TrimSuffix(name, ".send")), a.Get("name", "Notification"), failed
	case a["messaging.operation.type"] == "process" || a["messaging.operation.type"] == "publish" || s.SpanKind() == trace.SpanKindConsumer:
		e["t"], e["job_id"], e["queue"], e["connection"], e["name"] = "queued-job", a.Get("messaging.message.id", r.span), a.Get("messaging.destination.name", "default"), a.Get("messaging.system", "default"), telemetry.Label(name, "Job")
		if s.SpanKind() == trace.SpanKindConsumer || a["messaging.operation.type"] == "process" {
			e["t"], e["attempt"], e["attempt_id"], e["status"] = "job-attempt", a.Number("attempt", 1), r.span, outcome(failed)
		}
	case a["process.exit.code"] != "" || a["command"] != "":
		e["t"], e["name"], e["command"], e["exit_code"] = "command", telemetry.Label(name, "Command"), telemetry.Label(name, "Command"), a.Number("process.exit.code", 0)
		if failed && a["process.exit.code"] == "" {
			e["exit_code"] = 1
		}
	case a["task"] != "":
		e["t"], e["name"], e["status"] = "scheduled-task", a.Get("task", "Task"), outcome(failed)
		if a["task.skipped"] == "true" {
			e["status"] = "skipped"
		}
	}
	counts := map[string]int64{}
	for _, event := range s.Events() {
		if k := r.signal(event.Name, telemetry.ReadAttrs(event.Attributes), event.Time); k != "" && !metrics.Ignored(k) {
			if key := metrics.CountKeys[k]; key != "" {
				counts[key]++
			}
		}
	}
	for _, key := range stageKeys {
		if v := a.Number("laraowl."+key, -1); v >= 0 {
			counts[key] += int64(v)
		}
	}
	switch name {
	case "storage.read", "storage.get", "filesystem.read":
		counts["files_read"]++
	case "storage.write", "storage.put", "filesystem.write":
		counts["files_written"]++
	case "model.hydrated", "eloquent.retrieved":
		counts["hydrated_models"]++
	case "model.lazy_load", "eloquent.lazy_load":
		counts["lazy_loads"]++
	case "view.render":
		counts["render"] += e["duration"].(int64)
	}
	if e["t"] == "request" && CaptureUser() {
		if id := a.Get("user.id", a.Get("enduser.id", "")); id != "" && !privacy.Sensitive(id) {
			e["user"] = id
			r.signal("laraowl.user", attrs{"id": id, "name": a["user.name"], "email": a["user.email"]}, r.start)
		}
	}
	x.client.metrics.Merge(r.trace, r.span, r.parent, e, counts)
	if e["t"] != "" {
		x.client.enqueue(e)
	}
}

// signal projects explicit application events and exception events without
// copying free-form messages, stack arguments, SQL literals or arbitrary attributes.
func (r *Request) signal(kind string, a attrs, at time.Time) string {
	e := r.event("", at)
	e["execution_id"] = r.span
	switch kind {
	case "exception":
		class := a.Get("exception.type", "ApplicationError")
		e["t"], e["class"], e["message"], e["handled"] = "exception", class, class, true
	case "laraowl.user":
		if a.Get("id", "") == "" {
			return ""
		}
		e["t"], e["id"], e["name"], e["email"] = "user", a["id"], a["name"], a["email"]
	case "laraowl.custom":
		e["t"], e["name"], e["properties"] = "custom-event", a.Get("name", "Event"), a.Properties()
	case "laraowl.notification":
		e["t"], e["class"], e["channel"], e["failed"] = "notification", a.Get("name", "Notification"), a.Get("channel", "default"), false
	case "laraowl.queued":
		e["t"], e["name"], e["job_id"], e["queue"] = "queued-job", a.Get("name", "Job"), a.Get("id", r.span), a.Get("queue", "default")
	case "laraowl.heartbeat":
		e["t"], e["payload"] = "heartbeat", record{"slug": a.Get("slug", "default"), "interval": max(1, a.Number("interval", 15))}
	case "laraowl.depth":
		n := max(0, a.Number("count", 0))
		e["t"], e["payload"] = "queue-depth", record{"connection": "default", "queues": []record{{"queue": a.Get("queue", "default"), "pending": n, "total": n}}}
	case "laraowl.log":
		e["t"], e["level"], e["message"] = "log", a.Get("level", "info"), a.Get("name", "Log")
	default:
		level := a.Get("level", a.Get("log.severity", ""))
		if level == "" {
			return ""
		}
		e["t"], e["level"], e["message"] = "log", strings.ToLower(level), "[redacted]"
	}
	if e["t"] == "log" && privacy.Capture("LOG_MESSAGES") && kind != "laraowl.log" && len(kind) <= 512 && !privacy.Sensitive(kind) {
		e["message"] = kind
	}
	r.client.enqueue(e)
	return e["t"].(string)
}

// Identify attaches a typed application's authenticated profile to its request span.
// Call this when the framework exposes only a user ID to middleware.
func Identify(ctx context.Context, id, name, email string) {
	if !CaptureUser() || id == "" {
		return
	}
	span := trace.SpanFromContext(ctx)
	span.SetAttributes(attribute.String("user.id", id))
	profile := map[string]any{"t": "user", "id": id, "name": name, "email": email}
	if privacy.User(profile) {
		for _, k := range []string{"name", "email"} {
			if v, ok := profile[k].(string); ok {
				span.SetAttributes(attribute.String("user."+k, v))
			}
		}
	}
}
