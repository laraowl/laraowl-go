package laraowl

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/laraowl/laraowl-go/internal/system"
	"github.com/laraowl/laraowl-go/internal/telemetry"
)

func identity() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

var parentPattern = regexp.MustCompile("^00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$")
var methodPattern = regexp.MustCompile("^[A-Z]{1,16}$")

// Start accepts the registered route template, never the request URL.
func (c *Client) Start(method, route, parent string) *Request {
	if strings.Contains(strings.ReplaceAll(route, "?}", "}"), "?") {
		route = "/[unknown]"
	}
	if route == "" || len(route) > 512 || strings.ContainsAny(route, "#\r\n") || strings.Contains(route, "://") {
		route = "/[unknown]"
	}
	if !methodPattern.MatchString(method) {
		method = "OTHER"
	}
	trace, span := strings.ReplaceAll(identity(), "-", ""), strings.ReplaceAll(identity(), "-", "")
	upstream := ""
	if c.config.TrustTraceparent && len(parent) == 55 {
		if m := parentPattern.FindStringSubmatch(parent); m != nil && strings.Trim(m[1], "0") != "" && strings.Trim(m[2], "0") != "" {
			trace, upstream = m[1], m[2]
		}
	}
	if len(span) >= 16 {
		span = span[:16]
	}
	return &Request{client: c, details: record{}, method: method, route: route, trace: trace, span: span, parent: upstream, start: time.Now()}
}

type Request struct {
	details                            record
	client                             *Client
	method, route, trace, span, parent string
	start                              time.Time
	finished                           atomic.Bool
}

func (r *Request) event(kind string, at time.Time) record {
	cfg := r.client.config
	e := record{"t": kind, "v": 1, "event_id": identity(), "event_ns": at.UnixNano(), "timestamp": float64(at.UnixMicro()) / 1e6,
		"service_name": cfg.Service, "sdk": "laraowl-go", "trace_id": r.trace, "span": r.span}
	system.Metadata(e, r.client.server)
	if cfg.Environment != "" {
		e["environment"] = cfg.Environment
	}
	for key, value := range r.client.release {
		e[key] = value
	}
	if r.parent != "" {
		e["parent_span"] = r.parent
	}
	return e
}

// Traceparent connects a trusted downstream service to this request.
func (r *Request) Traceparent() string {
	if len(r.trace) != 32 || len(r.span) != 16 {
		return ""
	}
	return "00-" + r.trace + "-" + r.span + "-01"
}

// Exception records a handled error with an optional reporting stack.
func (r *Request) Exception(class string) { r.ReportError(class, nil, true, nil) }

func (r *Request) Finish(status int) {
	if r.finished.Swap(true) {
		return
	}
	if status == 0 {
		status = http.StatusOK
	}
	e := r.event("request", r.start)
	requestAttributes(e, nil)
	for k, v := range r.details {
		e[k] = v
	}
	e["method"], e["route_path"], e["url"] = r.method, r.route, r.route
	if a, ok := e["_request"].(attrs); ok {
		delete(e, "_request")
		projectRequest(e, a)
	}
	e["duration"], e["status_code"] = time.Since(r.start).Microseconds(), status
	r.client.metrics.Merge(r.trace, r.span, r.parent, e, nil)
	r.client.enqueue(e)
}

func (r *Request) QueueDepth(connection, name string, pending, delayed, reserved int64) {
	if telemetry.Label(connection, "") == "" || telemetry.Label(name, "") == "" || min(pending, delayed, reserved) < 0 {
		return
	}
	e := r.event("queue-depth", time.Now())
	e["payload"] = record{"connection": connection, "queues": []record{{"queue": name, "pending": pending, "delayed": delayed, "reserved": reserved, "total": pending + delayed + reserved}}}
	r.client.enqueue(e)
}
