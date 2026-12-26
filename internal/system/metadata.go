package system

import (
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/laraowl/laraowl-go/internal/telemetry"
)

var frameworkVersion = func() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == "go.laravel.com" {
			if dep.Replace != nil {
				dep = dep.Replace
			}
			return strings.TrimPrefix(dep.Version, "v")
		}
	}
	return ""
}()

func ServerName() string {
	name := os.Getenv("LARAOWL_SERVER_NAME")
	if name == "" {
		name, _ = os.Hostname()
	}
	return telemetry.Label(name, "")
}

func Metadata(e map[string]any, server string) {
	e["runtime"], e["runtime_version"] = "go", strings.TrimPrefix(runtime.Version(), "go")
	if frameworkVersion != "" {
		e["laravel_version"] = frameworkVersion
	}
	if server != "" {
		e["server"] = server
	}
}
