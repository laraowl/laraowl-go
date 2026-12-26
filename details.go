package laraowl

import (
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/laraowl/laraowl-go/internal/privacy"
	"github.com/laraowl/laraowl-go/internal/system"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

var safeHeaders = []string{"accept", "content-type", "content-length", "accept-encoding", "content-encoding"}

// HTTPDetails enriches a Laravel server span or standalone request. A negative
// size denotes an unknown length. Never consume a response stream for telemetry.
func HTTPDetails(req *http.Request, headers http.Header, size int64, scope *Request) {
	span := trace.SpanFromContext(req.Context())
	if scope == nil && !span.IsRecording() {
		return
	}
	extra := attrs{}
	if privacy.Capture("IP") {
		host, _, err := net.SplitHostPort(req.RemoteAddr)
		if err != nil {
			host = req.RemoteAddr
		}
		if ip := net.ParseIP(host); ip != nil {
			extra["laraowl.ip"] = ip.String()
		}
	}
	if req.URL != nil {
		if query := privacy.FilteredQuery(req.URL.RawQuery); query != "" && len(query) <= 512 {
			extra["laraowl.query"] = query
		}
	}
	if privacy.Capture("PAYLOAD") {
		for key, vs := range req.PostForm {
			if len(extra) < 18 && len(vs) == 1 && privacy.SafeField(key) && privacy.Scalar(vs[0]) != nil {
				extra["laraowl.payload."+key] = vs[0]
			}
		}
	}
	if scope != nil {
		scope.details["_request"] = extra
	} else {
		for k, v := range extra {
			span.SetAttributes(attribute.String(k, v))
		}
	}
	for key, h := range map[string]http.Header{"headers": req.Header, "response_headers": headers} {
		if !privacy.Capture("HEADERS") {
			break
		}
		values := map[string][]string{}
		for _, name := range safeHeaders {
			if value := privacy.HeaderLabel(name, h.Get(name)); value != "" {
				if scope == nil {
					span.SetAttributes(attribute.String("laraowl."+key+"."+name, value))
				} else {
					values[name] = []string{value}
				}
			}
		}
		if scope != nil {
			scope.details[key] = values
		}
	}
	for name, n := range map[string]int64{"request": req.ContentLength, "response": size} {
		if n < 0 {
			continue
		}
		if scope == nil {
			span.SetAttributes(attribute.Int64("http."+name+".body.size", n))
		} else {
			scope.details[name+"_size"] = n
		}
	}
}

func requestAttributes(e record, a attrs) {
	if n := system.PeakRSS(); n > 0 {
		e["peak_memory_usage"], e["memory_scope"] = n, "process"
	}
	for _, name := range []string{"request", "response"} {
		if n, err := strconv.ParseUint(a["http."+name+".body.size"], 10, 63); err == nil {
			e[name+"_size"] = n
		}
	}
	for _, key := range []string{"headers", "response_headers"} {
		h := map[string][]string{}
		for _, name := range safeHeaders {
			if v := privacy.HeaderLabel(name, a["laraowl."+key+"."+name]); v != "" {
				h[name] = []string{v}
			}
		}
		if len(h) > 0 {
			e[key] = h
		}
	}
}

func projectRequest(e record, a attrs) {
	if privacy.Capture("IP") {
		if ip := net.ParseIP(a["laraowl.ip"]); ip != nil {
			e["ip"] = ip.String()
		}
	}
	if query := privacy.FilteredQuery(a["laraowl.query"]); query != "" {
		e["url"] = e["url"].(string) + "?" + query
	}
	for _, key := range []string{"context", "payload"} {
		if !privacy.Capture(strings.ToUpper(key)) {
			continue
		}
		values := record{}
		for attr, raw := range a {
			if name, ok := strings.CutPrefix(attr, "laraowl."+key+"."); ok && len(values) < 16 && privacy.SafeField(name) {
				if v := privacy.Scalar(raw); v != nil {
					values[name] = v
				}
			}
		}
		if len(values) > 0 {
			e[key] = values
		}
	}
}
