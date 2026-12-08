package packages

import (
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
)

type Previous struct {
	Version     string    `json:"version"`
	Folder      string    `json:"folder,omitempty"`
	Source      Source    `json:"source,omitzero"`
	Registry    string    `json:"registry,omitempty"`
	URL         string    `json:"url,omitempty"`
	SHA256      string    `json:"sha256"`
	Fingerprint string    `json:"fingerprint"`
	Tier        string    `json:"tier,omitempty"`
	Signer      string    `json:"signer,omitempty"`
	Revoked     string    `json:"revoked,omitempty"`
	InstalledAt time.Time `json:"installed_at"`
}

type RolledBack struct {
	From   string    `json:"from"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

func (p *Previous) valid(current string) bool {
	return p == nil || (host.ValidVersion(p.Version) && validFolder(p.Version, p.Folder) && p.Version != current)
}

func (in Installed) AsPrevious() *Previous {
	return &Previous{Version: in.Version, Folder: in.Folder, Source: in.From(), Registry: in.Registry, URL: in.URL, SHA256: in.SHA256,
		Fingerprint: in.Fingerprint, Tier: in.Tier, Signer: in.Signer, Revoked: in.Revoked, InstalledAt: in.InstalledAt}
}

func (p Previous) Restore(id string) Installed {
	return Installed{ID: id, Version: p.Version, Folder: p.Folder, Source: p.Source, Registry: p.Registry, URL: p.URL, SHA256: p.SHA256,
		Fingerprint: p.Fingerprint, Tier: p.Tier, Signer: p.Signer, Revoked: p.Revoked, InstalledAt: p.InstalledAt}
}
