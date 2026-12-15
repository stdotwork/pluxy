package tailscale

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/management"
)

const mullvadSuffix = ".mullvad.ts.net"

type rawStatus struct {
	Version        string              `json:"Version"`
	BackendState   string              `json:"BackendState"`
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
	}
	return management.TailscaleUnknown
}

func parseStatus(b []byte) (management.TailscaleStatus, bool) {
	var raw rawStatus
	if err := json.Unmarshal(b, &raw); err != nil || raw.BackendState == "" {
		return management.TailscaleStatus{}, false
	}
	s := management.TailscaleStatus{
		State:   backendState(raw.BackendState),
		Version: raw.Version,
		Notes:   []management.TailscaleProblem{},
		Peers:   []management.TailscaleNode{},
		Serve:   []management.TailscaleRoute{},
		HTTPS:   len(raw.CertDomains) > 0,
	}
	if t := raw.CurrentTailnet; t != nil {
		s.Tailnet, s.MagicDNS = strings.TrimSpace(t.Name), t.MagicDNSEnabled
	}
	if s.State == management.TailscaleLoggedOut {
		s.LoginURL = raw.AuthURL
	}
	if raw.Self != nil {
		n := raw.Self.node()
		s.Self = &n
	}
	for _, p := range raw.Peer {
		if p != nil && !p.mullvad() {
			s.Peers = append(s.Peers, p.node())
		}
	}
	slices.SortFunc(s.Peers, func(a, b management.TailscaleNode) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.DNSName, b.DNSName))
	})
	return s, true
}

func (c CLI) Status(ctx context.Context) management.TailscaleStatus {
	s := management.TailscaleStatus{Program: c.Program, Notes: []management.TailscaleProblem{}, Peers: []management.TailscaleNode{}, Serve: []management.TailscaleRoute{}}
	r := c.run(ctx, readLimit, "status", "--json")
	parsed, ok := parseStatus(r.stdout)
	if r.timedOut || r.tooLarge || !ok {
		s.Problem = classify(r, int(readLimit.Seconds()))
		if r.ok() {
			s.Problem = failed("its status is not in a form pluxy reads")
		}
		s.State = stateOf(s.Problem)
		return s
	}
	parsed.Program = c.Program
	s = parsed
	if s.State != management.TailscaleRunning {
		s.Problem = byState(s.State, s.LoginURL)
		return s
	}
	if !s.MagicDNS {
		s.Problem = magicDNSOff()
	}
	if !s.HTTPS {
		s.Notes = append(s.Notes, httpsOff())
	}
	routes, problem := c.ServeRoutes(ctx)
	if problem != nil {
		s.Notes = append(s.Notes, *problem)
	} else {
		s.Serve = routes
	}
	return s
}

func stateOf(p *Problem) string {
	switch p.Code {
	case management.TailscaleProblemNotInstalled:
		return management.TailscaleNotInstalled
	case management.TailscaleProblemNotRunning:
		return management.TailscaleNotRunning
	case management.TailscaleProblemNoAccess:
		return management.TailscaleNoAccess
	}
	return management.TailscaleUnknown
}

func Status(ctx context.Context, getenv func(string) string) management.TailscaleStatus {
	c, err := Find(getenv)
	if err != nil {
		p := notInstalled(err)
		return management.TailscaleStatus{State: management.TailscaleNotInstalled, Problem: p, Notes: []management.TailscaleProblem{}, Peers: []management.TailscaleNode{}, Serve: []management.TailscaleRoute{}}
	}
	return c.Status(ctx)
}
