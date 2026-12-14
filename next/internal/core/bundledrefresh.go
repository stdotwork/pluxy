package core

import (
	"context"
	"log"
	"path/filepath"
	"slices"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/server"
)

const bundledFileName = "bundled.json"

type bundledFollowed struct {
	Digest string `json:"digest"`
}

func (c *Core) startFollowingBuild() {
	done := make(chan struct{})
	c.builtFollow = done
	if c.opts.SafeMode || c.opts.Bundled == "" || c.opts.BundledDigest == "" {
		close(done)
		return
	}
	file := &stateFile{path: filepath.Join(StateDir(c.opts.ConfigPath), bundledFileName), version: 1, what: "packages that come with pluxy"}
	var last bundledFollowed
	if file.load(&last) && last.Digest == c.opts.BundledDigest {
		close(done)
		return
	}
	c.upkeep.running.Go(func() {
		defer close(done)
		if c.followBuild(c.bgCtx) {
			file.save(bundledFollowed{Digest: c.opts.BundledDigest})
		}
	})
}

func (c *Core) buildFollowed(ctx context.Context) bool {
	if c.builtFollow == nil {
		return true
	}
	select {
	case <-c.builtFollow:
		return true
	case <-ctx.Done():
		return false
	}
}

func fromBundled(p packages.Installed) bool {
	src := p.From()
	return !p.Trial && src.Kind == packages.SourceRegistry && src.Registry == server.BundledRegistry
}

func (c *Core) followBuild(ctx context.Context) bool {
	in := c.installer(c.Config())
	i := slices.IndexFunc(in.Registries, func(r packages.Registry) bool { return r.Bundled })
	if i < 0 {
		return false
	}
	reg := in.Registries[i]
	ix, err := packages.ReadIndex(ctx, in.Client, reg, in.Verifier)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("error: reading the packages that come with this pluxy: %v; the packages installed from them keep their files", err)
		}
		return false
	}
	if !ix.Trust().Bundled {
		log.Printf("error: the packages in %s are not the ones this pluxy was built with, so the packages installed from them keep their files", reg.URL)
		return false
	}
	if c.applyRevocations(revocationSource(reg), ix) != nil {
		return false
	}
	followed := true
	for _, p := range c.cur.Load().pkgs.Sorted() {
		if ctx.Err() != nil {
			return false
		}
		if fromBundled(p) && !c.followBuildFor(ctx, in, ix, p.ID) {
			followed = false
		}
	}
	return followed && ctx.Err() == nil
}

func (c *Core) followBuildFor(ctx context.Context, in *packages.Installer, ix *packages.Index, id string) bool {
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	p, ok := c.cur.Load().pkgs[id]
	if !ok || !fromBundled(p) || p.Revoked != "" {
		return true
	}
	version, sha256, ok := in.Offer(ix, id)
	if !ok || sha256 == p.SHA256 {
		return true
	}
	if p.Pinned {
		log.Printf("package %s %s is pinned, so it keeps its files; this pluxy comes with %s %s (pluxy ext install %s --registry %s --replace takes them)", id, p.Version, id, version, id, server.BundledRegistry)
		return true
	}
	staged, err := in.Fetch(ctx, packages.Request{Source: sourceOf(p), Version: version, ExpectSHA256: sha256})
	if err == nil {
		_, err = c.commit(staged, InstallRequest{Replace: true}, false)
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("error: package %s %s could not take the files this pluxy comes with (%s %s), so it keeps the ones it has: %v; core tries again at its next start, and pluxy ext install %s --registry %s --replace tries now", id, p.Version, id, version, err, id, server.BundledRegistry)
		}
		return false
	}
	log.Printf("package %s %s now has the files this pluxy comes with (it had %s)", id, version, p.Version)
	return true
}
