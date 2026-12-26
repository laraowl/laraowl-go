package privacy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
)

// User filters both profile events and their references before buffering.
func User(e map[string]any) bool {
	profile := e["t"] == "user"
	field := "user"
	if profile {
		field = "id"
	}
	id, _ := e[field].(string)
	if !profile && id == "" {
		return true
	}
	hashed := strings.EqualFold(strings.TrimSpace(os.Getenv("LARAOWL_HASH_USER_ID")), "true") || os.Getenv("LARAOWL_HASH_USER_ID") == "1"
	key := os.Getenv("LARAOWL_USER_HASH_KEY")
	if !Capture("USER") || !Capture("USER_ID") || id == "" || (hashed && strings.TrimSpace(key) == "") {
		delete(e, field)
		return !profile
	}
	if hashed {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(id))
		e[field] = "h_" + hex.EncodeToString(mac.Sum(nil))[:62]
	}
	if profile {
		for _, k := range []string{"name", "email"} {
			v, _ := e[k].(string)
			if hashed || !Capture("USER_"+strings.ToUpper(k)) || Listed("LARAOWL_REDACT_FIELDS", k) || v == "" || len(v) > 255 || strings.ContainsAny(v, "\r\n\x00") || strings.Contains(v, "owl_ing_") || strings.HasPrefix(strings.ToLower(v), "bearer ") {
				delete(e, k)
			}
		}
		delete(e, "username")
	}
	return true
}
