package privacy

import (
	"os"
	"testing"
)

func TestPrivacyDefaultsAndOverrides(t *testing.T) {
	for _, key := range []string{"STACK", "SOURCE_CODE", "EXCEPTION_MESSAGES", "LOG_MESSAGES", "USER", "IP", "CONTEXT", "QUERY_STRING", "HEADERS", "PAYLOAD", "SQL"} {
		name := "LARAOWL_CAPTURE_" + key
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
		if Capture(key) != (key != "SOURCE_CODE") {
			t.Errorf("unexpected default for %s", name)
		}
		t.Setenv(name, "false")
		if Capture(key) {
			t.Errorf("ignored opt-out for %s", name)
		}
		t.Setenv(name, "true")
		if !Capture(key) {
			t.Errorf("ignored opt-in for %s", name)
		}
	}
}
