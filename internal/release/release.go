package release

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
)

var releaseLabel = regexp.MustCompile("^[a-zA-Z0-9_./+-]{1,128}$")
var revision = regexp.MustCompile("^[0-9a-fA-F]{7,64}$")

func ReadLabel(keys ...string) string {
	for _, k := range keys {
		if s := os.Getenv(k); releaseLabel.MatchString(s) {
			return s
		}
	}
	return ""
}

// Read the monitored executable's build info, never the SDK dependency version.
func Discover(explicit string) map[string]any {
	sha := ReadLabel("LARAOWL_COMMIT", "GITHUB_SHA", "CI_COMMIT_SHA", "GIT_COMMIT", "SOURCE_COMMIT")
	branch := ReadLabel("LARAOWL_BRANCH", "CI_COMMIT_BRANCH", "GITHUB_HEAD_REF", "GIT_BRANCH")
	tag := ReadLabel("CI_COMMIT_TAG")
	if os.Getenv("GITHUB_REF_TYPE") == "tag" {
		if tag == "" {
			tag = ReadLabel("GITHUB_REF_NAME")
		}
	} else if branch == "" {
		branch = ReadLabel("GITHUB_REF_NAME")
	}
	version := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "(devel)" {
			version = info.Main.Version
		}
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && sha == "" {
				sha = s.Value
			}
		}
	}
	if _, err := os.Stat(".git"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		git := func(args ...string) string {
			out, err := exec.CommandContext(ctx, "git", args...).Output()
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(out))
		}
		if head := git("rev-parse", "HEAD"); revision.MatchString(head) && (sha == "" || head == sha) {
			sha = head
			if branch == "" {
				branch = git("branch", "--show-current")
			}
			if tag == "" {
				tag = git("describe", "--tags", "--exact-match", "HEAD")
			}
		}
	}
	if !revision.MatchString(sha) {
		sha = ""
	}
	name := explicit
	if name == "" {
		name = ReadLabel("LARAOWL_RELEASE", "LARAOWL_DEPLOY")
	}
	if name == "" && releaseLabel.MatchString(tag) {
		name = tag
	}
	if name == "" {
		if id := ReadLabel("CI_PIPELINE_ID", "GITHUB_RUN_ID", "BUILD_NUMBER"); id != "" {
			name = "build-" + id
		} else if sha != "" {
			name = sha[:min(12, len(sha))]
		} else {
			name = version
		}
	}
	out := map[string]any{}
	for k, v := range map[string]string{"deploy": name, "commit_sha": sha, "branch": branch, "repository": ReadLabel("LARAOWL_REPOSITORY", "GITHUB_REPOSITORY")} {
		if releaseLabel.MatchString(v) {
			out[k] = v
		}
	}
	return out
}
