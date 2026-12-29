package laravel

import (
	"context"
	"encoding/json"
	"fmt"
	"go.laravel.com/rate"
	"go.laravel.com/web"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	owl "github.com/laraowl/laraowl-go"

	"go.laravel.com/auth"
	"go.laravel.com/event"
	"go.opentelemetry.io/otel/trace"
)

type securityUser struct{ ID string }

func (u securityUser) AuthIdentifier() string  { return u.ID }
func (securityUser) AuthPassword() string      { panic("password accessed") }
func (securityUser) AuthRememberToken() string { panic("remember token accessed") }

func TestAuthEvents(t *testing.T) {
	recorder := mock(t)
	client, err := owl.New(owl.Config{ServerURL: "https://example.invalid", Token: "test", Service: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	dispatcher := event.New([]event.Listener{event.ListenAtDispatch(authListener(client))})
	ctx := context.WithValue(context.Background(), timerKey{}, &phases{ip: "192.0.2.9"})
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled})
	ctx = trace.ContextWithSpanContext(ctx, sc)
	user := securityUser{"42"}
	for _, ev := range []any{
		auth.AttemptingLogin{Login: "secret@example.test"},
		auth.UserAuthenticated[securityUser]{User: user},
		auth.LoginFailed[securityUser]{Login: "secret@example.test"},
		auth.LoggedIn[securityUser]{User: user},
		auth.LoginThrottled{Login: "secret@example.test"},
		&auth.PasswordReset[securityUser]{User: user},
		auth.LoggedOut[securityUser]{User: user},
	} {
		if err := dispatcher.Dispatch(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	client.Security(ctx, "secret@example.test", "42", "")
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"auth.login_failed", "auth.login_success", "auth.lockout", "auth.password_reset", "session.invalidated"}
	if len(recorder.events) != len(want) {
		t.Fatal(recorder.events)
	}
	for i, e := range recorder.events {
		if e["t"] != "security-event" || e["security_event"] != want[i] || e["trace_id"] != sc.TraceID().String() || e["parent_span"] != sc.SpanID().String() || e["ip"] != "192.0.2.9" {
			t.Fatal(e)
		}
		var key any
		if i != 0 && i != 2 {
			key = "7643f12b0de207eddf0be65100ca8da0ca8e2ea917d4e3ba090c5d3955fffd90"
		}
		b, _ := json.Marshal(e)
		if e["subject_key"] != key || strings.Contains(string(b), "secret@example.test") || strings.Contains(string(b), "\"42\"") {
			t.Fatal(e)
		}
	}
}

func TestSecurityPrivacy(t *testing.T) {
	recorder := mock(t)
	client, err := owl.New(owl.Config{ServerURL: "https://example.invalid", Token: "test", Service: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Setenv("LARAOWL_CAPTURE_USER_ID", "false")
	t.Setenv("LARAOWL_CAPTURE_IP", "false")
	client.Security(ctx, owl.MFAFailed, "42", "192.0.2.1")
	t.Setenv("LARAOWL_CAPTURE_USER_ID", "true")
	t.Setenv("LARAOWL_HASH_USER_ID", "true")
	t.Setenv("LARAOWL_USER_HASH_KEY", "")
	t.Setenv("LARAOWL_CAPTURE_IP", "true")
	client.Security(ctx, owl.AuthorizationDenied, "42", "not-an-ip")
	t.Setenv("LARAOWL_CAPTURE_SECURITY_EVENTS", "false")
	client.Security(ctx, owl.SuspiciousUpload, "42", "192.0.2.1")
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if len(recorder.events) != 2 {
		t.Fatal(recorder.events)
	}
	for _, e := range recorder.events {
		if e["subject_key"] != nil || e["ip"] != nil {
			t.Fatal(e)
		}
	}
}

func TestRenderedSecurityErrors(t *testing.T) {
	record := mock(t)
	client, err := owl.New(owl.Config{ServerURL: "https://example.invalid", Token: "test", Service: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	r := &web.Request{Request: httptest.NewRequest("GET", "/private", nil)}
	expected := web.Text("original")
	calls := 0
	hook := securityResponder(client, func(*web.Request, *web.Response, error) *web.Response { calls++; return expected })
	for _, e := range []error{fmt.Errorf("private"), fmt.Errorf("private: %w", auth.Deny("secret-message")), &rate.TooManyAttemptsError{}} {
		if hook(r, nil, e) != expected {
			t.Fatal("response changed")
		}
	}
	req := &web.Request{Request: r.Request.WithContext(context.WithValue(r.Context(), timerKey{}, &phases{}))}
	hook(req, nil, auth.Deny("secret-message"))
	hook(req, nil, auth.Deny("secret-message"))
	t.Setenv("LARAOWL_CAPTURE_SECURITY_EVENTS", "false")
	hook(r, nil, auth.Deny("secret-message"))
	if err = client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(record.events)
	if calls != 6 || len(record.events) != 3 || record.events[0]["security_event"] != "authorization.denied" || record.events[1]["security_event"] != "api.rate_limited" || strings.Contains(string(data), "secret-message") {
		t.Fatal(string(data))
	}
}

func BenchmarkOrdinaryDispatch(b *testing.B) {
	listen := authListener(nil)
	var event any = auth.UserAuthenticated[securityUser]{User: securityUser{"7"}}
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		_ = listen(ctx, event)
	}
}

func TestExposureIsExactAndMinimal(t *testing.T) {
	recorder := mock(t)
	key := "owl_ing_" + strings.Repeat("Z", 48)
	client, err := owl.New(owl.Config{ServerURL: "https://example.invalid", Token: key, Service: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Setenv("LARAOWL_DETECT_TOKEN_EXPOSURE", "false")
	client.CheckResponseHeaders(ctx, http.Header{"X-Test": {key}}, "")
	t.Setenv("LARAOWL_DETECT_TOKEN_EXPOSURE", "true")
	client.CheckResponseHeaders(ctx, http.Header{"X-Test": {"owl_ing_" + strings.Repeat("A", 48)}, "Set-Cookie": {key}}, "")
	client.CheckResponseHeaders(ctx, http.Header{"X-Test": {"debug " + key, key}}, "")
	if err = client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(recorder.events)
	if len(recorder.events) != 1 || recorder.events[0]["security_event"] != "response.sensitive_data" || strings.Contains(string(data), key) {
		t.Fatal("unsafe exposure event")
	}
}
