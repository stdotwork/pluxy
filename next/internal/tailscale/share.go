package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"time"

	"github.com/stdotwork/pluxy/next/internal/network"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/management"
)

var (
	changeLimit = 20 * time.Second
	RepairEvery = 30 * time.Second
	httpsPorts  = []int{443, 8443}
	httpPorts   = []int{80, 8080}
)

type record struct {
	Port    int       `json:"port"`
	Scheme  string    `json:"scheme"`
	Target  string    `json:"target"`
	DNSName string    `json:"dns_name"`
	Since   time.Time `json:"since"`
	Off     bool      `json:"off,omitempty"`
}

func (r record) url() string {
	if r.DNSName == "" {
		return ""
	}
	if r.Scheme == "https" && r.Port == 443 {
		return r.Scheme + "://" + r.DNSName
	}
	return r.Scheme + "://" + net.JoinHostPort(r.DNSName, strconv.Itoa(r.Port))
}

func (r record) ours(rt management.TailscaleRoute) bool {
	return rt.Port == r.Port && rt.Scheme == r.Scheme && rt.Path == "/" && rt.Target == r.Target && !rt.Foreground
}

func refuse(p *Problem) *network.Refusal {
	switch p.Code {
	case management.TailscaleProblemNoAnswer:
		return &network.Refusal{Status: http.StatusGatewayTimeout, Problem: *p}
	case management.TailscaleProblemFailed:
		return &network.Refusal{Status: http.StatusBadGateway, Problem: *p}
	}
	return &network.Refusal{Status: http.StatusConflict, Problem: *p}
}

func Target(listen string, tls bool) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || port == "0" {
		return "", fmt.Errorf("core's address %q has no port Tailscale could forward to", listen)
	}
	switch ip, err := netip.ParseAddr(host); {
	case host == "" || err == nil && ip == netip.IPv4Unspecified():
		host = "127.0.0.1"
	case err == nil && ip == netip.IPv6Unspecified():
		host = "::1"
	}
	scheme := "http"
	if tls {
		scheme = "https+insecure"
	}
	return scheme + "://" + net.JoinHostPort(host, port), nil
}

func shareOf(r record, state string, p *Problem) management.NetworkShare {
	since := r.Since
	return management.NetworkShare{State: state, URL: r.url(), Target: r.Target, Since: &since, Problem: p}
}

func (m *Method) currentShare() management.NetworkShare {
	m.shareMu.Lock()
	defer m.shareMu.Unlock()
	return m.current
}

func (m *Method) setShare(sh management.NetworkShare) {
	now := time.Now().UTC()
	sh.CheckedAt = &now
	m.shareMu.Lock()
	m.current = sh
	m.shareMu.Unlock()
}

func (m *Method) load() (record, bool) {
	b, err := private.ReadFile(m.shareFile)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			m.logf("tailscale: reading %s: %v", m.shareFile, err)
		}
		return record{}, false
	}
	var r record
	if json.Unmarshal(b, &r) != nil || r.Port <= 0 || r.Target == "" || (r.Scheme != "http" && r.Scheme != "https") {
		m.logf("tailscale: %s is not a share pluxy recorded; it is ignored", m.shareFile)
		return record{}, false
	}
	return r, true
}

func (m *Method) save(r record) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return private.WritePath(m.shareFile, append(b, '\n'), private.WriteOptions{})
}

func (m *Method) forget() error {
	if err := os.Remove(m.shareFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (m *Method) cli() (CLI, *Problem) {
	c, err := Find(m.getenv)
	if err != nil {
		return CLI{}, notInstalled(err)
	}
	return c, nil
}

func (m *Method) target() (string, error) {
	listen, tls := m.forward()
	return Target(listen, tls)
}

func portTaken(ports []int) *Problem {
	return &Problem{Code: management.TailscaleProblemPortTaken,
		Message: fmt.Sprintf("Tailscale already serves something else on ports %d and %d of this computer, and pluxy changes only what it set up itself.", ports[0], ports[1]),
		Fix:     "free one of those ports: tailscale serve status lists what is served, and tailscale serve --https=<port> off (or --http=<port>) turns it off"}
}

func funnelOn(port int) *Problem {
	return &Problem{Code: management.TailscaleProblemFunnelOn,
		Message: fmt.Sprintf("Tailscale Funnel is on for port %d of this computer, which would put pluxy on the internet. pluxy shares only on your tailnet.", port),
		Fix:     fmt.Sprintf("turn Funnel off for that port: tailscale funnel --https=%d off", port)}
}

func unshareable(err error) *Problem {
	return &Problem{Code: management.TailscaleProblemUnshareable,
		Message: "pluxy cannot be shared on the tailnet: " + err.Error() + ".",
		Fix:     "give core an address with a port: pluxy settings set listen=127.0.0.1:7589"}
}

func onPort(routes []management.TailscaleRoute, port int) []management.TailscaleRoute {
	var out []management.TailscaleRoute
	for _, r := range routes {
		if r.Port == port {
			out = append(out, r)
		}
	}
	return out
}

func (c CLI) change(ctx context.Context, args ...string) *Problem {
	ctx, cancel := context.WithTimeout(ctx, changeLimit)
	defer cancel()
	r := c.run(ctx, args...)
	if r.ok() {
		return nil
	}
	return classifyChange(r, int(changeLimit.Seconds()))
}

func serveArgs(scheme string, port int, target string) []string {
	return []string{"serve", "--bg", "--" + scheme + "=" + strconv.Itoa(port), target}
}

func offArgs(scheme string, port int) []string {
	return []string{"serve", "--" + scheme + "=" + strconv.Itoa(port), "--set-path=/", "off"}
}

func (m *Method) readFresh(ctx context.Context, c CLI) reading {
	ctx, cancel := context.WithTimeout(ctx, m.limit)
	defer cancel()
	return c.read(ctx, m.seconds())
}

func (m *Method) routes(ctx context.Context, c CLI) ([]management.TailscaleRoute, *Problem) {
	ctx, cancel := context.WithTimeout(ctx, m.limit)
	defer cancel()
	return c.serveRoutes(ctx, m.seconds())
}

func (m *Method) Share(ctx context.Context) error {
	m.change.Lock()
	defer m.change.Unlock()
	target, err := m.target()
	if err != nil {
		return refuse(unshareable(err))
	}
	c, p := m.cli()
	if p != nil {
		return refuse(p)
	}
	st := m.readFresh(ctx, c)
	if st.problem != nil {
		return refuse(st.problem)
	}
	if st.detail.Self == nil || st.detail.Self.DNSName == "" {
		return refuse(magicDNSOff())
	}
	routes, p := m.routes(ctx, c)
	if p != nil {
		return refuse(p)
	}
	old, had := m.load()
	scheme, ports := "http", httpPorts
	if st.detail.HTTPS {
		scheme, ports = "https", httpsPorts
	}
	want := record{Scheme: scheme, Target: target, DNSName: st.detail.Self.DNSName, Since: time.Now().UTC()}
	mine := func(rt management.TailscaleRoute) bool {
		w := want
		w.Port = rt.Port
		return w.ours(rt) || had && old.ours(rt)
	}
	chosen, already := 0, false
	for _, port := range ports {
		on := onPort(routes, port)
		all := true
		for _, rt := range on {
			all = all && mine(rt)
		}
		if !all {
			continue
		}
		chosen = port
		want.Port = port
		already = len(on) == 1 && on[0].Target == target
		for _, rt := range on {
			if rt.Funnel {
				return refuse(funnelOn(port))
			}
		}
		break
	}
	if chosen == 0 {
		return refuse(portTaken(ports))
	}
	if already && had && old.Port == chosen && !old.Off {
		want.Since = old.Since
	}
	if !already {
		if p := c.change(ctx, serveArgs(scheme, chosen, target)...); p != nil {
			return refuse(p)
		}
	}
	routes, p = m.routes(ctx, c)
	if p != nil {
		return refuse(p)
	}
	served := false
	for _, rt := range onPort(routes, chosen) {
		if rt.Funnel {
			_ = c.change(ctx, offArgs(scheme, chosen)...)
			return refuse(funnelOn(chosen))
		}
		served = served || want.ours(rt)
	}
	if !served {
		return refuse(failed("it took the change, but does not list pluxy among what it serves"))
	}
	if had && (old.Port != chosen || old.Scheme != scheme) {
		for _, rt := range onPort(routes, old.Port) {
			if old.ours(rt) {
				if p := c.change(ctx, offArgs(old.Scheme, old.Port)...); p != nil {
					m.logf("tailscale: removing pluxy's earlier route on port %d: %s", old.Port, p.Code)
				}
			}
		}
	}
	if err := m.save(want); err != nil {
		return err
	}
	m.setShare(shareOf(want, management.ShareOn, nil))
	return nil
}

func (m *Method) Unshare(ctx context.Context) error {
	m.change.Lock()
	defer m.change.Unlock()
	r, ok := m.load()
	if !ok {
		m.setShare(management.NetworkShare{State: management.ShareOff})
		return nil
	}
	if !r.Off {
		r.Off = true
		if err := m.save(r); err != nil {
			return err
		}
	}
	if p := m.removeOwn(ctx, r); p != nil {
		m.setShare(shareOf(r, management.ShareTrouble, p))
		m.poke()
		return refuse(p)
	}
	return nil
}

func (m *Method) removeOwn(ctx context.Context, r record) *Problem {
	c, p := m.cli()
	if p != nil {
		return p
	}
	routes, p := m.routes(ctx, c)
	if p != nil {
		return p
	}
	for _, rt := range onPort(routes, r.Port) {
		if r.ours(rt) {
			if p := c.change(ctx, offArgs(r.Scheme, r.Port)...); p != nil {
				return p
			}
		}
	}
	if err := m.forget(); err != nil {
		return failed("pluxy could not remove its record of the share: " + err.Error())
	}
	m.setShare(management.NetworkShare{State: management.ShareOff})
	return nil
}

func (m *Method) poke() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Method) Run(ctx context.Context) {
	t := time.NewTicker(RepairEvery)
	defer t.Stop()
	for {
		m.Check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.wake:
		}
	}
}

func (m *Method) Check(ctx context.Context) {
	m.change.Lock()
	defer m.change.Unlock()
	r, ok := m.load()
	if !ok {
		m.setShare(management.NetworkShare{State: management.ShareOff})
		return
	}
	if r.Off {
		if p := m.removeOwn(ctx, r); p != nil {
			m.setShare(shareOf(r, management.ShareTrouble, p))
		}
		return
	}
	trouble := func(p *Problem) { m.setShare(shareOf(r, management.ShareTrouble, p)) }
	c, p := m.cli()
	if p != nil {
		trouble(p)
		return
	}
	routes, p := m.routes(ctx, c)
	if p != nil {
		trouble(p)
		return
	}
	target, err := m.target()
	if err != nil {
		trouble(unshareable(err))
		return
	}
	ours, other := false, false
	for _, rt := range onPort(routes, r.Port) {
		if rt.Funnel {
			if r.ours(rt) {
				if p := c.change(ctx, offArgs(r.Scheme, r.Port)...); p != nil {
					m.logf("tailscale: Funnel is on for port %d, and taking pluxy's share off it failed: %s", r.Port, p.Code)
				} else {
					m.logf("tailscale: Funnel is on for port %d, so pluxy took its share off that port", r.Port)
				}
			}
			trouble(funnelOn(r.Port))
			return
		}
		if r.ours(rt) {
			ours = true
		} else {
			other = true
		}
	}
	switch {
	case other:
		trouble(&Problem{Code: management.TailscaleProblemPortTaken,
			Message: fmt.Sprintf("Tailscale now serves something else on port %d, where pluxy was shared; pluxy leaves it as it is.", r.Port),
			Fix:     "pluxy network unshare tailscale, then pluxy network share tailscale, shares pluxy on a free port"})
		return
	case ours && r.Target == target:
		m.setShare(shareOf(r, management.ShareOn, nil))
		return
	}
	st := m.readFresh(ctx, c)
	if st.problem != nil {
		trouble(st.problem)
		return
	}
	if r.Scheme == "https" && !st.detail.HTTPS {
		trouble(&Problem{Code: management.TailscaleProblemHTTPSOff,
			Message: "HTTPS certificates are off on this tailnet now, so pluxy's https share cannot be put back.",
			Fix:     "turn HTTPS certificates on again (" + DNSSettings + "), or run pluxy network share tailscale to share over http"})
		return
	}
	if p := c.change(ctx, serveArgs(r.Scheme, r.Port, target)...); p != nil {
		trouble(p)
		return
	}
	if ours {
		m.logf("tailscale: core's address changed, so pluxy's share on port %d now forwards to it", r.Port)
	} else {
		m.logf("tailscale: pluxy's share on port %d was gone; pluxy put it back", r.Port)
	}
	r.Target = target
	if st.detail.Self != nil && st.detail.Self.DNSName != "" {
		r.DNSName = st.detail.Self.DNSName
	}
	if err := m.save(r); err != nil {
		m.logf("tailscale: saving %s: %v", m.shareFile, err)
	}
	m.setShare(shareOf(r, management.ShareOn, nil))
}
