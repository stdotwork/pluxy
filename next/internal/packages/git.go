package packages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var GitTimeout = 5 * time.Minute

var gitProgram = "git"

func (in *Installer) clone(ctx context.Context, src Source, dst string) (string, error) {
	u, err := url.Parse(src.URL)
	if err != nil {
		return "", fmt.Errorf("%w: the git URL does not parse", ErrRefused)
	}
	protocols := []string{"https"}
	if in.GitFile {
		protocols = append(protocols, "file")
	}
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme == "file" && in.GitFile:
	case scheme != "https" || u.Host == "":
		return "", fmt.Errorf("%w: git URL %s: only https:// git URLs are allowed", ErrRefused, redactAnyURL(src.URL))
	}
	git, err := exec.LookPath(gitProgram)
	if err != nil {
		return "", fmt.Errorf("%w: installing from a git URL needs the git program on core's machine, and none was found: %v", ErrRefused, err)
	}
	empty := filepath.Join(filepath.Dir(dst), "git-empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, GitTimeout, errWhole)
	defer cancel()
	args := []string{"-c", "core.hooksPath=" + empty, "clone", "--quiet", "--depth", "1", "--single-branch", "--no-tags", "--template=" + empty}
	if src.Ref != "" {
		args = append(args, "--branch", src.Ref)
	}
	args = append(args, "--", src.URL, dst)
	if _, err := runGit(ctx, git, strings.Join(protocols, ":"), args...); err != nil {
		if context.Cause(ctx) == errWhole {
			return "", fmt.Errorf("%w: git clone %s did not finish within %s", ErrFetch, redactAnyURL(src.URL), GitTimeout)
		}
		return "", fmt.Errorf("%w: git clone %s: %s", ErrFetch, redactAnyURL(src.URL), redactGit(err.Error(), src.URL))
	}
	commit, err := runGit(ctx, git, "", "-C", dst, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("%w: reading the cloned commit: %v", ErrFetch, err)
	}
	return commit, nil
}

func runGit(ctx context.Context, git, protocols string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL="+protocols)
	cmd.WaitDelay = 5 * time.Second
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 2000 {
			msg = msg[:2000]
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func redactGit(msg, loc string) string {
	if u, err := url.Parse(loc); err == nil && u.User != nil {
		msg = strings.ReplaceAll(msg, loc, redactAnyURL(loc))
		if p, ok := u.User.Password(); ok && p != "" {
			msg = strings.ReplaceAll(msg, p, "[redacted]")
		}
		if n := u.User.Username(); n != "" {
			msg = strings.ReplaceAll(msg, n, "[redacted]")
		}
	}
	return msg
}
