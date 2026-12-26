package telemetry

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/laraowl/laraowl-go/internal/privacy"
	"go.opentelemetry.io/otel/attribute"
)

type Attributes map[string]string

func ReadAttrs(values []attribute.KeyValue) Attributes {
	a := Attributes{}
	for _, v := range values {
		key := string(v.Key)
		if (strings.HasPrefix(key, "laraowl.payload.") || strings.HasPrefix(key, "laraowl.context.")) && len(a) < 128 && len(key) <= 56 {
			if v := v.Value.Emit(); len(v) <= 16 {
				a[key] = v
			}
			continue
		}
		if strings.HasPrefix(key, "property.") && len(key) <= 73 && len(a) < 64 {
			if val := v.Value.Emit(); len(val) <= 128 {
				a[key] = val
			}
			continue
		}
		if strings.HasPrefix(key, "laraowl.headers.") || strings.HasPrefix(key, "laraowl.response_headers.") {
			if val := v.Value.Emit(); len(val) <= 256 {
				a[key] = val
			}
			continue
		}
		switch key {
		case "laraowl.ip", "laraowl.query", "db.query.text", "user.id", "user.name", "user.email", "email", "enduser.id", "laraowl.action", "laraowl.before_middleware", "laraowl.after_middleware", "laraowl.render", "laraowl.sending", "laraowl.terminating", "laraowl.bootstrap", "http.request.body.size", "http.response.body.size", "http.request.method", "http.response.status_code", "http.route", "server.address",
			"db.system.name", "db.operation.name", "db.collection.name", "cache.store", "cache.hit", "mail.mailer", "mail.recipients",
			"messaging.message.id", "messaging.destination.name", "messaging.operation.type", "messaging.system", "attempt",
			"process.exit.code", "command", "task", "task.skipped", "exception.type", "level", "log.severity", "channel", "name", "id", "queue", "count", "slug", "interval":
			if val := v.Value.Emit(); len(val) <= 512 {
				a[string(v.Key)] = val
			}
		}
	}
	return a
}

func (a Attributes) Number(key string, def int) int {
	n, err := strconv.ParseInt(a[key], 10, 32)
	if err != nil {
		return def
	}
	return int(n)
}

func Label(v, def string) string {
	if len(v) == 0 || len(v) > 128 || strings.IndexFunc(v, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("._:-", r))
	}) >= 0 {
		return def
	}
	return v
}

func (a Attributes) Get(key, def string) string { return Label(a[key], def) }

var sensitive = regexp.MustCompile("(?i)password|token|secret|authorization|cookie|api[_-]?key")

func (a Attributes) Properties() map[string]any {
	props := map[string]any{}
	for k, v := range a {
		if key, ok := strings.CutPrefix(k, "property."); ok && Label(key, "") != "" && !sensitive.MatchString(key) && !privacy.Listed("LARAOWL_REDACT_FIELDS", key) && Label(v, "") != "" {
			props[key] = v
		}
	}
	return props
}
