package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/private"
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

type installFlags struct {
	version, registry   string
	replace, unverified bool
}

type installSpec struct {
	req  management.InstallRequest
	file string
}

func parseInstall(arg, named string, f installFlags) (installSpec, error) {
	req := management.InstallRequest{Version: f.version, Enable: true, Replace: f.replace, AllowUnverified: f.unverified}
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
			return installSpec{}, usageError{"give the package's id after the registry URL: <url> <publisher/name>"}
		}
		src = &packages.Source{Kind: packages.SourceURL, URL: arg}
	case isPathArg(arg):
		return parsePath(arg, named, f, req, withVersion)
	default:
		if named != "" {
			return installSpec{}, usageError{"a package name from the configured registries takes no second argument: give publisher/name alone, or a registry URL followed by publisher/name"}
		}
		if req.ID, err = withVersion(arg); err != nil {
			return installSpec{}, err
		}
		req.Registry = f.registry
		return installSpec{req: req}, nil
	}
	if f.registry != "" {
		return installSpec{}, usageError{"--registry is only for a package name from the configured registries: leave it out for a source, file or folder"}
	}
	if src.ID, err = withVersion(named); err != nil {
		return installSpec{}, err
	}
	req.Source = src
	return installSpec{req: req}, nil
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

func parsePath(arg, named string, f installFlags, req management.InstallRequest, withVersion func(string) (string, error)) (installSpec, error) {
	if f.registry != "" {
		return installSpec{}, usageError{"--registry is only for a package name from the configured registries: leave it out for a source, file or folder"}
	}
	id, err := withVersion(named)
	if err != nil {
		return installSpec{}, err
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return installSpec{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return installSpec{}, usageError{fmt.Sprintf("%s is not a package ID, a source (github:, git+https://, https://) or a file or folder: %v", arg, err)}
	}
	if st.IsDir() {
		req.Source = &packages.Source{Kind: packages.SourceFolder, Path: abs, ID: id}
		return installSpec{req: req}, nil
	}
	if !st.Mode().IsRegular() {
		return installSpec{}, usageError{fmt.Sprintf("%s is not a regular file: give a package file (.tar.gz) or a folder", arg)}
	}
	if st.Size() > packages.MaxArchive {
		return installSpec{}, fmt.Errorf("%s is larger than the %d MiB core takes", arg, packages.MaxArchive>>20)
	}
	req.ID = id
	return installSpec{req: req, file: abs}, nil
}

func runExtInstall(x *invocation) error { return installFromArgs(x, false) }

func runExtTry(x *invocation) error { return installFromArgs(x, true) }

func installFromArgs(x *invocation, trial bool) error {
	x.client = withInstallTimeout(x.client)
	named := ""
	if len(x.args) > 1 {
		named = x.args[1]
	}
	spec, err := parseInstall(x.args[0], named, installFlags{version: x.opts.version, registry: x.opts.registry, replace: x.opts.replace})
	if err != nil {
		return err
	}
	spec.req.Trial = trial
	if spec.file != "" {
		return uploadPackage(x, spec)
	}
	return sendInstall(x, spec.req)
}

func uploadPackage(x *invocation, spec installSpec) error {
	req := spec.req
	body, r, err := sendUpload(x, spec.file, req)
	if gate, ok := gateOf(err); ok {
		if err := x.agree(gate, req.Trial); err != nil {
			return err
		}
		req = withAgreed(req, gate)
		body, r, err = sendUpload(x, spec.file, req)
	}
	if err != nil {
		return err
	}
	if x.json {
		return x.writeBody(body)
	}
	printInstalled(x, r)
	return nil
}

func sendUpload(x *invocation, file string, req management.InstallRequest) ([]byte, management.PackageReply, error) {
	var r management.PackageReply
	f, err := private.Open(file)
	if err != nil {
		return nil, r, err
	}
	defer f.Close()
	q := url.Values{"enable": {"true"}}
	if req.ID != "" {
		q.Set("id", req.ID)
	}
	if req.Version != "" {
		q.Set("version", req.Version)
	}
	if req.Replace {
		q.Set("replace", strconv.FormatBool(true))
	}
	if req.Trial {
		q.Set("trial", strconv.FormatBool(true))
	}
	if req.ExpectSHA256 != "" {
		q.Set("expect_sha256", req.ExpectSHA256)
	}
	q.Set("allow_unverified", strconv.FormatBool(req.AllowUnverified))
	body, err := x.client.CallBody(x.ctx, http.MethodPost, "/packages/upload", q, "application/gzip", f, &r)
	return body, r, err
}

func withAgreed(req management.InstallRequest, gate packages.Gate) management.InstallRequest {
	req.AllowUnverified, req.ExpectSHA256 = true, gate.SHA256
	if gate.Version != "" {
		req.Version = gate.Version
	}
	return req
}

func sendInstall(x *invocation, req management.InstallRequest) error {
	var r management.PackageReply
	show := func() { printInstalled(x, r) }
	err := x.call(http.MethodPost, "/packages", nil, req, &r, show)
	gate, ok := gateOf(err)
	if !ok {
		return err
	}
	if err := x.agree(gate, req.Trial); err != nil {
		return err
	}
	return x.call(http.MethodPost, "/packages", nil, withAgreed(req, gate), &r, show)
}

func runExtKeep(x *invocation) error {
	var r management.PackageReply
	return x.call(http.MethodPost, management.PackagePath(x.args[0])+"/keep", nil, nil, &r, func() {
		x.printf("%s %s is installed from %s and stays when core stops\n", x.cell(r.Package.ID), x.cell(r.Package.Version), x.cell(r.Package.From().String()))
	})
}

func gateOf(err error) (packages.Gate, bool) {
	var ae *management.APIError
	if !errors.As(err, &ae) || ae.Code != "unverified" {
		return packages.Gate{}, false
	}
	var reply management.GateReply
	if json.Unmarshal(ae.Body, &reply) != nil {
		return packages.Gate{}, false
	}
	return reply.Gate, true
}

type consentError struct {
	gate       packages.Gate
	declined   bool
	changed    bool
	unverified bool
	trial      bool
	given      []string
}

func (e consentError) Error() string {
	done, verb := "installed", "install"
	if e.trial {
		done, verb = "tried", "try"
	}
	name := gateName(e.gate)
	switch {
	case e.declined:
		return fmt.Sprintf("%s was not %s", name, done)
	case e.changed:
		return fmt.Sprintf("%s is not the one agreed to: core shows it with the digest %s, and --sha256 gave %s. It may have changed since it was shown, or the digest given is another package's. Nothing was %s; if what is shown above is what you want, run again with --sha256 %s", name, e.gate.SHA256, strings.Join(e.given, ", "), done, e.gate.SHA256)
	case e.unverified:
		return fmt.Sprintf("%s is unverified and was not %s: with no terminal --unverified does not agree to a package core shows a digest for; run again with --sha256 %s to %s it", name, done, e.gate.SHA256, verb)
	}
	return fmt.Sprintf("%s is unverified and was not %s: run again with --sha256 %s to %s it", name, done, e.gate.SHA256, verb)
}

func (e consentError) code() string {
	if e.changed {
		return "conflict"
	}
	return "unverified"
}

func gateName(g packages.Gate) string {
	name := g.ID
	if name == "" {
		name = "the package"
	}
	if g.Version != "" {
		name += " " + g.Version
	}
	return name + " from " + g.Source.String()
}

func (x *invocation) showGate(g packages.Gate) {
	if x.json {
		return
	}
	w := x.stderr
	fmt.Fprintf(w, "%s is unverified.\n", x.errCell(gateName(g)))
	if g.Title != "" {
		fmt.Fprintf(w, "  %s", x.errCell(g.Title))
		if g.Summary != "" {
			fmt.Fprintf(w, ": %s", x.errCell(g.Summary))
		}
		fmt.Fprintln(w)
	}
	if len(g.Kinds) > 0 {
		fmt.Fprintf(w, "  Adds: %s\n", x.errCell(strings.Join(g.Kinds, ", ")))
	}
	if len(g.Permissions) > 0 {
		fmt.Fprintf(w, "  Asks to: %s\n", x.errCell(strings.Join(g.Permissions, ", ")))
	}
	if g.ReadsPrompt {
		fmt.Fprintf(w, "  Reads: the text of your requests (a virtual model is sent each request's last message)\n")
	}
	if g.SHA256 != "" {
		fmt.Fprintf(w, "  Digest: %s\n", x.errCell(g.SHA256))
	}
	if g.Source.Commit != "" {
		fmt.Fprintf(w, "  Commit: %s\n", x.errCell(g.Source.Commit))
	}
	switch {
	case g.SignedBy != "":
		fmt.Fprintf(w, "  Its registry is signed by the key %s, which this core trusts, but the registry does not mark this package as verified.\n", x.errCell(g.SignedBy))
	case g.KeyID != "":
		fmt.Fprintf(w, "  Signed by the key %s, which this core does not trust (pluxy ext keys add <name> <key> trusts one).\n", x.errCell(g.KeyID))
	}
	fmt.Fprintf(w, "%s\n", x.errCell(g.Notice))
}

func (x *invocation) agree(g packages.Gate, trial bool) error {
	if g.SHA256 != "" && slices.Contains(x.opts.sha256, g.SHA256) {
		return nil
	}
	x.showGate(g)
	refuse := consentError{gate: g, trial: trial, unverified: x.opts.unverified, given: x.opts.sha256}
	given := len(x.opts.sha256) > 0
	switch {
	case given && g.SHA256 != "":
		refuse.changed = true
		return refuse
	case given && !x.opts.unverified:
		return refuse
	case x.opts.unverified && x.prompts():
		return nil
	case x.opts.unverified || !x.prompts():
		return refuse
	}
	question := "Install it? [y/N]: "
	if trial {
		question = "Try it until core stops? [y/N]: "
	}
	if !confirm(x.stdin, x.stderr, question) {
		refuse.declined = true
		return refuse
	}
	return nil
}

func printInstalled(x *invocation, r management.PackageReply) {
	if p := r.Package; p.Trial {
		x.printf("%s %s is on trial from %s: %s, %s\n", x.cell(p.ID), x.cell(p.Version), x.cell(p.From().String()), x.cell(p.State), x.cell(trustText(p.Installed)))
		x.printf("It lasts until core stops; pluxy ext keep %s keeps it.\n", x.cell(p.ID))
		printNotice(x, r)
		return
	}
	x.printf("%s %s installed from %s: %s, %s\n", x.cell(r.Package.ID), x.cell(r.Package.Version), x.cell(r.Package.From().String()), x.cell(r.Package.State), x.cell(trustText(r.Package.Installed)))
	printNotice(x, r)
}

func printNotice(x *invocation, r management.PackageReply) {
	if r.Notice != "" {
		x.eprintf("%s\n", x.errCell(r.Notice))
	}
}

func trustText(p packages.Installed) string {
	if p.Revoked != "" {
		return "Revoked"
	}
	return tierText(p.Trust(), p.Signer)
}

func tierText(tier, signer string) string {
	switch tier {
	case packages.TierVerified:
		return "Verified by " + signer
	case packages.TierBundled:
		return "Comes with pluxy"
	}
	return "Unverified"
}

func runExtKeysAdd(x *invocation) error {
	key := x.args[1]
	if st, err := os.Stat(key); err == nil && st.Mode().IsRegular() {
		if st.Size() > 4096 {
			return usageError{fmt.Sprintf("%s is too large to be a public key file", key)}
		}
		b, err := private.ReadFile(key)
		if err != nil {
			return err
		}
		key = string(b)
	}
	var r management.TrustedKeyReply
	return x.call(http.MethodPost, "/trusted-keys", nil, packages.TrustedKey{Name: x.args[0], Key: key}, &r, func() {
		x.printf("core now trusts the key %s (%s): packages from an index it signed show as verified by %s\n", x.cell(r.Key.Name), x.cell(r.Key.KeyID), x.cell(r.Key.Name))
	})
}

func runExtKeys(x *invocation) error {
	var r management.TrustedKeysReply
	return x.call(http.MethodGet, "/trusted-keys", nil, nil, &r, func() {
		if len(r.Keys) == 0 {
			x.printf("Core trusts no keys yet. pluxy ext keys add <name> <key> adds one (pluxy-pack -keygen makes one).\n")
			return
		}
		rows := [][]string{{"NAME", "KEY ID", "KIND", "KEY"}}
		for _, k := range r.Keys {
			kind := "yours"
			if k.Official {
				kind = "pluxy's own"
			}
			rows = append(rows, []string{k.Name, k.KeyID, kind, k.Key})
		}
		x.table(rows)
	})
}

func runExtKeysRemove(x *invocation) error {
	return x.call(http.MethodDelete, "/trusted-keys/"+url.PathEscape(x.args[0]), nil, nil, nil, func() {
		x.printf("key %s removed\n", x.cell(x.args[0]))
	})
}
