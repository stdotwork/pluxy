package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

func (c *Core) Rollback(ctx context.Context, id string) (v PackageView, notice string, err error) {
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	if err := c.refuseHomePackage(id); err != nil {
		return PackageView{}, "", err
	}
	cur, ok := c.cur.Load().pkgs[id]
	if !ok {
		return PackageView{}, "", fmt.Errorf("%w: package %s is not installed", packages.ErrNotFound, id)
	}
	if prev := cur.Previous; prev != nil && prev.Revoked == "" && prev.Source.Updates() {
		src := prev.Source.Latest()
		src.ID = id
		if err := c.readRevocations(ctx, src); err != nil {
			if errors.Is(err, manage.ErrNotStarted) {
				return PackageView{}, "", err
			}
			notice = fmt.Sprintf("the index of %s could not be read, so the rollback went ahead on the revocations core already knew of: %v", src.String(), err)
		}
		cur = c.cur.Load().pkgs[id]
	}
	if v, err = c.rollback(cur, "on request"); err != nil {
		return v, "", err
	}
	if notice != "" {
		log.Printf("package %s: %s", id, notice)
	}
	return v, notice, nil
}

func (c *Core) readRevocations(ctx context.Context, src packages.Source) error {
	in := c.installer(c.Config())
	revoke := c.revokeSeen(in)
	_, _, err := in.ReadSource(ctx, src)
	if rerr := revoke(); rerr != nil {
		return fmt.Errorf("%w: %v", manage.ErrNotStarted, rerr)
	}
	return err
}

func (c *Core) rollback(cur packages.Installed, why string) (PackageView, error) {
	id, prev := cur.ID, cur.Previous
	if prev == nil {
		return PackageView{}, fmt.Errorf("%w: %s %s has no previous version to roll back to", packages.ErrConflict, id, cur.Version)
	}
	if prev.Revoked != "" {
		return PackageView{}, fmt.Errorf("%w: %s; it is not rolled back to", packages.ErrConflict, prev.Revoked)
	}
	back := prev.Restore(id)
	if fp, err := host.Fingerprint(back.Manifest(c.pkgDir)); err != nil || fp != back.Fingerprint {
		return PackageView{}, fmt.Errorf("%w: the files of %s %s are missing or changed since it was installed, so it is not rolled back to; install it again", packages.ErrRefused, id, back.Version)
	}
	back.Enabled, back.Pinned = cur.Enabled, cur.Pinned
	back.RolledBack = &packages.RolledBack{From: cur.Version, Reason: why, At: time.Now().UTC()}
	c.reloading.Lock()
	err := c.transact(true, "rolling back "+id+" from "+cur.Version+" to "+back.Version, func(st packages.State) { st[id] = back }, map[string]bool{id: back.Enabled}, nil)
	c.reloading.Unlock()
	if err != nil {
		return PackageView{}, fmt.Errorf("%w: %v", manage.ErrNotStarted, err)
	}
	c.retire(cur)
	log.Printf("package %s rolled back from %s to %s: %s", id, cur.Version, back.Version, why)
	v, _ := c.packageView(id)
	return v, nil
}

func (c *Core) pokeRollbacks() {
	if c.upkeep == nil {
		return
	}
	select {
	case c.upkeep.crashed <- struct{}{}:
	default:
	}
}

func (c *Core) rollBackCrashed() {
	s := c.cur.Load()
	for id, g := range s.exts {
		p, ok := s.pkgs[id]
		if !ok || p.Previous == nil || g.Path() != p.Manifest(c.pkgDir) || !g.InQuarantine() {
			continue
		}
		after := time.Since(p.InstalledAt)
		if after > autoRollbackWithin {
			continue
		}
		st := g.Status()
		crashes := fmt.Sprintf("%d crashes", st.Crashes)
		if st.Crashes == 1 {
			crashes = "1 crash"
		}
		when := "less than a second"
		if after >= time.Second {
			when = after.Round(time.Second).String()
		}
		why := fmt.Sprintf("it was quarantined %s after it was installed, after %s in a row (last: %s)", when, crashes, st.LastError)
		c.pkgOps.Lock()
		cur, ok := c.cur.Load().pkgs[id]
		var err error
		if ok && cur.Version == p.Version && cur.InstalledAt.Equal(p.InstalledAt) {
			_, err = c.rollback(cur, why)
		}
		c.pkgOps.Unlock()
		if err != nil {
			log.Printf("error: package %s %s %s; rolling back to %s failed: %v", id, p.Version, why, p.Previous.Version, err)
		}
	}
}

func (c *Core) Pin(ctx context.Context, id string, req management.PinRequest) (PackageView, error) {
	if req.Version != "" && !host.ValidVersion(req.Version) {
		return PackageView{}, fmt.Errorf("%w: %q is not a valid version", manage.ErrInvalidInstall, req.Version)
	}
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	cur, ok := c.cur.Load().pkgs[id]
	if !ok {
		return PackageView{}, fmt.Errorf("%w: package %s is not installed", packages.ErrNotFound, id)
	}
	if req.Version != "" && req.Version != cur.Version {
		if err := c.refuseHomePackage(id); err != nil {
			return PackageView{}, err
		}
		if _, err := c.installVersion(ctx, cur, req.Version, req.AllowUnverified, req.ExpectSHA256); err != nil {
			return PackageView{}, err
		}
	}
	return c.setPinned(id, true)
}

func (c *Core) Unpin(id string) (PackageView, error) {
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	return c.setPinned(id, false)
}

func (c *Core) setPinned(id string, pinned bool) (PackageView, error) {
	p, ok := c.cur.Load().pkgs[id]
	if !ok {
		return PackageView{}, fmt.Errorf("%w: package %s is not installed", packages.ErrNotFound, id)
	}
	if p.Pinned != pinned {
		p.Pinned = pinned
		verb := map[bool]string{true: "pinning ", false: "unpinning "}[pinned]
		c.reloading.Lock()
		err := c.transact(true, verb+id, func(st packages.State) { st[id] = p }, nil, nil)
		c.reloading.Unlock()
		if err != nil {
			return PackageView{}, fmt.Errorf("%w: %v", manage.ErrNotStarted, err)
		}
	}
	v, _ := c.packageView(id)
	return v, nil
}
