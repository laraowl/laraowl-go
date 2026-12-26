package diagnostics

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/laraowl/laraowl-go/internal/privacy"
)

func sourceLines(root, file string, line int) map[int]string {
	f, err := os.OpenInRoot(root, file)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil
	}
	out := map[int]string{}
	sc := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for i := 1; i <= line+5 && sc.Scan(); i++ {
		if i < line-5 {
			continue
		}
		s := sc.Text()
		if privacy.Sensitive(s) {
			s = "[redacted]"
		}
		out[i] = s[:min(len(s), 240)]
	}
	return out
}

func CaptureStack(e map[string]any) {
	if !privacy.Capture("STACK") {
		return
	}
	root := os.Getenv("LARAOWL_SOURCE_ROOT")
	var pc [48]uintptr
	n := runtime.Callers(3, pc[:])
	if n == 0 {
		return
	}
	frames := runtime.CallersFrames(pc[:n])
	stack := []map[string]any{}
	snippets := 0
	for {
		f, more := frames.Next()
		name := filepath.Base(f.File)
		rel, err := filepath.Rel(root, f.File)
		local := root != "" && err == nil && filepath.IsLocal(rel) && !strings.HasPrefix(rel, "vendor/")
		if local {
			name = filepath.ToSlash(rel)
		}
		if !strings.Contains(f.Function, "github.com/laraowl/laraowl-go.") && !strings.HasSuffix(f.Function, "/laravel.Exception") && !strings.HasSuffix(f.Function, "/laravel.ReportError") {
			frame := map[string]any{"file": name, "line": f.Line, "function": f.Function, "vendor": !local && (root != "" || strings.HasPrefix(f.Function, "runtime."))}
			if local && snippets < 8 && privacy.Capture("SOURCE_CODE") && filepath.Ext(rel) == ".go" {
				frame["code"] = sourceLines(root, rel, f.Line)
				snippets++
			}
			if e["file"] == nil || local && e["line"] == nil {
				e["file"] = name
				if local {
					e["line"] = f.Line
				}
			}
			stack = append(stack, frame)
		}
		if !more {
			break
		}
	}
	if len(stack) > 0 && e["line"] == nil {
		e["line"] = stack[0]["line"]
	}
	e["stack"] = stack
}

func Description(err error) (s string) {
	defer func() {
		if recover() != nil {
			s = ""
		}
	}()
	if err != nil && privacy.Capture("EXCEPTION_MESSAGES") {
		s = err.Error()
		s = s[:min(4096, len(s))]
	}
	return
}
