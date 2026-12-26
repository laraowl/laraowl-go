package laraowl

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"time"

	"github.com/laraowl/laraowl-go/internal/telemetry"
)

// SecurityAudit is an explicit, complete snapshot for a single project.
// Supply SHA-256 digests keyed by public artifact names. Never pass file contents.
type SecurityAudit struct {
	Hashes                                 map[string]string
	Debug, SessionSecure, DirectoryListing bool
	SuspiciousFiles                        []string
	Dependencies                           uint32
}

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

// Audit updates the project's shared security baseline. Use one owner per project.
func (c *Client) Audit(a SecurityAudit) error {
	invalid := errors.New("invalid security snapshot")
	if len(a.Hashes) == 0 || len(a.Hashes) > 64 || len(a.SuspiciousFiles) > 32 || !flowService.MatchString(c.config.Environment) {
		return invalid
	}
	hashes := map[string]string{}
	for name, digest := range a.Hashes {
		if telemetry.Label(name, "") == "" || !digestPattern.MatchString(digest) {
			return invalid
		}
		hashes[name] = digest
	}
	files := []string{}
	for _, name := range a.SuspiciousFiles {
		if telemetry.Label(name, "") == "" {
			return invalid
		}
		files = append(files, name)
	}
	r := c.Start("GET", "/", "")
	e := r.event("security-audit", time.Now())
	e["payload"] = record{"hashes": hashes, "environment": record{"app_env": c.config.Environment, "app_debug": a.Debug, "session_secure": a.SessionSecure},
		"public_files": record{"directory_listing_enabled": a.DirectoryListing, "suspicious_files_found": files}, "dependencies": record{"count": a.Dependencies}}
	c.enqueue(e)
	return nil
}

// AuditProject hashes only dependency manifests and reports known public
// filenames. It never transmits file contents or searches arbitrary paths.
func (c *Client) AuditProject(root string, debug, secure bool) error {
	a := SecurityAudit{Hashes: map[string]string{}, Debug: debug, SessionSecure: secure}
	for _, file := range []string{"go.mod", "go.sum"} {
		f, err := os.OpenInRoot(root, file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(f, 4194305))
		f.Close()
		if err != nil || len(data) > 4194304 {
			return errors.New("invalid audit manifest")
		}
		a.Hashes[file] = fmt.Sprintf("%x", sha256.Sum256(data))
		if file == "go.mod" {
			a.Dependencies = uint32(len(regexp.MustCompile(`(?m)^\s*(?:require\s+)?[^\s]+\s+v\d+\.`).FindAll(data, -1)))
		}
	}
	for _, name := range []string{".env", "go.mod", "go.sum", "debug.log"} {
		if f, err := os.OpenInRoot(root, "public/"+name); err == nil {
			f.Close()
			a.SuspiciousFiles = append(a.SuspiciousFiles, name)
		}
	}
	return c.Audit(a)
}
