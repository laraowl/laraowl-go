package laraowl

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestInventory(t *testing.T) {
	t.Setenv("LARAOWL_PUBLIC_PACKAGES", "")
	d := inventory(&debug.BuildInfo{Deps: []*debug.Module{{Path: "example.invalid/private", Version: "v1.0.0"}, {Path: "golang.org/x/net", Version: "v0.2.0"}, {Path: "golang.org/x/sys", Version: "v1.0.0", Replace: &debug.Module{Path: "/private"}}}})
	raw, _ := json.Marshal(d)
	if strings.Contains(string(raw), "private") || !strings.Contains(string(raw), "golang.org/x/net") || d["omitted"] != 2 {
		t.Fatal("unexpected inventory")
	}
}

func TestDependencyDelivery(t *testing.T) {
	t.Setenv("LARAOWL_INSTANCE_ID", "private-node")
	c, err := New(config())
	if err != nil {
		t.Fatal(err)
	}
	type envelope struct {
		Payload struct {
			Inventory struct {
				Digest   string
				Instance string
				Items    [][3]string
			} `json:"inventory_v1"`
		}
	}
	var rows []envelope
	c.sender.HTTP.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		var payload struct{ Records []envelope }
		if err := json.Unmarshal(b, &payload); err != nil || strings.Contains(string(b), "private-node") {
			t.Error("unsafe envelope")
		}
		rows = append(rows, payload.Records...)
		return reply(200)
	})
	c.ReportDependencies()
	c.ReportDependencies()
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatal("expected inventory and heartbeat")
	}
	a, b := rows[0].Payload.Inventory, rows[1].Payload.Inventory
	if len(a.Digest) != 64 || len(a.Instance) != 64 || len(a.Items) == 0 || a.Digest != b.Digest || b.Items != nil {
		t.Fatal("bad inventory heartbeat")
	}
}

func TestPublicInventoryDiscovery(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOMODCACHE", root)
	t.Setenv("GOPRIVATE", "corp.invalid")
	t.Setenv("LARAOWL_EXCLUDE_PACKAGES", "golang.org/x/net")
	t.Setenv("LARAOWL_PUBLIC_PACKAGES", "corp.invalid/a, golang.org/x/net")
	dir := filepath.Join(root, "cache/download/sumdb/sum.golang.org/lookup/example.org")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib@v1.2.3"), []byte("123\nexample.org/lib v1.2.3 h1:example\n"), 0600); err != nil {
		t.Fatal(err)
	}
	info := &debug.BuildInfo{Deps: []*debug.Module{{Path: "example.org/lib", Version: "v1.2.3", Sum: "h1:example"}, {Path: "corp.invalid/a", Version: "v1.0.0"}, {Path: "golang.org/x/net", Version: "v1.0.0"}}}
	if inventory(info)["omitted"] != 2 {
		t.Fatal("expected only public module")
	}
	info.Deps[0].Sum = "h1:other"
	if inventory(info)["omitted"] != 3 {
		t.Fatal("mismatched checksum")
	}
}
