package privacy

import "testing"

func TestProfilePrivacy(t *testing.T) {
	profile := func() map[string]any {
		return map[string]any{"t": "user", "id": "42", "name": "Ada", "email": "ada@example.test"}
	}
	p := profile()
	if !User(p) || p["email"] != "ada@example.test" || p["name"] != "Ada" || p["id"] != "42" {
		t.Fatal(p)
	}
	t.Setenv("LARAOWL_CAPTURE_USER_EMAIL", "false")
	if !User(p) || p["email"] != nil || p["name"] != "Ada" {
		t.Fatal(p)
	}
	t.Setenv("LARAOWL_HASH_USER_ID", "true")
	t.Setenv("LARAOWL_USER_HASH_KEY", "")
	if User(profile()) {
		t.Fatal("missing key")
	}
	t.Setenv("LARAOWL_USER_HASH_KEY", "fixture")
	q := map[string]any{"t": "request", "user": "42"}
	p = profile()
	if !User(q) || !User(p) || p["id"] == "42" || p["id"] != q["user"] || p["email"] != nil || p["name"] != nil {
		t.Fatal(p, q)
	}
	t.Setenv("LARAOWL_CAPTURE_USER", "false")
	if User(profile()) || !User(q) || q["user"] != nil {
		t.Fatal(q)
	}
}
