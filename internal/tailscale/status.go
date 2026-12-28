package tailscale

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

const mullvadSuffix = ".mullvad.ts.net"

type rawStatus struct {
	Version        string              `json:"Version"`
	BackendState   string              `json:"BackendState"`
	TUN            bool                `json:"TUN"`
	AuthURL        string              `json:"AuthURL"`
	Self           *rawPeer            `json:"Self"`
	CertDomains    []string            `json:"CertDomains"`
	CurrentTailnet *rawTailnet         `json:"CurrentTailnet"`
	Peer           map[string]*rawPeer `json:"Peer"`
}

type rawTailnet struct {
	Name            string `json:"Name"`
	MagicDNSEnabled bool   `json:"MagicDNSEnabled"`
}

type rawPeer struct {
	ID             string   `json:"ID"`
	HostName       string   `json:"HostName"`
	DNSName        string   `json:"DNSName"`
	OS             string   `json:"OS"`
	TailscaleIPs   []string `json:"TailscaleIPs"`
	Online         bool     `json:"Online"`
	ExitNodeOption bool     `json:"ExitNodeOption"`
}

func (p *rawPeer) node() management.TailscaleNode {
	dns := strings.TrimSuffix(strings.TrimSpace(p.DNSName), ".")
	name := strings.TrimSpace(p.HostName)
	if name == "" {
		name, _, _ = strings.Cut(dns, ".")
	}
	return management.TailscaleNode{Name: name, DNSName: dns, IPs: slices.Clip(append([]string{}, p.TailscaleIPs...)), OS: p.OS, Online: p.Online}
}

func (p *rawPeer) mullvad() bool {
	return p.ExitNodeOption && strings.HasSuffix(strings.TrimSuffix(p.DNSName, "."), mullvadSuffix)
}

func backendState(s string) string {
	switch s {
	case "Running":
		return management.TailscaleRunning
	case "NeedsLogin":
		return management.TailscaleLoggedOut
	case "NeedsMachineAuth":
		return management.TailscaleNeedsApproval
	case "Stopped":
		return management.TailscaleStopped
	case "Starting":
		return management.TailscaleStarting
	case "NoState":
		return management.TailscaleNotRunning
	case "InUseOtherUser":
		return management.TailscaleOtherUser
	}
	return management.TailscaleUnknown
}

type reading struct {
	selfID       string
	state        string
	problem      *Problem
	notes        []Problem
	serveProblem *Problem
	detail       management.TailscaleDetail
	peers        []management.TailscaleNode
	tun          bool

	devicesAtLoopback bool
}

func blank(program string) reading {
	return reading{detail: management.TailscaleDetail{Program: program, Serve: []management.TailscaleRoute{}}}
}

func troubled(program string, p *Problem) reading {
	r := blank(program)
	r.problem = p
	switch p.Code {
	case management.TailscaleProblemNotInstalled:
		r.state = management.TailscaleNotInstalled
	case management.TailscaleProblemNotRunning:
		r.state = management.TailscaleNotRunning
	case management.TailscaleProblemNoAccess:
		r.state = management.TailscaleNoAccess
	default:
		r.state = management.TailscaleUnknown
	}
	return r
}

func parseStatus(b []byte, into *reading) bool {
	var raw rawStatus
	if err := json.Unmarshal(b, &raw); err != nil || raw.BackendState == "" {
		return false
	}
	into.state, into.tun = backendState(raw.BackendState), raw.TUN
	d := &into.detail
	d.Version, d.HTTPS = raw.Version, len(raw.CertDomains) > 0
	if t := raw.CurrentTailnet; t != nil {
		d.Tailnet, d.MagicDNS = strings.TrimSpace(t.Name), t.MagicDNSEnabled
	}
	if into.state == management.TailscaleLoggedOut {
		d.LoginURL = raw.AuthURL
	}
	if raw.Self != nil {
		into.selfID = strings.TrimSpace(raw.Self.ID)
		n := raw.Self.node()
		d.Self = &n
	}
	for _, p := range raw.Peer {
		if p != nil && !p.mullvad() {
			n := p.node()
			n.Online = n.Online && into.state == management.TailscaleRunning
			into.peers = append(into.peers, n)
		}
	}
	slices.SortFunc(into.peers, func(a, b management.TailscaleNode) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.DNSName, b.DNSName))
	})
	return true
}

func (c CLI) read(ctx context.Context, limitSeconds int) reading {
	got := blank(c.Program)
	r := c.run(ctx, "status", "--json")
	if r.timedOut || r.tooLarge || !parseStatus(r.stdout, &got) {
		p := classify(r, "tailscale status", limitSeconds, c.Program)
		if r.ok() {
			p = unreadable("tailscale status")
		}
		return troubled(c.Program, p)
	}
	if got.state != management.TailscaleRunning {
		got.problem = byState(got.state, got.detail.LoginURL, c.Program)
		return got
	}
	got.devicesAtLoopback = !seesDevicesBehindServe(ctx, c.Program)
	if !got.detail.MagicDNS {
		got.problem = magicDNSOff()
	}
	if !got.detail.HTTPS {
		got.notes = append(got.notes, httpsOff())
	}
	routes, problem := c.serveRoutes(ctx, limitSeconds)
	if problem != nil {
		got.notes = append(got.notes, *problem)
		got.serveProblem = problem
	} else {
		got.detail.Serve = routes
	}
	return got
}
