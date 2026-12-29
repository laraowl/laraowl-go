package laravel

import (
	"context"
	"errors"
	"go.laravel.com/rate"
	"go.laravel.com/web"
	"reflect"
	"strings"

	owl "github.com/laraowl/laraowl-go"
	"github.com/laraowl/laraowl-go/internal/privacy"
	"go.laravel.com/auth"
)

// Laravel's generic events use the application's concrete user type. Select
// only the framework's own event types before looking at a single User field.
func authListener(c *owl.Client) func(context.Context, any) error {
	return func(ctx context.Context, ev any) error {
		t := reflect.TypeOf(ev)
		if t != nil && t.Kind() == reflect.Pointer {
			if t.Elem().PkgPath() != "go.laravel.com/auth" || reflect.ValueOf(ev).IsNil() {
				return nil
			}
			ev = reflect.ValueOf(ev).Elem().Interface()
			t = t.Elem()
		}
		if t == nil || t.PkgPath() != "go.laravel.com/auth" {
			return nil
		}
		name, _, _ := strings.Cut(t.Name(), "[")
		var kind owl.SecurityEvent
		switch name {
		case "LoggedIn":
			kind = owl.LoginSuccess
		case "LoginFailed":
			kind = owl.LoginFailed
		case "LoginThrottled":
			kind = owl.Lockout
		case "PasswordReset":
			kind = owl.PasswordReset
		case "LoggedOut", "CurrentDeviceLoggedOut", "OtherDevicesLoggedOut":
			kind = owl.SessionInvalidated
		default:
			// UserAuthenticated also runs on ordinary session reads.
			return nil
		}
		var id, ip string
		if clock, ok := ctx.Value(timerKey{}).(*phases); ok {
			ip = clock.ip
		}
		if throttled, ok := ev.(auth.LoginThrottled); ok {
			if ip == "" {
				ip = throttled.IP
			}
		} else if privacy.CanIdentify() {
			id = eventUserID(ev)
		}
		c.Security(ctx, kind, id, ip)
		return nil
	}
}

// AuthIdentifier belongs to the host application. A faulty accessor must
// never interrupt login or change the application's response.
func eventUserID(ev any) (id string) {
	defer func() { _ = recover() }()
	value := reflect.ValueOf(ev).FieldByName("User")
	for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) {
		if value.IsNil() {
			return ""
		}
		if u, ok := value.Interface().(auth.Authenticatable); ok {
			return u.AuthIdentifier()
		}
		value = value.Elem()
	}
	if value.IsValid() {
		if u, ok := value.Interface().(auth.Authenticatable); ok {
			return u.AuthIdentifier()
		}
	}
	return ""
}

// Only classify typed errors rendered by Laravel. A plain response or an
// ability check used to hide a menu item is not a denied operation.
func securityResponder(c *owl.Client, previous func(*web.Request, *web.Response, error) *web.Response) func(*web.Request, *web.Response, error) *web.Response {
	return func(r *web.Request, response *web.Response, err error) *web.Response {
		if previous != nil {
			response = previous(r, response, err)
		}
		if r == nil || r.Request == nil || err == nil || !privacy.Capture("SECURITY_EVENTS") {
			return response
		}
		var kind owl.SecurityEvent
		var denied *auth.Denial
		var limited *rate.TooManyAttemptsError
		switch {
		case errors.As(err, &denied):
			kind = owl.AuthorizationDenied
		case errors.As(err, &limited):
			kind = owl.APIRateLimited
		default:
			return response
		}
		ctx := r.Context()
		ip := ""
		if clock, ok := ctx.Value(timerKey{}).(*phases); ok {
			if clock.securityError.Swap(true) {
				return response
			}
			ip = clock.ip
		}
		c.Security(ctx, kind, "", ip)
		return response
	}
}

type exposureGuard struct{ client *owl.Client }

func (g exposureGuard) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res == nil {
		return nil
	}
	return res.Then(func(req *web.Request, response *web.Response) error {
		ip := ""
		if privacy.Capture("IP") {
			ip = req.IP()
		}
		g.client.CheckResponseHeaders(req.Context(), response.Header, ip)
		return nil
	})
}
