// Package laravel integrates LaraOwl with Laravel Go route middleware.
package laravel

import (
	"context"
	"errors"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"strconv"
	"time"

	laraowl "github.com/laraowl/laraowl-go"
	"github.com/laraowl/laraowl-go/internal/privacy"
	"go.laravel.com/web"
)

type Middleware struct{ Client *laraowl.Client }
type contextKey struct{}

var _ web.Middleware = Middleware{}

// Traceparent returns the current trace context for an explicitly trusted destination.
func Traceparent(ctx context.Context) string {
	if scope, ok := ctx.Value(contextKey{}).(*laraowl.Request); ok {
		return scope.Traceparent()
	}
	return ""
}

// Exception connects a safe, developer-defined error class to the current request.
func Exception(ctx context.Context, class string) {
	if scope, ok := ctx.Value(contextKey{}).(*laraowl.Request); ok {
		scope.Exception(class)
	}
}

func ReportError(ctx context.Context, class string, err error, fields map[string]any) {
	if scope, ok := ctx.Value(contextKey{}).(*laraowl.Request); ok {
		scope.ReportError(class, err, true, fields)
	}
}

func (m Middleware) Handle(r *web.Request, next web.Next) *web.Response {
	if m.Client == nil {
		return next(r)
	}
	scope := m.Client.Start(r.Method, r.Route().URI, r.Header.Get("traceparent"))
	r.Request = r.Request.WithContext(context.WithValue(r.Context(), contextKey{}, scope))
	// A panic must still reach the framework's recovery handler.
	status := 500
	defer func() {
		if v := recover(); v != nil {
			err, _ := v.(error)
			if text, ok := v.(string); ok {
				err = errors.New(text)
			}
			scope.ReportError("Panic", err, false, nil)
			scope.Finish(500)
			panic(v)
		}
		scope.Finish(status)
	}()
	response := next(r)
	if response != nil {
		status = response.Status
		captureDetails(r, response, scope)
	}
	return response
}

// RequestDetails adds sizes and selected headers to the framework's server span.
type RequestDetails struct{}

func (RequestDetails) Handle(r *web.Request, next web.Next) *web.Response {
	clock := &phases{start: time.Now()}
	if privacy.Capture("SECURITY_EVENTS") && privacy.Capture("IP") {
		clock.ip = r.IP()
	}
	r.Request = r.Request.WithContext(context.WithValue(r.Context(), timerKey{}, clock))
	response := next(r)
	if !clock.end.IsZero() {
		trace.SpanFromContext(r.Context()).SetAttributes(attribute.Int64("laraowl.after_middleware", time.Since(clock.end).Microseconds()))
	}
	if response == nil {
		return nil
	}
	// Deferred view rendering can replace Body before Laravel writes it.
	return response.Then(func(req *web.Request, res *web.Response) error {
		captureDetails(req, res, nil)
		return nil
	})
}

func captureDetails(r *web.Request, response *web.Response, scope *laraowl.Request) {
	size := int64(-1)
	switch {
	case r.Method == "HEAD" || response.Status == 204 || response.Status == 304:
		size = 0
	case response.Body != nil:
		size = int64(len(response.Body))
	default:
		if n, err := strconv.ParseInt(response.Header.Get("Content-Length"), 10, 64); err == nil && n >= 0 {
			size = n
		}
	}
	laraowl.HTTPDetails(r.Request, response.Header, size, scope)
}
