package privacy

import (
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var sensitiveLine = regexp.MustCompile("(?i)password|secret|authorization|token|cookie|api[_-]?key|private[_ -]?key|bearer |passwd|session|(?:cvv2?|cvc2?|otp|[_-]pin)$|(?:otp|verification|one[_ -]?time|security|recovery|pin)[_ -]?code|otp[_ -]?value|passphrase|passcode|credit[_ -]?card|card[_ -]?(number|pan)|mfa[_ -]?code|two[_ -]?factor[_ -]?code|(?:^|[^a-z0-9])(?:cvv2?|cvc2?|otp|pin|pan)(?:$|[^a-z0-9])|(?:^|[^a-z0-9])(?:[0-9][ -]?){12,18}[0-9](?:$|[^a-z0-9])|email|phone|credential|signature|@|owl_ing_")

func Capture(key string) bool {
	v, configured := os.LookupEnv("LARAOWL_CAPTURE_" + key)
	if configured {
		return v == "1" || strings.EqualFold(strings.TrimSpace(v), "true")
	}
	switch key {
	case "SECURITY_EVENTS", "STACK", "EXCEPTION_MESSAGES", "LOG_MESSAGES", "USER", "USER_ID", "USER_NAME", "USER_EMAIL", "IP", "CONTEXT", "QUERY_STRING", "HEADERS", "PAYLOAD", "SQL", "CACHE_KEYS", "SERVER", "EXECUTION_IDS":
		return true
	default:
		return false // Source excerpts and future options require explicit consent.
	}
}

func allowedField(name string) bool {
	for _, field := range strings.Split(os.Getenv("LARAOWL_PAYLOAD_FIELDS"), ",") {
		if name != "" && strings.TrimSpace(field) == name {
			return true
		}
	}
	return false
}

var opaqueKey = regexp.MustCompile("(?i)[a-z0-9_-]{40,}")

func Prepare(e map[string]any) {
	if !Capture("SERVER") {
		delete(e, "server")
	}
	if !Capture("EXECUTION_IDS") {
		delete(e, "execution_id")
		delete(e, "worker_id")
	}
	if e["t"] == "cache-event" || e["t"] == "cache" {
		key, _ := e["key"].(string)
		if !Capture("CACHE_KEYS") || key == "" || Sensitive(key) || opaqueKey.MatchString(key) || Listed("LARAOWL_REDACT_FIELDS", "cache.key") {
			e["key"] = "[redacted]"
		}
	}
	if !Capture("HEADERS") {
		delete(e, "headers")
		delete(e, "response_headers")
	}
	switch e["t"] {
	case "request", "exception", "log":
		e["diagnostics_version"] = 1
		if m, ok := e["message"].(string); ok && (sensitiveLine.MatchString(m) || (e["t"] == "log" && !Capture("LOG_MESSAGES"))) {
			e["message"] = "[redacted]"
		}
	}
}

func Listed(key, name string) bool {
	for _, s := range strings.Split(os.Getenv(key), ",") {
		if strings.EqualFold(strings.TrimSpace(s), name) {
			return true
		}
	}
	return false
}

func SafeField(name string) bool {
	return len(name) <= 40 && Category.MatchString(name) && !sensitiveLine.MatchString(name) && !Listed("LARAOWL_REDACT_FIELDS", name) && allowedField(name)
}

func Scalar(s string) any {
	if s == "true" || s == "false" {
		return s == "true"
	}
	if n, err := strconv.ParseInt(s, 10, 32); err == nil && n > -1000000000 && n < 1000000000 {
		return n
	}
	return nil
}

func FilteredQuery(raw string) string {
	if !Capture("QUERY_STRING") || raw == "" || len(raw) > 4096 {
		return ""
	}
	fields, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	filtered := url.Values{}
	for k, v := range fields {
		if len(filtered) < 16 && len(v) == 1 && SafeField(k) && Scalar(v[0]) != nil {
			filtered.Set(k, v[0])
		}
	}
	return filtered.Encode()
}

var numericLiteral = regexp.MustCompile(`\b[0-9]+\b`)
var sqlShape = regexp.MustCompile("(?i)^(select|insert|delete|update|with|replace) [a-z0-9_.,()*? =:<>!+/-]+$")

func QueryShape(text, fallback string) string {
	if Capture("SQL") && len(text) <= 512 && sqlShape.MatchString(text) && !numericLiteral.MatchString(text) && !strings.Contains(text, "--") && !strings.Contains(text, "/*") && !sensitiveLine.MatchString(text) {
		return text
	}
	return fallback
}

var Category = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_.:]{0,127}$")

func HeaderLabel(name, v string) string {
	if Listed("LARAOWL_REDACT_HEADERS", name) {
		return ""
	}
	if name == "content-type" {
		v, _, _ = strings.Cut(v, ";")
	}
	if len(v) > 256 || strings.ContainsAny(v, "\r\n") {
		return ""
	}
	return strings.TrimSpace(v)
}

func Sensitive(value string) bool { return sensitiveLine.MatchString(value) }
