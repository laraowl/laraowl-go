package laravel

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"time"

	owl "github.com/laraowl/laraowl-go"
	"github.com/laraowl/laraowl-go/internal/privacy"
	framework "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/queue"
	"go.laravel.com/schedule"
	"go.laravel.com/web"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Install once before building the application. Keep existing middleware,
// listeners and error callbacks. Never silently replace an existing provider.
func Install(o *framework.Options, c *owl.Client) error {
	if !owl.Enabled() {
		return nil
	}
	if o == nil || c == nil || o.TracerProvider != nil {
		return errors.New("LaraOwl requires a client and an unused tracer provider slot")
	}
	provider := c.Provider()
	o.TracerProvider = provider
	previous := o.Middleware
	o.Middleware = func(m *framework.Middleware, cfg *config.Config) {
		if previous != nil {
			previous(m, cfg)
		}
		m.Global.Prepend(RequestDetails{})
		if privacy.Capture("SECURITY_EVENTS") && strings.EqualFold(os.Getenv("LARAOWL_DETECT_TOKEN_EXPOSURE"), "true") {
			m.Global.Prepend(exposureGuard{c})
		}
		m.Web.Append(actionTiming{})
		m.API.Append(actionTiming{})
	}
	report := o.Errors.Report
	o.Errors.Report = func(ctx context.Context, err error) {
		c.Report(ctx, err)
		if report != nil {
			report(ctx, err)
		}
	}
	o.Listeners = append(o.Listeners, framework.ListenAtDispatch(TaskStarting), framework.ListenAtDispatch(TaskFailed), framework.ListenAtDispatch(TaskSkipped(provider.Tracer("laraowl"))))
	if privacy.Capture("SECURITY_EVENTS") {
		o.Listeners = append(o.Listeners, framework.ListenAtDispatch(authListener(c)))
		o.Errors.Respond = securityResponder(c, o.Errors.Respond)
	}
	oldSchedule := o.Schedule
	o.Schedule = func(ctx context.Context, s *schedule.Schedule) {
		if oldSchedule != nil {
			oldSchedule(ctx, s)
		}
		if names := os.Getenv("LARAOWL_MONITOR_QUEUES"); names != "" {
			s.Call("laraowl:queue-depth", func(ctx context.Context) error {
				q := queue.From(ctx)
				conn := q.DefaultConnection()
				for _, name := range strings.Split(names, ",") {
					name = strings.TrimSpace(name)
					if name == "" {
						continue
					}
					sizes, ok, err := q.Sizes(ctx, conn, name)
					if err != nil {
						return err
					}
					if ok {
						c.Start("GET", "/", "").QueueDepth(conn, name, sizes.Pending, sizes.Delayed, sizes.Reserved)
					}
				}
				return nil
			}).EveryMinute()
		}
		s.Call("laraowl:dependencies", func(context.Context) error { c.ReportDependencies(); return nil }).Hourly()
		if root := os.Getenv("LARAOWL_AUDIT_ROOT"); root != "" {
			s.Call("laraowl:security-audit", func(ctx context.Context) error {
				cfg := config.From(ctx)
				return c.AuditProject(root, cfg.App.Debug, cfg.Session.Secure == config.SecureAlways)
			}).Hourly()
		}
	}
	return nil
}

type timerKey struct{}
type phases struct {
	securityError atomic.Bool
	start, end    time.Time
	ip            string
}
type actionTiming struct{}

func (actionTiming) Handle(r *web.Request, next web.Next) *web.Response {
	span := trace.SpanFromContext(r.Context())
	if !span.IsRecording() {
		return next(r)
	}
	if clock, ok := r.Context().Value(timerKey{}).(*phases); ok {
		span.SetAttributes(attribute.Int64("laraowl.before_middleware", time.Since(clock.start).Microseconds()))
	}
	start := time.Now()
	defer func() {
		if clock, ok := r.Context().Value(timerKey{}).(*phases); ok {
			clock.end = time.Now()
		}
		span.SetAttributes(attribute.Int64("laraowl.action", time.Since(start).Microseconds()))
		if id := auth.ID(r.Context()); id != "" && owl.CaptureUser() {
			span.SetAttributes(attribute.String("user.id", id))
		}
	}()
	return next(r)
}

// InstallFromEnv starts delivery and hooks shutdown into Laravel's provider.
func InstallFromEnv(options *framework.Options) error {
	c, err := owl.FromEnv()
	if err != nil {
		return err
	}
	if err = Install(options, c); err != nil {
		_ = c.Close(context.Background())
	}
	return err
}
