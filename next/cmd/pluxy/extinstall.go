package main

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

const installTimeout = 15 * time.Minute

func withInstallTimeout(c *management.Client) *management.Client {
	if c.HTTP == nil || c.HTTP.Timeout == 0 || c.HTTP.Timeout >= installTimeout {
		return c
	}
	h := *c.HTTP
	h.Timeout = installTimeout
	longer := *c
	longer.HTTP = &h
	return &longer
}

func runExtInstall(x *invocation) error {
	x.client = withInstallTimeout(x.client)
	arg, named := x.args[0], ""
	if len(x.args) > 1 {
		named = x.args[1]
	}
	req := management.InstallRequest{Version: x.opts.version, Enable: true, Replace: x.opts.replace}
	withVersion := func(s string) (string, error) {
		id, v, ok := strings.Cut(s, "@")
		if !ok {
			return s, nil
		}
		if req.Version != "" && req.Version != v {
			return "", usageError{fmt.Sprintf("%s names version %s and --version names %s: give one", s, v, req.Version)}
		}
		req.Version = v
		return id, nil
	}
	var src *packages.Source
	var err error
	switch {
	case strings.HasPrefix(arg, "github:"):
		repo, tag, _ := strings.Cut(strings.TrimPrefix(arg, "github:"), "@")
		src = &packages.Source{Kind: packages.SourceGitHub, Repo: repo, Tag: tag}
	case strings.HasPrefix(arg, "git+"):
		loc, ref, _ := strings.Cut(strings.TrimPrefix(arg, "git+"), "#")
		src = &packages.Source{Kind: packages.SourceGit, URL: loc, Ref: ref}
	case strings.HasPrefix(strings.ToLower(arg), "https://"):
		if named == "" {
			return usageError{"give the package's id after the registry URL: pluxy ext install <url> <publisher/name>"}
		}
		src = &packages.Source{Kind: packages.SourceURL, URL: arg}
	case isPathArg(arg):
		return installPath(x, arg, named, req, withVersion)
	default:
		if named != "" {
			return usageError{"a package name from the configured registries takes no second argument"}
		}
		if req.ID, err = withVersion(arg); err != nil {
			return err
		}
		req.Registry = x.opts.registry
		return sendInstall(x, req)
	}
	if x.opts.registry != "" {
		return usageError{"--registry is only for a package name from the configured registries"}
	}
	if src.ID, err = withVersion(named); err != nil {
		return err
	}
	req.Source = src
	return sendInstall(x, req)
}

func isPathArg(arg string) bool {
	if filepath.IsAbs(arg) || strings.HasPrefix(arg, ".") || strings.HasPrefix(arg, "~") {
		return true
	}
	if id, _, _ := strings.Cut(arg, "@"); !host.ValidID(id) {
		return true
	}
	_, err := os.Stat(arg)
	return err == nil
}

func installPath(x *invocation, arg, named string, req management.InstallRequest, withVersion func(string) (string, error)) error {
	if x.opts.registry != "" {
		return usageError{"--registry is only for a package name from the configured registries"}
	}
	id, err := withVersion(named)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return usageError{fmt.Sprintf("%s is not a package ID, a source (github:, git+https://, https://) or a file or folder: %v", arg, err)}
	}
	if st.IsDir() {
		req.Source = &packages.Source{Kind: packages.SourceFolder, Path: abs, ID: id}
		return sendInstall(x, req)
	}
	if !st.Mode().IsRegular() {
		return usageError{fmt.Sprintf("%s is not a regular file: give a package file (.tar.gz) or a folder", arg)}
	}
	if st.Size() > packages.MaxArchive {
		return fmt.Errorf("%s is larger than the %d MiB core takes", arg, packages.MaxArchive>>20)
	}
	f, err := os.Open(abs)
	if err != nil {
		return err
	}
	defer f.Close()
	q := url.Values{"enable": {"true"}}
	if id != "" {
		q.Set("id", id)
	}
	if req.Version != "" {
		q.Set("version", req.Version)
	}
	if req.Replace {
		q.Set("replace", strconv.FormatBool(true))
	}
	var r management.PackageReply
	body, err := x.client.CallBody(x.ctx, http.MethodPost, "/packages/upload", q, "application/gzip", f, &r)
	if err != nil {
		return err
	}
	if x.json {
		return x.writeBody(body)
	}
	printInstalled(x, r)
	return nil
}

func sendInstall(x *invocation, req management.InstallRequest) error {
	var r management.PackageReply
	return x.call(http.MethodPost, "/packages", nil, req, &r, func() { printInstalled(x, r) })
}

func printInstalled(x *invocation, r management.PackageReply) {
	x.printf("%s %s installed from %s: %s\n", x.cell(r.Package.ID), x.cell(r.Package.Version), x.cell(r.Package.From().String()), x.cell(r.Package.State))
}
