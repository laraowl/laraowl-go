package laravel

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	owl "github.com/laraowl/laraowl-go"
	framework "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/schedule"
	"go.laravel.com/web"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type capture struct{ events []map[string]any }

func (c *capture) RoundTrip(req *http.Request) (*http.Response, error) {
	var data struct{ Records []map[string]any }
	if err := json.NewDecoder(req.Body).Decode(&data); err != nil {
		return nil, err
	}
	c.events = append(c.events, data.Records...)
	return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
}
func mock(t *testing.T) *capture {
	recorder := new(capture)
	old := http.DefaultTransport
	http.DefaultTransport = recorder
	t.Cleanup(func() { http.DefaultTransport = old })
	return recorder
}

func TestHandle(t *testing.T) {
	recorder := mock(t)
	c, err := owl.New(owl.Config{ServerURL: "https://example.invalid", Token: "test", Service: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	r := web.NewRequest(httptest.NewRequest("GET", "/orders/42", nil))
	r.SetRoute(web.Route{URI: "/orders/{id}"})
	want := &web.Response{Status: 503}
	got := (Middleware{Client: c}).Handle(r, func(req *web.Request) *web.Response {
		if len(Traceparent(req.Context())) != 55 {
			t.Error("missing request scope")
		}
		Exception(req.Context(), "OrderUnavailable")
		return want
	})
	if err := c.Close(context.Background()); err != nil || got != want || c.Stats().Sent != 2 || recorder.events[1]["route_path"] != "/orders/{id}" {
		t.Fatal(err, c.Stats())
	}
}

// Exercise Laravel's actual web.Kernel and the SDK exporter without a listener.
func TestFrameworkTrace(t *testing.T) {
	dir := os.Getenv("OWL_FRAMEWORK_RUN")
	cfg := owl.Config{ServerURL: "https://example.invalid", Token: "test", Service: "orders-go", Environment: "staging"}
	header := "00-0123456789abcdef0123456789abcdef-1111111111111111-01"
	var recorder *capture
	if dir != "" {
		b, err := os.ReadFile(filepath.Join(dir, "php.txt"))
		if err != nil {
			t.Fatal(err)
		}
		header = string(b)
	}
	if dir != "" && os.Getenv("OWL_RUN_STAGING") == "yes" {
		cfg.ServerURL = os.Getenv("OWL_TEST_ORIGIN")
		cfg.Token = os.Getenv("OWL_TEST_KEY")
	} else {
		recorder = mock(t)
	}
	c, err := owl.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	provider := c.Provider()
	tracer := provider.Tracer("laravel")
	var downstream string
	kernel := web.Kernel{Tracer: tracer, Handler: func(r *web.Request) *web.Response {
		r.SetRoute(web.Route{URI: "/sdk/orders/{id}"})
		_, query := tracer.Start(r.Context(), "SELECT inventory", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
			attribute.String("db.system.name", "sqlite"), attribute.String("db.operation.name", "SELECT"),
			attribute.String("db.collection.name", "inventory"), attribute.String("db.query.text", "PRIVATE")))
		query.End()
		span := trace.SpanFromContext(r.Context())
		span.AddEvent("laraowl.custom", trace.WithAttributes(attribute.String("name", "InventoryChecked")))
		sc := span.SpanContext()
		downstream = "00-" + sc.TraceID().String() + "-" + sc.SpanID().String() + "-01"
		return web.Text("ok")
	}}
	req := httptest.NewRequest(http.MethodGet, "/sdk/orders/PRIVATE?token=SECRET", nil)
	req.Header.Set("traceparent", header)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer SECRET")
	req.Header.Set("Cookie", "PRIVATE")
	handler := kernel.Handler
	kernel.Handler = func(r *web.Request) *web.Response {
		return (RequestDetails{}).Handle(r, func(req *web.Request) *web.Response { return (actionTiming{}).Handle(req, web.Next(handler)) })
	}
	response := httptest.NewRecorder()
	kernel.ServeHTTP(response, req)
	if err := provider.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || len(header) != 55 || len(downstream) != 55 || header[3:35] != downstream[3:35] || c.Stats().Sent < 3 || c.Stats().Dropped != 0 {
		t.Fatal(response.Code, c.Stats(), downstream)
	}
	if recorder != nil {
		raw, _ := json.Marshal(recorder.events)
		for _, e := range recorder.events {
			if e["runtime"] != "go" || e["laravel_version"] != "0.5.0" || e["runtime_version"] == nil || e["server"] == nil {
				t.Errorf("missing runtime: %v", e)
			}
			if e["t"] == "request" && (e["queries"] != float64(1) || e["custom_events"] != float64(1) || e["action"] == nil || e["before_middleware"] == nil || e["response_size"] != float64(2) || e["peak_memory_usage"] == nil || e["headers"] == nil || e["response_headers"] == nil) {
				t.Errorf("missing details %v", e)
			}
		}
		if strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), "SECRET") || !strings.Contains(string(raw), "/sdk/orders/{id}") {
			t.Fatal("unsafe or missing template")
		}
		if dir != "" {
			write(t, dir, "go.json", raw)
		}
	}
	if dir != "" {
		write(t, dir, "go.txt", []byte(downstream))
	}
	t.Log("Go accepted", c.Stats().Sent)
}
func write(t *testing.T, dir, name string, b []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestReportAndSchedule(t *testing.T) {
	recorder := mock(t)
	client, err := owl.New(owl.Config{ServerURL: "https://example.invalid", Token: "test", Service: "app"})
	if err != nil {
		t.Fatal(err)
	}
	provider := client.Provider()
	tracer := provider.Tracer("go.laravel.com")
	kernel := web.Kernel{Logger: slog.New(slog.DiscardHandler), Tracer: tracer, Errors: web.Errors{Report: client.Report}, Handler: func(r *web.Request) *web.Response {
		r.SetRoute(web.Route{URI: "/sdk/fail"})
		return web.Fail(errors.New("SECRET"))
	}}
	w := httptest.NewRecorder()
	kernel.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sdk/fail", nil))
	ctx, task := tracer.Start(context.Background(), "cleanup")
	info := schedule.TaskInfo{Name: "cleanup", Args: []string{"SECRET"}}
	_ = TaskStarting(ctx, schedule.TaskStarting{Task: info})
	_ = TaskFailed(ctx, schedule.TaskFailed{Result: schedule.Result{Task: info}})
	task.SetStatus(codes.Error, "SECRET")
	task.End()
	_ = TaskSkipped(tracer)(context.Background(), schedule.TaskSkipped{Task: info})
	if err := provider.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	e := recorder.events
	raw, _ := json.Marshal(e)
	if len(e) != 4 || e[0]["runtime"] != "go" || e[0]["runtime_version"] == nil || e[0]["laravel_version"] == nil || w.Code != 500 || e[0]["t"] != "exception" || e[0]["span"] != e[1]["span"] || e[2]["status"] != "failed" || e[3]["status"] != "skipped" || strings.Contains(string(raw), "SECRET") {
		t.Fatal(string(raw))
	}
}

func TestIssueContext(t *testing.T) {
	recorder := mock(t)
	root, _ := os.Getwd()
	t.Setenv("LARAOWL_CAPTURE_STACK", "true")
	t.Setenv("LARAOWL_SOURCE_ROOT", root)
	t.Setenv("LARAOWL_CAPTURE_SOURCE_CODE", "true")
	t.Setenv("LARAOWL_CAPTURE_EXCEPTION_MESSAGES", "true")
	client, err := owl.New(owl.Config{ServerURL: "https://example.invalid", Token: "test", Service: "orders-go", Environment: "staging"})
	if err != nil {
		t.Fatal(err)
	}
	req := web.NewRequest(httptest.NewRequest("GET", "/orders/42", nil))
	req.SetRoute(web.Route{URI: "/orders/{id}"})
	(Middleware{Client: client}).Handle(req, func(r *web.Request) *web.Response {
		ReportError(r.Context(), "OrderUnavailable", errors.New("Order could not be reserved"), nil)
		return &web.Response{Status: 503, Body: []byte("unavailable")}
	})
	if err := client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(recorder.events) != 2 || recorder.events[0]["message"] != "Order could not be reserved" {
		t.Fatal("missing exception")
	}
	frames := recorder.events[0]["stack"].([]any)
	if len(frames) == 0 || frames[0].(map[string]any)["code"] == nil {
		t.Fatal("missing source")
	}
	if out := os.Getenv("OWL_ISSUE_FIXTURE"); out != "" {
		data, _ := json.Marshal(recorder.events)
		if err := os.WriteFile(out, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInstallPreservesHooks(t *testing.T) {
	recorder := mock(t)
	c, err := owl.New(owl.Config{ServerURL: "https://example.invalid", Token: "test", Service: "app"})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	opts := framework.Options{}
	opts.Errors.Report = func(context.Context, error) { called = true }
	if err = Install(&opts, c); err != nil {
		t.Fatal(err)
	}
	if Install(&opts, c) == nil {
		t.Fatal("double install")
	}
	m := &framework.Middleware{}
	opts.Middleware(m, &config.Config{})
	if len(m.Global) != 1 || len(m.Web) != 1 || len(m.API) != 1 || len(opts.Listeners) != 3 || opts.Schedule == nil {
		t.Fatal("missing hooks")
	}
	opts.Errors.Report(context.Background(), errors.New("test"))
	if err = c.Close(context.Background()); err != nil || !called || len(recorder.events) != 1 {
		t.Fatal("error callback")
	}
}

func TestAuthenticatedProfile(t *testing.T) {
	recorder := mock(t)
	c, err := owl.New(owl.Config{ServerURL: "https://example.invalid", Token: "test", Service: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	provider := c.Provider()
	kernel := web.Kernel{Tracer: provider.Tracer("laravel"), Handler: func(r *web.Request) *web.Response {
		r.SetRoute(web.Route{URI: "/account"})
		owl.Identify(r.Context(), "42", "Ada Example", "ada@example.test")
		return web.Text("ok")
	}}
	kernel.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/account", nil))
	if err := provider.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	var user, request bool
	for _, e := range recorder.events {
		if e["t"] == "user" {
			user = e["id"] == "42" && e["name"] == "Ada Example" && e["email"] == "ada@example.test"
		}
		if e["t"] == "request" {
			request = e["user"] == "42"
		}
	}
	if !user || !request {
		t.Fatal(recorder.events)
	}
}
