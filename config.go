package laraowl

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/laraowl/laraowl-go/internal/privacy"
	"github.com/laraowl/laraowl-go/internal/release"
)

type Config struct {
	ServerURL, Token, Service, Environment, Deploy string
	// Enable only behind an ingress which replaces untrusted trace headers.
	TrustTraceparent bool
}

func option(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func FromEnv() (*Client, error) {
	return New(environmentConfig())
}

func environmentConfig() Config {
	return Config{ServerURL: option("LARAOWL_SERVER_URL", "https://app.laraowl.com"), Token: os.Getenv("LARAOWL_TOKEN"),
		Service: option("LARAOWL_SERVICE_NAME", "laravel-go"), Environment: option("LARAOWL_ENVIRONMENT", option("APP_ENV", "production")),
		Deploy: release.ReadLabel("LARAOWL_RELEASE", "LARAOWL_DEPLOY"), TrustTraceparent: os.Getenv("LARAOWL_ACCEPT_TRACEPARENT") == "true"}
}

// Enabled lets applications skip setup entirely when monitoring is disabled.
func Enabled() bool {
	v := strings.TrimSpace(os.Getenv("LARAOWL_ENABLED"))
	return v != "0" && !strings.EqualFold(v, "false")
}

func ingestLimits() (int, time.Duration) {
	n, err := strconv.Atoi(os.Getenv("LARAOWL_INGEST_BUFFER"))
	if err != nil || n < 1 || n > 65536 {
		n = 5000
	}
	seconds, err := strconv.ParseFloat(os.Getenv("LARAOWL_INGEST_TIMEOUT"), 64)
	if err != nil || !(seconds >= .01 && seconds <= 60) {
		seconds = 5
	}
	return n, time.Duration(seconds * float64(time.Second))
}

// CaptureUser reports whether the application permits user identification.
func CaptureUser() bool { return privacy.Capture("USER") && privacy.Capture("USER_ID") }
