package spool

import (
	"os"
	"testing"
)

func TestRecordSpool(t *testing.T) {
	t.Setenv("LARAOWL_INGEST_SPOOL", t.TempDir())
	var store Store
	store.Path, _ = Directory("LARAOWL_INGEST_SPOOL", "go-records-", "https://example.invalid", "app", "testing", "fake-token")
	id := "aa7dffb3-cf2a-4c83-a26b-fb5e8e4501cc"
	body := []byte(`{"records":[{"t":"log"}]}`)
	if !store.Save(id, body) {
		t.Fatal("save")
	}
	called := false
	store.Replay(func(key string, b []byte, n int, replay bool) {
		called = true
		if !replay || n != 1 || string(b) != string(body) || key != id {
			t.Error("invalid replay")
		}
		store.Remove(id)
	})
	entries, _ := os.ReadDir(store.Path)
	if !called || len(entries) != 0 {
		t.Fatal("replay")
	}
}
