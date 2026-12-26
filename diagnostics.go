package laraowl

import (
	"context"
	"reflect"
	"strings"
	"time"

	"github.com/laraowl/laraowl-go/internal/diagnostics"
	"github.com/laraowl/laraowl-go/internal/privacy"
	"github.com/laraowl/laraowl-go/internal/telemetry"
	"go.opentelemetry.io/otel/trace"
)

// ReportError captures the reporting stack or a recovered panic. Pass only explicitly selected scalar context.
func (r *Request) ReportError(class string, err error, handled bool, fields map[string]any) {
	r.diagnostic(class, err, &handled, fields)
}

func (r *Request) diagnostic(class string, err error, handled *bool, fields map[string]any) {
	if !privacy.Category.MatchString(class) {
		class = "ApplicationError"
	}
	e := r.event("exception", time.Now())
	e["class"], e["message"] = class, class
	if handled != nil {
		e["handled"] = *handled
	}
	if s := diagnostics.Description(err); s != "" {
		e["message"] = s
	}
	if fields != nil && privacy.Capture("PAYLOAD") {
		values := record{}
		for k, v := range fields {
			if len(values) >= 16 {
				break
			}
			if !privacy.SafeField(k) {
				continue
			}
			switch n := v.(type) {
			case bool:
				values[k] = n
			case int, int32, int64:
				value := reflect.ValueOf(n).Int()
				if value > -1000000000 && value < 1000000000 {
					values[k] = value
				}
			case uint, uint32, uint64:
				value := reflect.ValueOf(n).Uint()
				if value < 1000000000 {
					values[k] = value
				}
			}
		}
		e["payload"] = values
	}
	diagnostics.CaptureStack(e)
	r.client.enqueue(e)
}

// Report plugs into Laravel's Errors.Report. Error text respects LARAOWL_CAPTURE_EXCEPTION_MESSAGES.
func (c *Client) Report(ctx context.Context, err error) {
	if err == nil {
		return
	}
	class := telemetry.Label(strings.TrimLeft(reflect.TypeOf(err).String(), "*"), "ApplicationError")
	sc := trace.SpanContextFromContext(ctx)
	if sc.IsValid() {
		if !sc.IsSampled() {
			return
		}
		r := Request{client: c, trace: sc.TraceID().String(), span: sc.SpanID().String()}
		r.diagnostic(class, err, nil, nil)
		return
	}
	c.Start("GET", "/", "").diagnostic(class, err, nil, nil)
}
