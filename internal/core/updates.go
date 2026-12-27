package core

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/manage"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const updatesFileName = "updates.json"

var (
	updateCheckEvery   = 24 * time.Hour
	updateCheckTick    = time.Minute
	autoRollbackWithin = 10 * time.Minute
)

type offer struct {
	management.PackageUpdate
	SHA256 string `json:"sha256,omitempty"`
}

type updateCheck struct {
	CheckedAt *time.Time       `json:"checked_at,omitempty"`
	Packages  map[string]offer `json:"packages,omitempty"`
	Errors    []string         `json:"errors,omitempty"`
}

type upkeep struct {
	file     stateFile
	checking sync.Mutex
	crashed  chan struct{}
	running  sync.WaitGroup

	mu   sync.Mutex
	last updateCheck
}

func newUpkeep(stateDir string) *upkeep {
	u := &upkeep{file: newStateFile[updateCheck](stateDir, updatesFileName, "update check", "pluxy looks for extension updates again"), crashed: make(chan struct{}, 1)}
	u.file.load(&u.last)
	return u
}

func (u *upkeep) snapshot() updateCheck {
	u.mu.Lock()
	defer u.mu.Unlock()
	last := u.last
	last.Packages = maps.Clone(last.Packages)
	return last
}

func (u *upkeep) record(last updateCheck) {
	u.mu.Lock()
	u.last = last
	u.mu.Unlock()
	u.file.save(last)
}

func stillOffered(p packages.Installed, o offer) bool {
	rejected := p.RolledBack != nil && p.RolledBack.From == o.Version
	return !p.Pinned && o.Installed == p.Version && !rejected
}

func (c *Core) offer(p packages.Installed) (offer, bool) {
	if c.upkeep == nil {
		return offer{}, false
	}
	c.upkeep.mu.Lock()
	o, ok := c.upkeep.last.Packages[p.ID]
	c.upkeep.mu.Unlock()
	return o, ok && stillOffered(p, o)
}

func (c *Core) offered(p packages.Installed) string {
	if o, ok := c.offer(p); ok {
		return o.Version
	}
	return ""
}

func (c *Core) Updates() management.UpdatesReply {
	last := c.upkeep.snapshot()
	reply := management.UpdatesReply{CheckedAt: last.CheckedAt, Updates: []management.PackageUpdate{}, Errors: slices.Clone(last.Errors)}
	if reply.Errors == nil {
		reply.Errors = []string{}
	}
	for _, p := range c.cur.Load().pkgs.Sorted() {
		if o, ok := last.Packages[p.ID]; ok && stillOffered(p, o) {
			reply.Updates = append(reply.Updates, o.PackageUpdate)
		}
	}
	return reply
}

func sourceKey(p packages.Installed) string {
	src := p.From().Latest()
	switch src.Kind {
	case packages.SourceRegistry:
		if src.Registry == "" {
			return "registry\x00\x00" + p.ID
		}
		return "registry\x00" + src.Registry
	case packages.SourceURL:
		return "url\x00" + src.URL
	}
	return "github\x00" + src.Repo
}

func (c *Core) CheckUpdates(ctx context.Context) management.UpdatesReply {
	_, reply := c.checkUpdates(ctx)
	return reply
}

func (c *Core) checkUpdates(ctx context.Context) (updateCheck, management.UpdatesReply) {
	c.upkeep.checking.Lock()
	defer c.upkeep.checking.Unlock()
	in := c.installer(c.Config())
	indexes := map[string]*packages.Index{}
	failed := map[string]bool{}
	var errs []string
	reads := make([]struct {
		ix  *packages.Index
		err error
	}, len(in.Registries))
	var wg sync.WaitGroup
	for i, r := range in.Registries {
		wg.Go(func() { reads[i].ix, reads[i].err = packages.ReadIndex(ctx, in.Client, r, in.Verifier) })
	}
	wg.Wait()
	for i, r := range in.Registries {
		key := "registry\x00" + r.Name
		if err := reads[i].err; err != nil {
			errs, failed[key] = append(errs, err.Error()), true
			continue
		}
		if err := c.applyRevocations(revocationSource(r), reads[i].ix); err != nil {
			errs, failed[key] = append(errs, fmt.Sprintf("registry %s: %v", r.Name, err)), true
			continue
		}
		indexes[key] = reads[i].ix
	}
	now := time.Now().UTC()
	check := updateCheck{CheckedAt: &now, Packages: map[string]offer{}}
	for _, p := range c.cur.Load().pkgs.Sorted() {
		src := p.From()
		if !src.Updates() || p.Pinned {
			continue
		}
		key := sourceKey(p)
		ix, ok := indexes[key]
		if !ok && !failed[key] {
			var err error
			if _, ix, err = in.ReadSource(ctx, sourceOf(p)); err != nil {
				errs, failed[key] = append(errs, fmt.Sprintf("%s: %v", src.String(), err)), true
				continue
			}
			if err := c.applyRevocations(src, ix); err != nil {
				errs, failed[key] = append(errs, fmt.Sprintf("%s: %v", src.String(), err)), true
				continue
			}
			indexes[key] = ix
		}
		if ix == nil {
			continue
		}
		version, sha256, ok := in.Update(ix, p)
		if !ok {
			continue
		}
		tier, signer := ix.TierOf(p.ID)
		check.Packages[p.ID] = offer{PackageUpdate: management.PackageUpdate{ID: p.ID, Installed: p.Version, Version: version, Tier: tier, Signer: signer}, SHA256: sha256}
	}
	check.Errors = errs
	c.upkeep.record(check)
	reply := c.Updates()
	for _, o := range reply.Updates {
		log.Printf("package %s: %s is offered as an update of %s", o.ID, o.Version, o.Installed)
	}
	c.pokePackageEvents()
	return check, reply
}

func sourceOf(p packages.Installed) packages.Source {
	src := p.From().Latest()
	src.ID = p.ID
	return src
}

func (c *Core) installVersion(ctx context.Context, cur packages.Installed, version string, allowUnverified bool, expectSHA256 string) (PackageView, error) {
	src := cur.From()
	if !src.Updates() {
		return PackageView{}, fmt.Errorf("%w: %s is installed from %s, which has only the version it holds; install it from there again", packages.ErrRefused, cur.ID, src.String())
	}
	staged, err := c.fetch(ctx, packages.Request{Source: sourceOf(cur), Version: version, AllowUnverified: allowUnverified, ExpectSHA256: expectSHA256})
	if err != nil {
		return PackageView{}, err
	}
	return c.commit(staged, InstallRequest{}, true)
}

func (c *Core) InstallUpdate(ctx context.Context, id string, req management.UpdateRequest) (PackageView, error) {
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	cur, ok := c.cur.Load().pkgs[id]
	if !ok {
		return PackageView{}, fmt.Errorf("%w: package %s is not installed", packages.ErrNotFound, id)
	}
	if cur.Pinned {
		return PackageView{}, fmt.Errorf("%w: %s is pinned at %s; unpin it to update it", packages.ErrConflict, id, cur.Version)
	}
	o, ok := c.offer(cur)
	if !ok {
		return PackageView{}, fmt.Errorf("%w: no update is offered for %s %s; check for updates first", packages.ErrConflict, id, cur.Version)
	}
	return c.installVersion(ctx, cur, o.Version, req.AllowUnverified, req.ExpectSHA256)
}

func autoUpdates(p packages.Installed, o management.PackageUpdate) bool {
	return !p.Pinned && o.Installed == p.Version && p.Tier == packages.TierVerified && o.Tier == packages.TierVerified && p.Signer != "" && o.Signer == p.Signer
}

func (c *Core) autoUpdateOn() bool {
	cfg := c.Config()
	return cfg != nil && cfg.Packages.UpdateCheck && cfg.Packages.AutoUpdate
}

func (c *Core) autoUpdate(ctx context.Context, check updateCheck) {
	for _, id := range slices.Sorted(maps.Keys(check.Packages)) {
		c.autoInstall(ctx, check.Packages[id])
	}
}

func (c *Core) autoInstall(ctx context.Context, o offer) {
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	p, ok := c.cur.Load().pkgs[o.ID]
	if !ok || !stillOffered(p, o) || !autoUpdates(p, o.PackageUpdate) || !c.autoUpdateOn() || c.homeOfPackage(p.ID) != "" {
		return
	}
	fail := func(err error) {
		log.Printf("error: updating package %s from %s to %s on its own: %v", p.ID, p.Version, o.Version, err)
	}
	staged, err := c.fetch(ctx, packages.Request{Source: sourceOf(p), Version: o.Version, ExpectSHA256: o.SHA256})
	if err != nil {
		fail(err)
		return
	}
	if staged.Tier != packages.TierVerified || staged.Signer != p.Signer {
		staged.Discard()
		fail(fmt.Errorf("%w: the release is now %s by %q, not verified by %s as the installed version is, so it waits for a person", packages.ErrRefused, staged.Tier, staged.Signer, p.Signer))
		return
	}
	if !c.autoUpdateOn() {
		staged.Discard()
		return
	}
	v, err := c.commit(staged, InstallRequest{}, true)
	if err != nil {
		fail(err)
		return
	}
	log.Printf("package %s updated on its own from %s to %s (verified by %s)", p.ID, p.Version, v.Version, v.Signer)
}

func (c *Core) checkWhenDue() {
	cfg := c.Config()
	if cfg == nil || !cfg.Packages.UpdateCheck {
		return
	}
	if last := c.upkeep.snapshot().CheckedAt; last != nil && time.Since(*last) < updateCheckEvery {
		return
	}
	check, _ := c.checkUpdates(c.bgCtx)
	c.autoUpdate(c.bgCtx, check)
}

func (c *Core) startUpkeep() {
	c.upkeep.running.Add(2)
	go func() {
		defer c.upkeep.running.Done()
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-c.upkeep.crashed:
				c.rollBackCrashed()
			}
		}
	}()
	go func() {
		defer c.upkeep.running.Done()
		if c.opts.SafeMode {
			return
		}
		tick := time.NewTicker(updateCheckTick)
		defer tick.Stop()
		for {
			c.checkWhenDue()
			select {
			case <-c.bgCtx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

func (c *Core) handleUpdates(m *server.Management) {
	m.Handle("GET /packages/updates", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.Updates())
	})
	m.Handle("POST /packages/updates/check", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.CheckUpdates(r.Context()))
	})
	m.Handle("POST /packages/{publisher}/{name}/update", func(w http.ResponseWriter, r *http.Request) {
		var req management.UpdateRequest
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		v, err := c.InstallUpdate(r.Context(), manage.PackageID(r), req)
		manage.WriteInstalled(w, v, err, c.ModelClash)
	})
	m.Handle("POST /packages/{publisher}/{name}/rollback", func(w http.ResponseWriter, r *http.Request) {
		v, notice, err := c.Rollback(r.Context(), manage.PackageID(r))
		if err != nil {
			manage.WritePackage(w, v, err)
			return
		}
		respond.JSON(w, http.StatusOK, management.PackageReply{Package: v, Notice: notice})
	})
	m.Handle("POST /packages/{publisher}/{name}/pin", func(w http.ResponseWriter, r *http.Request) {
		var req management.PinRequest
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		v, err := c.Pin(r.Context(), manage.PackageID(r), req)
		manage.WritePackage(w, v, err)
	})
	m.Handle("POST /packages/{publisher}/{name}/unpin", func(w http.ResponseWriter, r *http.Request) {
		v, err := c.Unpin(manage.PackageID(r))
		manage.WritePackage(w, v, err)
	})
}
