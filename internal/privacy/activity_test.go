package privacy

import "testing"

func TestActivityLabels(t *testing.T) {
	e := map[string]any{"t": "cache-event", "key": "orders:42", "worker_id": "7", "execution_id": "abc", "server": "web"}
	Prepare(e)
	if e["key"] != "orders:42" || e["server"] != "web" {
		t.Fatal(e)
	}
	for _, k := range []string{"CACHE_KEYS", "SERVER", "EXECUTION_IDS"} {
		t.Setenv("LARAOWL_CAPTURE_"+k, "false")
	}
	Prepare(e)
	if e["key"] != "[redacted]" || len(e) != 2 {
		t.Fatal(e)
	}
	t.Setenv("LARAOWL_CAPTURE_CACHE_KEYS", "true")
	e["key"] = "session:private"
	Prepare(e)
	if e["key"] != "[redacted]" {
		t.Fatal(e)
	}
}

func TestPaymentAndAuthPrivacy(t *testing.T) {
	t.Setenv("LARAOWL_PAYLOAD_FIELDS", "page,cvv,cvc,card_number,otp,pin,passphrase,password,api_key,authorization,cookie,mfa_code")
	if FilteredQuery("cvv=123&cvc=123&card_number=42&otp=123&pin=123&passphrase=1&password=1&api_key=1&authorization=1&cookie=1&mfa_code=1&page=2") != "page=2" {
		t.Error("sensitive numeric fields passed")
	}
	for _, s := range []string{"cvv=123", "otp: 123456", "card_number=4111111111111111", "payment 4111 1111 1111 1111", "passphrase=private", "credit_card=secret", "pin: 1234", "cvc=123", "Authorization: Bearer private", "Cookie: private", "password=private"} {
		e := map[string]any{"t": "log", "message": s}
		Prepare(e)
		if e["message"] != "[redacted]" {
			t.Error("unsafe log", s)
		}
	}
	for _, s := range []string{"shopping cart", "cardinality", "pinned", "/robots.txt", "orders:42", "application/json"} {
		if Sensitive(s) {
			t.Error(s)
		}
	}
}
