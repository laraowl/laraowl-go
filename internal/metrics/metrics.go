package metrics

import (
	"crypto/sha256"
	"encoding/binary"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/laraowl/laraowl-go/internal/privacy"
)

var CountKeys = map[string]string{"query": "queries", "queued-job": "jobs_queued", "notification": "notifications", "mail": "mail", "cache-event": "cache_events", "outgoing-request": "outgoing_requests", "log": "logs", "exception": "exceptions", "custom-event": "custom_events"}
var ignoreKeys = map[string]string{"query": "QUERIES", "cache-event": "CACHE", "mail": "MAIL", "notification": "NOTIFICATIONS", "outgoing-request": "OUTGOING"}

func enabled(k string) bool { v := os.Getenv(k); return v == "true" || v == "1" }

func Ignored(kind string) bool {
	k := ignoreKeys[kind]
	return (k != "" && enabled("LARAOWL_IGNORE_"+k)) || kind == "user" && !privacy.Capture("USER")
}

func Sample(e map[string]any) bool {
	kind, _ := e["t"].(string)
	if Ignored(kind) {
		return false
	}
	var key string
	switch kind {
	case "request":
		if status, _ := e["status_code"].(int); status >= 400 && enabled("LARAOWL_KEEP_HTTP_ERRORS") {
			return true
		}
		duration, _ := e["duration"].(int64)
		if slow, _ := strconv.ParseInt(os.Getenv("LARAOWL_KEEP_SLOW_MS"), 10, 32); slow > 0 && duration >= slow*1000 {
			return true
		}
		key = "REQUESTS"
	case "exception":
		key = "EXCEPTIONS"
	case "command":
		key = "COMMANDS"
	case "scheduled-task":
		key = "TASKS"
	default:
		return true
	}
	rate, err := strconv.ParseFloat(os.Getenv("LARAOWL_SAMPLE_"+key), 64)
	if err != nil || !(rate >= 0 && rate < 1) {
		return true
	}
	id, _ := e["trace_id"].(string)
	hash := sha256.Sum256([]byte(id))
	return float64(binary.BigEndian.Uint32(hash[:4])) < rate*4294967296
}

// Fold completed child spans into their parent, never across sibling requests.
// A bounded table also covers frameworks ending intermediate spans out of order.
type tally struct {
	at     time.Time
	counts map[string]int64
}

type Metrics struct {
	sync.Mutex
	pending map[string]tally
}

func (m *Metrics) Merge(trace, span, parent string, e map[string]any, additional map[string]int64) {
	m.Lock()
	defer m.Unlock()
	now := time.Now()
	if m.pending == nil {
		m.pending = map[string]tally{}
	}
	k := trace + span
	t := m.pending[k]
	delete(m.pending, k)
	if t.counts == nil || now.Sub(t.at) > 5*time.Minute {
		t.counts = map[string]int64{}
	}
	for key, v := range additional {
		t.counts[key] += v
	}
	kind, _ := e["t"].(string)
	switch kind {
	case "request", "command", "job-attempt", "scheduled-task":
		for key, n := range t.counts {
			e[key] = n
		}
		return
	}
	if key := CountKeys[kind]; key != "" && !Ignored(kind) {
		t.counts[key]++
	}
	if parent == "" || len(t.counts) == 0 {
		return
	}
	if len(m.pending) >= 4096 {
		for id, v := range m.pending {
			if now.Sub(v.at) > 5*time.Minute {
				delete(m.pending, id)
			}
		}
		if len(m.pending) >= 4096 {
			return
		}
	}
	id := trace + parent
	p := m.pending[id]
	if p.counts == nil || now.Sub(p.at) > 5*time.Minute {
		p = tally{now, map[string]int64{}}
	}
	for key, v := range t.counts {
		p.counts[key] += v
	}
	m.pending[id] = p
}
