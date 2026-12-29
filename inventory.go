package laraowl

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

func monitorEnabled(name string) bool {
	s := strings.TrimSpace(os.Getenv("LARAOWL_" + name))
	return s != "0" && !strings.EqualFold(s, "false")
}

func inventory(info *debug.BuildInfo) record {
	items := [][3]string{}
	omitted := 0
	if monitorEnabled("CAPTURE_RUNTIME_VERSIONS") {
		items = append(items, [3]string{"stdlib", strings.TrimPrefix(runtime.Version(), "go"), "runtime"})
	}
	if monitorEnabled("CAPTURE_DEPENDENCIES") && info != nil {
		public := "," + os.Getenv("LARAOWL_PUBLIC_PACKAGES") + ",go.laravel.com,github.com/laraowl/laraowl-go,go.opentelemetry.io/otel,go.opentelemetry.io/otel/sdk,golang.org/x/net,golang.org/x/crypto,golang.org/x/sys,google.golang.org/grpc,google.golang.org/protobuf,"
		for _, d := range info.Deps {
			if d.Replace != nil || !strings.Contains(public, ","+d.Path+",") || !strings.HasPrefix(d.Version, "v") || len(d.Version) > 64 || len(d.Path) > 150 || len(items) >= 1000 {
				omitted++
				continue
			}
			items = append(items, [3]string{d.Path, strings.TrimPrefix(d.Version, "v"), "linked"})
		}
	}
	return record{"source": "binary", "items": items, "omitted": omitted, "ecosystem": "Go"}
}

// ReportDependencies runs outside request handling and never uploads module files.
func (c *Client) ReportDependencies() {
	if !monitorEnabled("DEPENDENCY_MONITORING") {
		return
	}
	info, _ := debug.ReadBuildInfo()
	data := inventory(info)
	if len(data["items"].([][3]string)) == 0 {
		return
	}
	host := os.Getenv("LARAOWL_INSTANCE_ID")
	if host == "" {
		host, _ = os.Hostname()
	}
	data["instance"] = fmt.Sprintf("%x", sha256.Sum256([]byte(host)))
	raw, _ := json.Marshal(data)
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	data["digest"] = digest
	c.inventoryMu.Lock()
	defer c.inventoryMu.Unlock()
	if c.inventoryDigest == digest && time.Since(c.inventorySent) < 24*time.Hour {
		delete(data, "items")
	} else {
		c.inventoryDigest = digest
		c.inventorySent = time.Now()
	}
	e := c.Start("GET", "/", "").event("custom-event", time.Now())
	e["payload"] = record{"inventory_v1": data}
	e["name"] = "laraowl.inventory"
	c.enqueue(e)
}
