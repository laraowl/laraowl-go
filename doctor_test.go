package laraowl

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorProbe(t *testing.T) {
	t.Setenv("LARAOWL_ENABLED", "true")
	t.Setenv("LARAOWL_TOKEN", "synthetic-private")
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{422, `{"message":"Invalid batch ID."}`, "verified"},
		{422, `{"message":"synthetic-private"}`, "unverified"},
		{422, `{"message":"Invalid batch ID."}` + strings.Repeat(" ", 4096), "unverified"},
		{401, "", "rejected"}, {307, "", "unverified"}, {200, "", "unverified"}, {429, "", "unverified"}, {503, "", "unverified"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || r.URL.Path != "/api/records" || r.Header.Get("Authorization") != "Bearer synthetic-private" || r.Header.Get("X-Laraowl-Batch-Id") != "doctor" || string(data) != `{"records":[]}` {
				t.Error("unexpected probe")
			}
			w.Header().Set("Location", "/redirect")
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}))
		t.Setenv("LARAOWL_SERVER_URL", server.URL)
		result := DoctorFromEnv(t.Context(), true)
		server.Close()
		raw, _ := json.Marshal(result)
		if result["credentials"] != tc.want || result["processing"] != "unverified" || strings.Contains(string(raw), "synthetic-private") || strings.Contains(string(raw), server.URL) {
			t.Fatal("unexpected report", tc.status)
		}
	}
}
func TestDoctorReadOnly(t *testing.T) {
	t.Setenv("LARAOWL_ENABLED", "true")
	t.Setenv("LARAOWL_INGEST_SPOOL", t.TempDir())
	t.Setenv("LARAOWL_SAMPLE_REQUESTS", "0")
	cfg := Config{ServerURL: "http://localhost", Service: "app", Token: "fake"}
	if Doctor(t.Context(), cfg, false)["spool"] != "not initialized" {
		t.Fatal("unexpected spool")
	}
	scoped := cfg
	scoped.ServerURL += "/api/records"
	dir, err := diskDirectory(scoped, "LARAOWL_INGEST_SPOOL", "go-records-")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "example.json")
	if err = os.WriteFile(file, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	r := Doctor(t.Context(), cfg, false)
	if r["pending_batches"] != 1 || r["credentials"] != "not tested" || r["warning_requests"] == nil {
		t.Fatal(r)
	}
	if _, err = os.Stat(file); err != nil {
		t.Fatal(err)
	}
	cfg.ServerURL = "http://example.org"
	if Doctor(t.Context(), cfg, true)["problem_config"] == nil {
		t.Fatal("allowed insecure origin")
	}
}
