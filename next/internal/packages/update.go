package packages

import (
	"context"
	"slices"

	"github.com/stdotwork/pluxy/next/internal/host"
)

func (ix *Index) Newer(id, installed string, protocols []int, platform, core string) (string, bool) {
	p, ok := ix.Packages[id]
	if !ok {
		return "", false
	}
	at := slices.IndexFunc(p.Releases, func(r Release) bool { return r.Version == installed })
	if at < 0 {
		return "", false
	}
	for _, r := range p.Releases[:at] {
		if order, ok := host.CompareVersions(r.Version, installed); !ok || order <= 0 {
			continue
		}
		if ix.fits(id, p, r, protocols, platform, core) == nil {
			return r.Version, true
		}
	}
	return "", false
}

func (s Source) Updates() bool {
	switch s.Kind {
	case SourceRegistry, SourceURL, SourceGitHub:
		return true
	}
	return false
}

func (s Source) Latest() Source {
	if s.Kind == SourceGitHub {
		s.Tag = ""
	}
	return s
}

func (in *Installer) ReadSource(ctx context.Context, src Source) (Registry, *Index, error) {
	return in.index(ctx, in.client(), src)
}

func (in *Installer) Offer(ix *Index, id string) (version, sha256 string, ok bool) {
	r, art, _, err := ix.pick(id, "", in.Protocols, Platform, in.CoreVersion)
	return r.Version, art.SHA256, err == nil
}

func (in *Installer) Update(ix *Index, p Installed) (version, sha256 string, ok bool) {
	if version, ok = ix.Newer(p.ID, p.Version, in.Protocols, Platform, in.CoreVersion); !ok {
		return "", "", false
	}
	_, art, _, err := ix.pick(p.ID, version, in.Protocols, Platform, in.CoreVersion)
	if err != nil {
		return "", "", false
	}
	return version, art.SHA256, true
}
