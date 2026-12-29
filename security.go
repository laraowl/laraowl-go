package laraowl

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/laraowl/laraowl-go/internal/privacy"
	"go.opentelemetry.io/otel/trace"
)

// SecurityEvent names a confirmed application outcome, not a risk verdict.
type SecurityEvent string

const (
	LoginSuccess        SecurityEvent = "auth.login_success"
	LoginFailed         SecurityEvent = "auth.login_failed"
	Lockout             SecurityEvent = "auth.lockout"
	PasswordReset       SecurityEvent = "auth.password_reset"
	MFAFailed           SecurityEvent = "auth.mfa_failed"
	AuthorizationDenied SecurityEvent = "authorization.denied"
	SessionInvalidated  SecurityEvent = "session.invalidated"
	PermissionChanged   SecurityEvent = "user.permission_changed"
	APIRateLimited      SecurityEvent = "api.rate_limited"
	SuspiciousUpload    SecurityEvent = "upload.suspicious"
	SensitiveResponse   SecurityEvent = "response.sensitive_data"
)

func (event SecurityEvent) valid() bool {
	switch event {
	case LoginSuccess, LoginFailed, Lockout, PasswordReset, MFAFailed, AuthorizationDenied,
		SessionInvalidated, PermissionChanged, APIRateLimited, SuspiciousUpload, SensitiveResponse:
		return true
	}
	return false
}

// Security records a confirmed outcome, linked to the sampled trace when available.
// Use a known account ID and trusted client IP, or empty strings when unavailable.
// Never pass credentials, a submitted login, session identifiers or raw headers.
func (c *Client) Security(ctx context.Context, kind SecurityEvent, subjectID, ip string) {
	if !kind.valid() || !privacy.Capture("SECURITY_EVENTS") || !Enabled() {
		return
	}
	sc := trace.SpanContextFromContext(ctx)
	if sc.IsValid() && !sc.IsSampled() {
		return
	}
	r := c.Start("GET", "/", "")
	if sc.IsValid() {
		r.trace, r.parent = sc.TraceID().String(), sc.SpanID().String()
	}
	e := r.event("security-event", time.Now())
	e["security_event"] = string(kind)
	if privacy.Capture("IP") {
		if addr := net.ParseIP(ip); addr != nil && !addr.IsUnspecified() {
			e["ip"] = addr.String()
		}
	}
	if strings.TrimSpace(subjectID) != "" && strings.TrimSpace(c.config.Token) != "" && privacy.CanIdentify() {
		mac := hmac.New(sha256.New, []byte(c.config.Token))
		mac.Write([]byte("laraowl:security:subject:"))
		mac.Write([]byte(subjectID))
		e["subject_key"] = hex.EncodeToString(mac.Sum(nil))
	}
	c.enqueue(e)
}

// Mask tokens before the queue, including tokens embedded in nested strings.
// JSON escaping does not alter the ASCII token alphabet.
func maskIngestKeys(raw []byte) {
	const prefix = "owl_ing_"
	for len(raw) >= 56 {
		i := bytes.Index(raw, []byte(prefix))
		if i < 0 || len(raw)-i < 56 {
			return
		}
		key := raw[i : i+56]
		valid := true
		for _, b := range key[len(prefix):] {
			if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9') {
				valid = false
				break
			}
		}
		if valid {
			for j := range key {
				key[j] = '*'
			}
		}
		raw = raw[i+len(prefix):]
	}
}

// CheckResponseHeaders reports the configured ingestion key only when it is
// present in a non-cookie response header. Never collect header values.
func (c *Client) CheckResponseHeaders(ctx context.Context, headers http.Header, ip string) {
	key := c.config.Token
	if !strings.EqualFold(os.Getenv("LARAOWL_DETECT_TOKEN_EXPOSURE"), "true") || !privacy.Capture("SECURITY_EVENTS") || len(key) != 56 || !strings.HasPrefix(key, "owl_ing_") {
		return
	}
	remaining := 16384
	for name, values := range headers {
		if strings.EqualFold(name, "set-cookie") {
			continue
		}
		for _, v := range values {
			remaining -= len(v)
			if remaining < 0 {
				return
			}
			if strings.Contains(v, key) {
				c.Security(ctx, SensitiveResponse, "", ip)
				return
			}
		}
	}
}
