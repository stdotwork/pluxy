package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/manage"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/pkgstate"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func (c *Core) loadPackages() (packages.State, error) {
	st, _, err := packages.LoadState(c.pkgDir)
	if err != nil {
		return nil, err
	}
	if err := packages.ClearTrials(c.pkgDir); err != nil {
		return nil, err
	}
	repairs, kept, err := packages.ReplayStaging(c.pkgDir, st)
	for _, r := range repairs {
		log.Print(r)
	}
	if err != nil {
		log.Printf("error: %v; the staging folder %s is kept", err, filepath.Join(c.pkgDir, ".staging"))
		return st, nil
	}
	if err := packages.ClearStaging(c.pkgDir, kept...); err != nil {
		return st, err
	}
	removed, err := packages.ClearUnrecorded(c.pkgDir, st)
	for _, r := range removed {
		log.Printf("the package folder %s is removed: no install record names it", r)
	}
	if err != nil {
		log.Printf("error: removing package folders no install record names: %v", err)
	}
	return st, nil
}

func (c *Core) installer(cfg *server.Config) *packages.Installer {
	version, _, _ := buildinfo.Get()
	in := &packages.Installer{Dir: c.pkgDir, Protocols: c.opts.Host.Versions, CoreVersion: version, Client: c.registryClient,
		GitHubURL: os.Getenv(testGitHubEnv), GitFile: os.Getenv(testGitFileEnv) == "1"}
	if len(in.Protocols) == 0 {
		in.Protocols = []int{protocol.Version}
	}
	if cfg != nil {
		in.Registries = slices.Clone(cfg.Packages.Registries)
	}
	if c.opts.Bundled != "" {
		in.Registries = append(in.Registries, packages.Registry{Name: server.BundledRegistry, URL: c.opts.Bundled, Bundled: true})
	}
	in.Verifier = c.verifier(cfg)
	return in
}

const (
	testGitHubEnv  = "PLUXY_TEST_GITHUB_URL"
	testGitFileEnv = "PLUXY_TEST_GIT_FILE"
)

type InstallRequest = management.InstallRequest

type PackageView = management.Package

func (c *Core) Packages() []PackageView {
	s := c.cur.Load()
	out := []PackageView{}
	for _, p := range s.pkgs.Sorted() {
		out = append(out, c.view(s, p))
	}
	return out
}

func (c *Core) view(s *snapshot, p packages.Installed) PackageView {
	v := PackageView{Installed: p, State: "disabled", Kinds: []string{}, Contributions: map[string]int{}, Permissions: []string{}}
	v.Tier = p.Trust()
	v.URL = packages.RedactURL(p.URL)
	v.Source = p.From().Redacted()
	v.Folder = ""
	if p.Previous != nil {
		prev := *p.Previous
		prev.URL, prev.Source, prev.Folder = packages.RedactURL(prev.URL), prev.Source.Redacted(), ""
		v.Previous = &prev
	}
	v.Update = c.offered(p)
	v.Home = c.homeOfPackage(p.ID)
	if d, ok := c.describe(p); ok {
		v.Title, v.Summary, v.Kinds, v.Contributions = d.Title, d.Summary, d.Kinds, d.Contributions
		v.Permissions, v.Settings, v.ReadsPrompt = d.Permissions, d.Settings, d.ReadsPrompt
	}
	if info := c.programInfo(s, p.ID); info != nil && len(v.Kinds) > 0 {
		v.Kinds = host.KindsServed(v.Kinds, *info)
	}
	switch g := s.exts[p.ID]; {
	case !p.Enabled:
	case g != nil && g.Path() == p.Manifest(c.pkgDir):
		v.State = g.State()
	case s.loaded[p.ID] == p.Manifest(c.pkgDir):
		v.State = host.StateActive
	case s.failed[p.ID] != "":
		v.State, v.Error = "failed", s.failed[p.ID]
	default:
		v.State = host.StateStopped
	}
	return v
}

type packageDescription struct {
	Title, Summary string
	Kinds          []string
	Contributions  map[string]int
	Permissions    []string
	Settings       bool
	ReadsPrompt    bool
}

func (c *Core) describe(p packages.Installed) (packageDescription, bool) {
	key := p.Manifest(c.pkgDir) + "\x00" + p.Fingerprint
	if d, ok := c.described.Load(key); ok {
		return d.(packageDescription), true
	}
	m, err := host.LoadManifest(p.Manifest(c.pkgDir))
	if err != nil {
		return packageDescription{}, false
	}
	counts, err := m.ContributionCounts()
	if err != nil {
		return packageDescription{}, false
	}
	d := packageDescription{Title: m.Title, Summary: m.Summary, Kinds: m.Kinds(), Contributions: counts,
		Permissions: append([]string{}, m.AllPermissions()...), Settings: m.Settings() != nil, ReadsPrompt: m.ReadsPrompt()}
	if d.Kinds == nil {
		d.Kinds = []string{}
	}
	c.described.Store(key, d)
	return d, true
}

func (c *Core) packageView(id string) (PackageView, bool) {
	s := c.cur.Load()
	p, ok := s.pkgs[id]
	if !ok {
		return PackageView{}, false
	}
	return c.view(s, p), true
}

func (c *Core) revokeSeen(in *packages.Installer) (apply func() error) {
	type read struct {
		from packages.Source
		ix   *packages.Index
	}
	var reads []read
	in.Seen = func(from packages.Source, ix *packages.Index) { reads = append(reads, read{from, ix}) }
	return func() error {
		var errs []error
		for _, r := range reads {
			if err := c.revokeLocked(r.from, r.ix); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}
}

func (c *Core) fetch(ctx context.Context, req packages.Request) (*packages.Staged, error) {
	in := c.installer(c.Config())
	revoke := c.revokeSeen(in)
	staged, err := in.Fetch(ctx, req)
	if rerr := revoke(); rerr != nil {
		if staged != nil {
			staged.Discard()
		}
		return nil, fmt.Errorf("%w: %v", manage.ErrNotStarted, rerr)
	}
	return staged, err
}

func (c *Core) Install(ctx context.Context, req InstallRequest) (PackageView, error) {
	return c.installPackage(ctx, req, true)
}

func (c *Core) installPackage(ctx context.Context, req InstallRequest, checkHome bool) (PackageView, error) {
	src, err := manage.InstallSource(req)
	if err != nil {
		return PackageView{}, err
	}
	pr := packages.Request{Source: src, Version: req.Version, AllowUnverified: req.AllowUnverified, ExpectSHA256: req.ExpectSHA256, Trial: req.Trial}
	if src.Kind == packages.SourceGit && !req.AllowUnverified {
		return PackageView{}, c.gitGate(ctx, pr)
	}
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	staged, err := c.fetch(ctx, pr)
	if err != nil {
		return PackageView{}, err
	}
	if err := ctx.Err(); err != nil {
		staged.Discard()
		return PackageView{}, err
	}
	return c.commit(staged, req, checkHome)
}

const (
	maxGateUploads = 2
	maxGateClones  = 2
)

func (c *Core) gitGate(ctx context.Context, req packages.Request) error {
	if c.gateClones.Add(1) > maxGateClones {
		c.gateClones.Add(-1)
		return fmt.Errorf("%w: %d git repositories are already being cloned to show their consent; ask again when one of them is done", manage.ErrTooManyUploads, maxGateClones)
	}
	defer c.gateClones.Add(-1)
	staged, err := c.installer(c.Config()).Fetch(ctx, req)
	if staged != nil {
		staged.Discard()
	}
	return err
}

func (c *Core) InstallUpload(ctx context.Context, body io.Reader, req InstallRequest) (PackageView, error) {
	if req.Source != nil || req.Registry != "" || (req.ID != "" && !host.ValidID(req.ID)) {
		return PackageView{}, fmt.Errorf("%w: an upload takes only id, version, enable, replace, allow_unverified, expect_sha256 and trial", manage.ErrInvalidInstall)
	}
	if !req.AllowUnverified {
		if c.gateUploads.Add(1) > maxGateUploads {
			c.gateUploads.Add(-1)
			return PackageView{}, fmt.Errorf("%w: %d package files are already being read to show their consent; send this one again when one of them is done", manage.ErrTooManyUploads, maxGateUploads)
		}
		defer c.gateUploads.Add(-1)
	}
	in := c.installer(c.Config())
	up, err := in.Receive(body)
	if err != nil {
		return PackageView{}, err
	}
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	staged, err := in.Fetch(ctx, packages.Request{Source: packages.Source{ID: req.ID}, Version: req.Version, Upload: up, AllowUnverified: req.AllowUnverified, ExpectSHA256: req.ExpectSHA256, Trial: req.Trial})
	if err != nil {
		return PackageView{}, err
	}
	return c.commit(staged, req, true)
}

func (c *Core) alreadyInstalled(p packages.Installed, staged *packages.Staged) bool {
	if p.Version != staged.Version || p.Trial != staged.Trial || p.SHA256 != staged.SHA256 || !p.From().Same(staged.Source) {
		return false
	}
	fp, err := host.Fingerprint(p.Manifest(c.pkgDir))
	return err == nil && fp == p.Fingerprint
}

func (c *Core) commit(staged *packages.Staged, req InstallRequest, checkHome bool) (PackageView, error) {
	id := staged.ID
	old, had := c.cur.Load().pkgs[id]
	same := had && c.alreadyInstalled(old, staged)
	if home, on := c.homePackageState(id); checkHome && home != "" && (had || !on) {
		staged.Discard()
		if same && on && old.Enabled && !req.Replace {
			v, _ := c.packageView(id)
			return v, nil
		}
		return PackageView{}, &homePackageError{id: id, home: home}
	}
	if had && req.Trial && !old.Trial {
		staged.Discard()
		return PackageView{}, fmt.Errorf("%w: %s %s is installed from %s, so it cannot be tried: a trial would stand in for the installed copy until core stops. Remove it first to try another copy, or install that copy with replace to keep it",
			packages.ErrConflict, id, old.Version, old.From().String())
	}
	if had && !req.Replace && !old.From().Same(staged.Source) {
		staged.Discard()
		return PackageView{}, fmt.Errorf("%w: %s is installed from %s; this install is from %s. Remove it first, or ask to replace it",
			packages.ErrConflict, id, old.From().String(), staged.Source.String())
	}
	if had && old.Version == staged.Version && old.Trial == staged.Trial {
		if old.SHA256 != staged.SHA256 && !req.Replace {
			staged.Discard()
			return PackageView{}, fmt.Errorf("%w: %s %s is installed with digest %s; %s now gives %s. Remove it first, or ask to replace it",
				packages.ErrRefused, id, old.Version, old.SHA256, staged.Source.String(), staged.SHA256)
		}
		if same {
			staged.Discard()
			if old.Tier != staged.Tier || old.Signer != staged.Signer {
				old.Tier, old.Signer = staged.Tier, staged.Signer
				c.reloading.Lock()
				err := c.transact(true, "recording the trust of "+id, func(st packages.State) { st[id] = old }, nil, nil)
				c.reloading.Unlock()
				if err != nil {
					return PackageView{}, fmt.Errorf("%w: %v", manage.ErrNotStarted, err)
				}
			}
			if req.Enable && !old.Enabled {
				return c.setEnabled(id, true)
			}
			v, _ := c.packageView(id)
			return v, nil
		}
	}
	defer c.claim(staged.Installed)()
	p, err := staged.Commit()
	if err != nil {
		return PackageView{}, err
	}
	p.Enabled = req.Enable || (had && old.Enabled)
	var before *packages.Previous
	if had {
		p.Pinned = old.Pinned
		p.Previous, before = old.AsPrevious(), old.Previous
		if old.Version == p.Version || p.Trial || old.Trial {
			p.Previous, before = old.Previous, nil
		}
	}
	strict := map[string]bool{id: p.Enabled}
	c.reloading.Lock()
	err = c.transact(true, "installing "+id+" "+p.Version, func(st packages.State) { st[id] = p }, strict, nil)
	recorded, disabled := err == nil, false
	if err != nil && !had && p.Enabled {
		p.Enabled = false
		recorded = c.transact(true, "installing "+id+" "+p.Version+" disabled", func(st packages.State) { st[id] = p }, nil, nil) == nil
		disabled = recorded
	}
	c.reloading.Unlock()
	if !recorded {
		staged.Discard()
		c.retire(p)
		return PackageView{}, fmt.Errorf("%w: %v", manage.ErrNotStarted, err)
	}
	staged.Keep()
	if disabled {
		v, _ := c.packageView(id)
		return v, fmt.Errorf("%w: %s %s is installed but did not start, so it stays disabled: %v", manage.ErrNotStarted, id, p.Version, err)
	}
	if before != nil {
		c.retire(before.Restore(id))
	}
	if had && old.Dir(c.pkgDir) != p.Dir(c.pkgDir) {
		c.retire(old)
	}
	if p.Trial {
		log.Printf("package %s %s installed from %s as a trial, until core stops", id, p.Version, p.Source.String())
	} else {
		log.Printf("package %s %s installed from %s", id, p.Version, p.Source.String())
	}
	v, _ := c.packageView(id)
	return v, nil
}

func (c *Core) Keep(id string) (PackageView, error) {
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	if err := c.refuseHomePackage(id); err != nil {
		return PackageView{}, err
	}
	trial, ok := c.cur.Load().pkgs[id]
	if !ok {
		return PackageView{}, fmt.Errorf("%w: package %s is not installed", packages.ErrNotFound, id)
	}
	if !trial.Trial {
		v, _ := c.packageView(id)
		return v, nil
	}
	staged, err := c.installer(c.Config()).Keep(trial)
	if err != nil {
		return PackageView{}, err
	}
	defer c.claim(staged.Installed)()
	p, err := staged.Commit()
	if err != nil {
		return PackageView{}, err
	}
	c.reloading.Lock()
	err = c.transact(true, "keeping "+id+" "+p.Version, func(st packages.State) { st[id] = p }, map[string]bool{id: p.Enabled}, nil)
	c.reloading.Unlock()
	if err != nil {
		staged.Discard()
		c.retire(p)
		return PackageView{}, fmt.Errorf("%w: %v", manage.ErrNotStarted, err)
	}
	staged.Keep()
	c.retire(trial)
	log.Printf("package %s %s kept: it stays installed when core stops", id, p.Version)
	v, _ := c.packageView(id)
	return v, nil
}

func (c *Core) SetEnabled(id string, enabled bool) (PackageView, error) {
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	if err := c.refuseHomePackage(id); err != nil {
		return PackageView{}, err
	}
	return c.setEnabled(id, enabled)
}

func (c *Core) setEnabledFromCore(id string, enabled bool) (PackageView, error) {
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	return c.setEnabled(id, enabled)
}

func (c *Core) setEnabled(id string, enabled bool) (PackageView, error) {
	p, ok := c.cur.Load().pkgs[id]
	if !ok {
		return PackageView{}, fmt.Errorf("%w: package %s is not installed", packages.ErrNotFound, id)
	}
	if enabled && p.Revoked != "" {
		return PackageView{}, fmt.Errorf("%w: %s; install a release that is not revoked to use it again", packages.ErrConflict, strings.TrimSuffix(p.Revoked, "."))
	}
	if p.Enabled != enabled {
		p.Enabled = enabled
		verb := map[bool]string{true: "enabling ", false: "disabling "}[enabled]
		c.reloading.Lock()
		err := c.transact(true, verb+id, func(st packages.State) { st[id] = p }, map[string]bool{id: enabled}, nil)
		c.reloading.Unlock()
		if err != nil {
			return PackageView{}, fmt.Errorf("%w: %v", manage.ErrNotStarted, err)
		}
	}
	v, _ := c.packageView(id)
	return v, nil
}

func (c *Core) RemovePackage(id string, onlyTrial bool) error {
	return c.removePackage(id, onlyTrial, true)
}

func (c *Core) removePackage(id string, onlyTrial, checkHome bool) error {
	if !host.ValidID(id) {
		return fmt.Errorf("%w: %q is not publisher/name", manage.ErrInvalidID, id)
	}
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	if checkHome {
		if err := c.refuseHomePackage(id); err != nil {
			return err
		}
	}
	p, ok := c.cur.Load().pkgs[id]
	if !ok {
		if !onlyTrial {
			removed, err := c.removeSettings(id)
			if err != nil {
				return fmt.Errorf("package %s is not installed, and the settings it left are not removed: %w", id, err)
			}
			dataRemoved, err := c.removeToolData(id)
			if err != nil {
				return fmt.Errorf("package %s is not installed, and the data it left is not removed: %w", id, err)
			}
			if removed || dataRemoved {
				log.Printf("package %s is not installed: removed the settings and data it left", id)
				return nil
			}
		}
		return fmt.Errorf("%w: package %s is not installed", packages.ErrNotFound, id)
	}
	if onlyTrial && !p.Trial {
		return fmt.Errorf("%w: package %s is no longer on trial, so it stays installed", packages.ErrConflict, id)
	}
	c.reloading.Lock()
	err := c.transact(true, "removing "+id, func(st packages.State) { delete(st, id) }, nil, nil)
	c.reloading.Unlock()
	if err != nil {
		return fmt.Errorf("%w: %v", manage.ErrNotStarted, err)
	}
	c.retire(p)
	if p.Previous != nil {
		c.retire(p.Previous.Restore(id))
	}
	c.counts.Remove(id)
	var left []error
	if forgetErr := c.calls.forget(id); forgetErr != nil {
		log.Printf("removing the state of package %s: %v", id, forgetErr)
		if !errors.Is(forgetErr, pkgstate.ErrSetAside) {
			left = append(left, fmt.Errorf("its state is not removed: %w", forgetErr))
		}
	}
	if _, err := c.removeSettings(id); err != nil {
		log.Printf("removing the settings of package %s: %v", id, err)
		left = append(left, fmt.Errorf("its settings are not removed (remove the package again to retry): %w", err))
	}
	if _, err := c.removeToolData(id); err != nil {
		log.Printf("removing the data of package %s: %v", id, err)
		left = append(left, fmt.Errorf("its data is not removed (remove the package again to retry): %w", err))
	}
	log.Printf("package %s %s removed", id, p.Version)
	if len(left) > 0 {
		return fmt.Errorf("package %s is removed, but %w", id, errors.Join(left...))
	}
	return nil
}

func (c *Core) removeToolData(id string) (bool, error) {
	if c.setup == nil || !host.ValidID(id) {
		return false, nil
	}
	for tool, pkg := range clientPackages {
		if pkg == id && c.setup.hasRecord(tool) {
			return false, fmt.Errorf("%s is still connected, and this folder holds the settings pluxy puts back when it is disconnected (pluxy tool disconnect %s)", tool, tool)
		}
	}
	publisher, name, _ := strings.Cut(id, "/")
	root := filepath.Join(filepath.Dir(c.setup.statePath), toolDataDir)
	dir := filepath.Join(root, publisher, name)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, err
	}
	_ = os.Remove(filepath.Dir(dir))
	_ = os.Remove(root)
	return true, nil
}

func (c *Core) removeSettings(id string) (bool, error) {
	if c.keepsSettingsOnRemove(id) {
		return false, nil
	}
	c.settingsMu.Lock()
	defer c.settingsMu.Unlock()
	return c.settings.Remove(id)
}

func (c *Core) keepsSettingsOnRemove(id string) bool {
	return c.yamlMovedSettingsTarget(id) || c.configRunsManifestOf(id)
}

func (c *Core) configRunsManifestOf(id string) bool {
	b, err := private.ReadFile(c.opts.ConfigPath)
	if err != nil {
		return true
	}
	cfg, err := server.ParseConfig(b, c.opts.ConfigPath)
	if err != nil {
		return true
	}
	if cfg.Extension.Manifest == "" {
		return false
	}
	m, err := host.LoadManifest(cfg.Extension.Manifest)
	return err != nil || m.ID == id
}

func (c *Core) retire(p packages.Installed) {
	c.mu.Lock()
	c.retired = append(c.retired, p)
	c.mu.Unlock()
	c.sweep()
}

func (c *Core) claim(p packages.Installed) (release func()) {
	dir := p.Dir(c.pkgDir)
	c.mu.Lock()
	if c.installing == nil {
		c.installing = map[string]bool{}
	}
	c.installing[dir] = true
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		delete(c.installing, dir)
		c.mu.Unlock()
		c.sweep()
	}
}

func (c *Core) sweep() {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.cur.Load()
	keep := c.retired[:0]
	for _, p := range c.retired {
		if cur, ok := s.pkgs[p.ID]; ok && (cur.Dir(c.pkgDir) == p.Dir(c.pkgDir) || cur.Previous != nil && cur.Previous.Restore(p.ID).Dir(c.pkgDir) == p.Dir(c.pkgDir)) {
			continue
		}
		if c.installing[p.Dir(c.pkgDir)] || c.inUseLocked(p.Dir(c.pkgDir)) {
			keep = append(keep, p)
			continue
		}
		if err := packages.Remove(c.pkgDir, p); err != nil {
			log.Printf("removing the files of package %s %s: %v", p.ID, p.Version, err)
		}
	}
	c.retired = keep
}

func (c *Core) inUseLocked(dir string) bool {
	gens := slices.Clone(c.draining)
	if s := c.cur.Load(); s != nil {
		for _, g := range s.exts {
			gens = append(gens, g)
		}
	}
	for _, g := range gens {
		if !g.Exited() && filepath.Dir(g.Path()) == dir {
			return true
		}
	}
	return false
}

type RegistryView = management.Registry

type RegistryPackage = management.RegistryPackage

type RegistryRelease = management.RegistryRelease

func (c *Core) Registries(ctx context.Context) []RegistryView {
	in := c.installer(c.Config())
	type read struct {
		ix  *packages.Index
		err error
	}
	reads := make([]read, len(in.Registries))
	var wg sync.WaitGroup
	for i, r := range in.Registries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reads[i].ix, reads[i].err = packages.ReadIndex(ctx, in.Client, r, in.Verifier)
		}()
	}
	wg.Wait()
	out := []RegistryView{}
	for i, r := range in.Registries {
		v := RegistryView{Registry: r}
		v.URL = packages.RedactURL(r.URL)
		ix, err := reads[i].ix, reads[i].err
		if err != nil {
			v.Error = err.Error()
			out = append(out, v)
			continue
		}
		if err := c.applyRevocations(revocationSource(r), ix); err != nil {
			v.Error = fmt.Sprintf("registry %s: %v", r.Name, err)
			out = append(out, v)
			continue
		}
		t := ix.Trust()
		v.Signer, v.Official, v.KeyID, v.Bundled = t.Signer, t.Official, t.KeyID, t.Bundled
		for _, id := range slices.Sorted(maps.Keys(ix.Packages)) {
			v.Packages = append(v.Packages, registryPackage(in, ix, id))
		}
		out = append(out, v)
	}
	return out
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}

func registryPackage(in *packages.Installer, ix *packages.Index, id string) RegistryPackage {
	ip := ix.Packages[id]
	kinds := slices.Clone(ip.Kinds)
	if len(kinds) == 0 && ip.Kind != "" {
		kinds = []string{ip.Kind}
	}
	suggest := orEmpty(ip.Suggest)
	if ip.Suggests(packages.SuggestSetup) && !slices.Contains(suggest, packages.SuggestSetup) {
		suggest = append(suggest, packages.SuggestSetup)
	}
	p := RegistryPackage{ID: id, Title: ip.Title, Summary: ip.Summary, Kind: ip.Kind, Kinds: kinds,
		Suggest: suggest, Slots: orEmpty(ip.Slots), Permissions: orEmpty(ip.Permissions), ReadsPrompt: ix.ReadsPrompt(ip), Categories: orEmpty(ip.Categories), Releases: []RegistryRelease{}}
	p.Tier, p.Signer = ix.TierOf(id)
	for _, rel := range ip.Releases {
		reason, _ := ix.Revocation(id, rel.Version)
		why := in.WhyNot(ix, id, rel)
		p.Releases = append(p.Releases, RegistryRelease{Version: rel.Version, Protocol: rel.Protocol,
			Platforms: slices.Sorted(maps.Keys(rel.Artifacts)), RequiresCore: rel.NeedsCore(), Revoked: reason, RunsHere: why == "", WhyNot: why})
	}
	return p
}
