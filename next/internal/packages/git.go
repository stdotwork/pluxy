package packages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var GitTimeout = 5 * time.Minute

var gitProgram = "git"

var (
	maxClone        int64 = 2 * maxUnpacked
	maxCloneEntries       = 4 * maxEntries
	cloneWatchGap         = 200 * time.Millisecond
	errCloneSize          = errors.New("clone size cap")
	errCloneEntries       = errors.New("clone entry cap")
	urlQuery              = regexp.MustCompile(`\?[^\s'"]+`)
)

const blockSize = 4 << 10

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
	ctx, tooBig := context.WithCancelCause(ctx)
	defer tooBig(nil)
	ctx, cancel := context.WithTimeoutCause(ctx, GitTimeout, errWhole)
	defer cancel()
	stopWatch := watchClone(ctx, tooBig, dst)
	args := []string{"-c", "core.hooksPath=" + empty, "-c", "credential.helper=", "clone", "--quiet", "--depth", "1", "--single-branch", "--no-tags", "--template=" + empty}
	if src.Ref != "" {
		args = append(args, "--branch", src.Ref)
	}
	args = append(args, "--", src.URL, dst)
	_, err = runGit(ctx, git, strings.Join(protocols, ":"), args...)
	stopWatch()
	if err == nil {
		if cause := cloneOverCap(dst); cause != nil {
			tooBig(cause)
			err = cause
		}
	}
	if err != nil {
		switch context.Cause(ctx) {
		case errCloneSize:
			return "", tooLarge{loc: "the git clone of " + redactAnyURL(src.URL), max: maxClone}
		case errCloneEntries:
			return "", fmt.Errorf("%w: the git clone of %s holds more than %d files and folders", ErrRefused, redactAnyURL(src.URL), maxCloneEntries)
		}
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

func watchClone(ctx context.Context, cancel context.CancelCauseFunc, dst string) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		tick := time.NewTicker(cloneWatchGap)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				if cause := cloneOverCap(dst); cause != nil {
					cancel(cause)
					return
				}
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

func cloneOverCap(dir string) error {
	var used int64
	entries := 0
	var over error
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		entries++
		used += blockSize
		if info, err := d.Info(); err == nil {
			used += (max(info.Size(), 0) + blockSize - 1) / blockSize * blockSize
		}
		switch {
		case used > maxClone:
			over = errCloneSize
		case entries > maxCloneEntries:
			over = errCloneEntries
		default:
			return nil
		}
		return filepath.SkipAll
	})
	return over
}

func gitEnv(environ []string, protocols string) []string {
	env := make([]string, 0, len(environ)+6)
	for _, kv := range environ {
		if !strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_ALLOW_PROTOCOL="+protocols)
}

func runGit(ctx context.Context, git, protocols string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.Env = gitEnv(os.Environ(), protocols)
	cancelWholeTree(cmd)
	cmd.WaitDelay = 5 * time.Second
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := runInTree(ctx, cmd); err != nil {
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

func runInTree(ctx context.Context, cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	release, err := joinKillTree(ctx, cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	defer release()
	return cmd.Wait()
}

func redactGit(msg, loc string) string {
	msg = strings.ReplaceAll(msg, loc, redactAnyURL(loc))
	u, err := url.Parse(loc)
	if err == nil && u.RawQuery != "" {
		msg = strings.ReplaceAll(msg, "?"+u.RawQuery, "?redacted")
	}
	msg = urlQuery.ReplaceAllString(msg, "?redacted")
	if err != nil || u.User == nil {
		return msg
	}
	p, _ := u.User.Password()
	for _, v := range []string{p, u.User.Username()} {
		if v != "" {
			msg = strings.ReplaceAll(msg, v, "[redacted]")
		}
	}
	return msg
}
