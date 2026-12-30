package laraowl

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

func monitorEnabled(name string) bool {
	s := strings.TrimSpace(os.Getenv("LARAOWL_" + name))
	return s != "0" && !strings.EqualFold(s, "false")
}

func packageList(key string) map[string]bool {
	names := map[string]bool{}
	for _, name := range strings.Split(os.Getenv(key), ",") {
		names[strings.TrimSpace(name)] = true
	}
	return names
}

var moduleName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./-]{0,149}$`)
var moduleVersion = regexp.MustCompile(`^v[0-9][a-zA-Z0-9.+_-]{0,63}$`)

func privateModule(name string) bool {
	for _, key := range []string{"GOPRIVATE", "GONOSUMDB"} {
		for pattern := range packageList(key) {
			prefix := name
			for prefix != "." && prefix != "/" {
				if ok, _ := path.Match(pattern, prefix); ok {
					return true
				}
				prefix = path.Dir(prefix)
			}
		}
	}
	return false
}

// A build checksum alone can also belong to a private module. Only use
// a matching public lookup already cached by the Go toolchain. Never fetch it.
func cachedPublicModule(d *debug.Module) bool {
	if d.Sum == "" || !monitorEnabled("DISCOVER_PACKAGES") {
		return false
	}
	root := os.Getenv("GOMODCACHE")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		root = filepath.Join(home, "go", "pkg", "mod")
	}
	escape := func(s string) string {
		var b strings.Builder
		for _, c := range s {
			if c >= 'A' && c <= 'Z' {
				b.WriteByte('!')
				c += 'a' - 'A'
			}
			b.WriteRune(c)
		}
		return b.String()
	}
	file := filepath.Join(root, "cache/download/sumdb/sum.golang.org/lookup", escape(d.Path+"@"+d.Version))
	data, err := os.ReadFile(file)
	return err == nil && strings.Contains(string(data), "\n"+d.Path+" "+d.Version+" "+d.Sum+"\n")
}

func inventory(info *debug.BuildInfo) record {
	items := [][3]string{}
	omitted := 0
	if monitorEnabled("CAPTURE_RUNTIME_VERSIONS") {
		items = append(items, [3]string{"stdlib", strings.TrimPrefix(runtime.Version(), "go"), "runtime"})
	}
	if monitorEnabled("CAPTURE_DEPENDENCIES") && info != nil {
		extra := packageList("LARAOWL_PUBLIC_PACKAGES")
		exclude := packageList("LARAOWL_EXCLUDE_PACKAGES")
		public := ",go.laravel.com,github.com/laraowl/laraowl-go,go.opentelemetry.io/otel,go.opentelemetry.io/otel/sdk,golang.org/x/net,golang.org/x/crypto,golang.org/x/sys,google.golang.org/grpc,google.golang.org/protobuf,"
		for _, d := range info.Deps {
			if d == nil || d.Replace != nil || !moduleName.MatchString(d.Path) || strings.Contains(d.Path, "..") ||
				!moduleVersion.MatchString(d.Version) || len(items) >= 1000 || exclude[d.Path] || privateModule(d.Path) ||
				(!extra[d.Path] && !strings.Contains(public, ","+d.Path+",") && !cachedPublicModule(d)) {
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
