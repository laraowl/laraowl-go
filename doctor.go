package laraowl

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/laraowl/laraowl-go/internal/spool"
)

// DoctorFromEnv checks exported settings without starting a delivery worker.
func DoctorFromEnv(ctx context.Context, test bool) map[string]any {
	return Doctor(ctx, environmentConfig(), test)
}

// Doctor inspects a config. Only test=true sends an empty authentication probe.
func Doctor(ctx context.Context, cfg Config, test bool) map[string]any {
	capacity, timeout := ingestLimits()
	r := map[string]any{"go": runtime.Version(), "buffer": capacity, "timeout_ms": timeout.Milliseconds(), "processing": "unverified", "credentials": "not tested"}
	r["sdk"] = "source"
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range append(info.Deps, &info.Main) {
			if dep.Path == "github.com/laraowl/laraowl-go" && dep.Replace == nil && strings.HasPrefix(dep.Version, "v") {
				r["sdk"] = dep.Version
			}
		}
	}
	if !Enabled() {
		r["problem_enabled"] = "Set LARAOWL_ENABLED=true."
		return r
	}
	for _, k := range []string{"REQUESTS", "EXCEPTIONS", "TASKS", "COMMANDS"} {
		n, e := strconv.ParseFloat(option("LARAOWL_SAMPLE_"+k, "1"), 64)
		if e != nil || !(n > 0 && n <= 1) {
			r["warning_"+strings.ToLower(k)] = "Check LARAOWL_SAMPLE_" + k + ". Use 1 to capture every eligible event."
		} else {
			r["sample_"+strings.ToLower(k)] = n
		}
	}
	endpoint, err := recordsURL(cfg)
	if err != nil {
		r["problem_config"] = err.Error() + ". Check LARAOWL_SERVER_URL, LARAOWL_TOKEN and service settings."
		return r
	}
	r["spool"] = "disabled"
	if base := os.Getenv("LARAOWL_INGEST_SPOOL"); base != "" {
		path := spool.Path(base, "go-records-", endpoint, cfg.Service, cfg.Environment, cfg.Token)
		r["spool"] = "configured"
		n, err := pendingBatches(path)
		if os.IsNotExist(err) {
			r["spool"] = "not initialized"
		} else if err != nil {
			r["problem_spool"] = "Check private spool directory permissions."
		} else {
			r["pending_batches"] = n
			if n > 0 {
				r["warning_backlog"] = "Pending batches found. Check network access and retry after delivery."
			}
		}
	}
	if test {
		probe(ctx, endpoint, cfg.Token, r)
	}
	return r
}

func pendingBatches(path string) (int, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return 0, os.ErrPermission
	}
	d, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer d.Close()
	entries, err := d.ReadDir(65)
	if err != nil && err != io.EOF {
		return 0, err
	}
	n := 0
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".json") {
			n++
		}
	}
	return n, nil
}

func probe(ctx context.Context, endpoint, token string, r map[string]any) {
	r["credentials"] = "unverified"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(`{"records":[]}`))
	if err != nil {
		r["problem_probe"] = "Check the server URL."
		return
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	// A deliberately invalid ID stops ingestion after authentication.
	req.Header.Set("X-Laraowl-Batch-Id", "doctor")
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		r["problem_probe"] = "Check DNS, TLS, network access and timeouts."
		return
	}
	defer res.Body.Close()
	r["http_status"] = res.StatusCode
	data, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	r["latency_ms"] = time.Since(start).Milliseconds()
	var body struct {
		Message string `json:"message"`
	}
	switch {
	case res.StatusCode == 422 && err == nil && len(data) <= 4096 && json.Unmarshal(data, &body) == nil && body.Message == "Invalid batch ID.":
		r["credentials"] = "verified"
		r["next"] = "If the dashboard is empty, check the project, time range, intake limits and workers."
	case res.StatusCode == 401:
		r["credentials"] = "rejected"
		r["problem_probe"] = "Check the project ingestion token."
	case res.StatusCode == 403:
		r["problem_probe"] = "Check project access and proxy restrictions."
	case res.StatusCode == 429:
		r["problem_probe"] = "Wait for the receiver rate limit to reset."
	case res.StatusCode >= 500:
		r["problem_probe"] = "Check receiver health and proxy logs."
	case res.StatusCode >= 300 && res.StatusCode < 400:
		r["problem_probe"] = "Use the final HTTPS URL without redirects."
	default:
		r["problem_probe"] = "Check the receiver URL and version. Unexpected response."
	}
}
