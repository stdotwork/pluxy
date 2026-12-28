package tailscale

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/network"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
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
	NodeID  string    `json:"node_id,omitempty"`
	Since   time.Time `json:"since"`
	Off     bool      `json:"off,omitempty"`
	Adopted bool      `json:"adopted,omitempty"`
	Next    *record   `json:"next,omitempty"`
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
	case management.TailscaleProblemInvalidOptions:
		return &network.Refusal{Status: http.StatusBadRequest, Problem: *p}
	case management.TailscaleProblemNoAnswer:
		return &network.Refusal{Status: http.StatusGatewayTimeout, Problem: *p}
	case management.TailscaleProblemFailed:
		return &network.Refusal{Status: http.StatusBadGateway, Problem: *p}
	}
	return &network.Refusal{Status: http.StatusConflict, Problem: *p}
}

func Target(listen string, tls, dualStack bool) (string, *Problem) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || port == "0" {
		return "", &Problem{Code: management.TailscaleProblemUnshareable,
			Message: fmt.Sprintf("pluxy cannot be shared on the tailnet: core's address %q has no port Tailscale could forward to.", listen),
			Fix:     "give core an address with a port: pluxy settings set listen=127.0.0.1:7589"}
	}
	ip, err := netip.ParseAddr(host)
	ip = ip.Unmap()
	switch {
	case host == "" || err == nil && (ip == netip.IPv4Unspecified() || ip == netip.AddrFrom4([4]byte{127, 0, 0, 1})):
		host = "127.0.0.1"
	case err == nil && ip == netip.IPv6Unspecified() && dualStack:
		host = "127.0.0.1"
	case err == nil && (ip == netip.IPv6Unspecified() || ip == netip.IPv6Loopback()), err != nil && thismachine.IsLoopback(host):
		host = "localhost"
	default:
		return "", &Problem{Code: management.TailscaleProblemUnshareable,
			Message: fmt.Sprintf("core listens only on %s, and Tailscale forwards only to this computer's own 127.0.0.1 or localhost.", host),
			Fix:     fmt.Sprintf("make core listen on 127.0.0.1 or on every address: pluxy settings set listen=127.0.0.1:%s (or listen=0.0.0.0:%s)", port, port)}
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

func checkRecord(b []byte) error {
	var r record
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	valid := func(r record) bool {
		return r.Port > 0 && r.Target != "" && (r.Scheme == "http" || r.Scheme == "https")
	}
	if !valid(r) || r.Next != nil && (!valid(*r.Next) || r.Next.Next != nil || r.Next.Port == r.Port || r.Next.Off || r.Adopted) {
		return errors.New("it is not a share pluxy recorded")
	}
	return nil
}

func (m *Method) load() (record, bool) {
	var r record
	b, err := m.file.Load()
	if err != nil {
		return r, false
	}
	return r, json.Unmarshal(b, &r) == nil
}

func (m *Method) save(r record) error { return m.file.SaveJSON(r) }

func (m *Method) forget() error { return m.file.Remove() }

func (m *Method) cli() (CLI, *Problem) {
	c, err := Find(m.getenv)
	if err != nil {
		return CLI{}, notInstalled(err)
	}
	return c, nil
}

func (m *Method) target() (string, *Problem) {
	listen, tls := m.listen()
	return Target(listen, tls, m.dualStack)
}

func takesNoOptions(options json.RawMessage) *Problem {
	if len(bytes.TrimSpace(options)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(options))
	dec.DisallowUnknownFields()
	var none struct{}
	if err := dec.Decode(&none); err != nil {
		return &Problem{Code: management.TailscaleProblemInvalidOptions,
			Message: "Tailscale takes no share options: " + err.Error() + ".",
			Fix:     "send no body, or an empty object {}"}
	}
	return nil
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
	return classifyChange(r, int(changeLimit.Seconds()), c.Program)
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

func (r record) routes(st reading) ([]management.TailscaleRoute, *Problem) {
	if p := r.owner(st); p != nil {
		return nil, p
	}
	if st.serveProblem != nil {
		return nil, st.serveProblem
	}
	return forHost(st.detail.Serve, st.detail.Self.DNSName), nil
}

func (r record) owner(st reading) *Problem {
	if st.problem != nil {
		return st.problem
	}
	if st.detail.Self == nil || st.detail.Self.DNSName == "" {
		return &Problem{Code: management.TailscaleProblemFailed,
			Message: "Tailscale did not report this computer's DNS name, so pluxy cannot check its share.",
			Fix:     "wait for Tailscale to report this computer's name and try again"}
	}
	dns := sameName(st.detail.Self.DNSName)
	for _, route := range []*record{&r, r.Next} {
		if route == nil {
			continue
		}
		matches := sameName(route.DNSName) == dns
		if route.NodeID != "" {
			if st.selfID == "" {
				return &Problem{Code: management.TailscaleProblemFailed,
					Message: "Tailscale did not report the node ID pluxy needs to check this share.",
					Fix:     "wait for Tailscale to report this computer's ID in tailscale status --json and try again"}
			}
			_, oldTailnet, _ := strings.Cut(sameName(route.DNSName), ".")
			_, tailnet, _ := strings.Cut(dns, ".")
			matches = route.NodeID == st.selfID && oldTailnet == tailnet
		}
		if !matches {
			return &Problem{Code: management.TailscaleProblemOtherUser,
				Message: "pluxy cannot confirm this is the Tailscale profile that shared " + r.DNSName + ".",
				Fix:     "switch back to that Tailscale profile and wait for its name to appear before trying again"}
		}
	}
	return nil
}

func (m *Method) Share(ctx context.Context, options json.RawMessage) error {
	if p := takesNoOptions(options); p != nil {
		return refuse(p)
	}
	m.change.Lock()
	defer m.change.Unlock()
	target, p := m.target()
	if p != nil {
		return refuse(p)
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
	if st.serveProblem != nil {
		return refuse(st.serveProblem)
	}
	routes := forHost(st.detail.Serve, st.detail.Self.DNSName)
	old, had := m.load()
	if had {
		if p := old.owner(st); p != nil {
			return m.pending(old, p)
		}
	}
	if old.Next != nil {
		if p := m.finishMove(ctx, c, &old, routes); p != nil {
			return m.pending(old, p)
		}
		st = m.readFresh(ctx, c)
		routes, p = old.routes(st)
		if p != nil {
			return refuse(p)
		}
	}
	scheme, ports := "http", httpPorts
	if st.detail.HTTPS {
		scheme, ports = "https", httpsPorts
	}
	want := record{Scheme: scheme, Target: target, DNSName: st.detail.Self.DNSName, NodeID: st.selfID, Since: time.Now().UTC()}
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
		if already {
			want.Adopted = !(had && old.ours(on[0])) || old.Adopted
		}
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
	saved := want
	if had && !old.Adopted && old.Port != chosen && slices.ContainsFunc(routes, old.ours) {
		saved = old
		saved.Off = false
		saved.Next = &want
	}
	if !already || saved.Next != nil {
		if err := m.save(saved); err != nil {
			return err
		}
	}
	if !already {
		if had && old.Adopted && old.Port == chosen {
			m.logf("tailscale: the route on port %d was there before pluxy shared core and forwards to %s; pluxy now forwards it to %s and counts it as its own, so unshare removes it", chosen, old.Target, target)
		}
		if p := c.change(ctx, serveArgs(scheme, chosen, target)...); p != nil {
			if p.Code == management.TailscaleProblemNoAnswer || ctx.Err() != nil {
				return m.pending(saved, p)
			}
			if saved.Next != nil {
				after, problem := saved.routes(m.readFresh(ctx, c))
				if problem != nil || slices.ContainsFunc(after, want.ours) {
					return m.pending(saved, p)
				}
			}
			m.putBack(old, had)
			return refuse(p)
		}
	}
	maybeChanged := func(p *Problem) error {
		if already && saved.Next == nil {
			return refuse(p)
		}
		return m.pending(saved, p)
	}
	routes, p = saved.routes(m.readFresh(ctx, c))
	if p != nil {
		return maybeChanged(p)
	}
	if saved.Next != nil {
		if p := m.finishMove(ctx, c, &saved, routes); p != nil {
			return m.pending(saved, p)
		}
		if saved.Port != chosen {
			return m.pending(saved, failed("it took the change, but does not list pluxy among what it serves"))
		}
		m.setShare(shareOf(saved, management.ShareOn, nil))
		return nil
	}
	served := false
	for _, rt := range onPort(routes, chosen) {
		if rt.Funnel {
			if c.change(ctx, offArgs(scheme, chosen)...) != nil {
				return maybeChanged(funnelOn(chosen))
			}
			if !already {
				m.putBack(old, had)
			}
			return refuse(funnelOn(chosen))
		}
		served = served || want.ours(rt)
	}
	if !served {
		return maybeChanged(failed("it took the change, but does not list pluxy among what it serves"))
	}
	if err := m.save(want); err != nil {
		return err
	}
	m.setShare(shareOf(want, management.ShareOn, nil))
	return nil
}

func (m *Method) finishMove(ctx context.Context, c CLI, r *record, routes []management.TailscaleRoute) *Problem {
	next := *r.Next
	keep := *r
	keep.Next = nil
	var problem *Problem
	destination := onPort(routes, next.Port)
	if slices.ContainsFunc(destination, next.ours) {
		drop := next
		if slices.ContainsFunc(destination, func(rt management.TailscaleRoute) bool { return rt.Funnel }) {
			problem = funnelOn(next.Port)
		} else {
			drop, keep = keep, next
		}
		if !drop.Adopted && slices.ContainsFunc(routes, drop.ours) {
			if p := c.change(ctx, offArgs(drop.Scheme, drop.Port)...); p != nil {
				return p
			}
		}
	}
	if err := m.save(keep); err != nil {
		return failed("pluxy could not save its record of the share: " + err.Error())
	}
	*r = keep
	return problem
}

func (m *Method) pending(r record, p *Problem) error {
	m.setShare(shareOf(r, management.ShareTrouble, p))
	m.poke()
	return refuse(p)
}

func (m *Method) putBack(old record, had bool) {
	var err error
	if had {
		err = m.save(old)
	} else {
		err = m.forget()
	}
	if err != nil {
		m.logf("tailscale: putting back %s: %v", m.file.Path(), err)
	}
}

func (m *Method) Shared() (network.Shared, bool) {
	r, ok := m.load()
	if !ok {
		return network.Shared{}, false
	}
	return network.Shared{URL: r.url(), Adopted: r.Adopted, OffCommand: "tailscale " + strings.Join(offArgs(r.Scheme, r.Port), " ")}, true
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
	c, err := Find(m.getenv)
	var missing *notFoundError
	switch {
	case errors.As(err, &missing) && missing.named == "":
		m.logf("tailscale: Tailscale is not installed, so pluxy's share on port %d is gone with it; pluxy forgets it", r.Port)
	case err != nil:
		return notInstalled(err)
	case r.Adopted:
		m.logf("tailscale: pluxy leaves the route on port %d, which was there before pluxy shared core", r.Port)
	default:
		ended := false
		for _, route := range []*record{&r, r.Next} {
			if route == nil || route.Adopted {
				continue
			}
			st := m.readFresh(ctx, c)
			if st.problem != nil && st.problem.Code == management.TailscaleProblemMagicDNSOff {
				st.problem = nil
			}
			routes, p := r.routes(st)
			if p != nil {
				return p
			}
			if !slices.ContainsFunc(routes, route.ours) {
				continue
			}
			if p := c.change(ctx, offArgs(route.Scheme, route.Port)...); p != nil {
				return p
			}
			if !ended {
				m.ended()
				ended = true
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
	st := m.readFresh(ctx, c)
	routes, p := r.routes(st)
	if p != nil {
		trouble(p)
		return
	}
	target, tp := m.target()
	if tp != nil {
		trouble(tp)
		return
	}
	dns := st.detail.Self.DNSName
	if r.Next != nil {
		if p := m.finishMove(ctx, c, &r, routes); p != nil {
			trouble(p)
			return
		}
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
	if other {
		trouble(&Problem{Code: management.TailscaleProblemPortTaken,
			Message: fmt.Sprintf("Tailscale now serves something else on port %d, where pluxy was shared; pluxy leaves it as it is.", r.Port),
			Fix:     "pluxy network unshare tailscale, then pluxy network share tailscale, shares pluxy on a free port"})
		return
	}
	if ours && r.Target == target {
		if dns != "" && dns != r.DNSName {
			m.logf("tailscale: this computer's name on the tailnet is now %s, so pluxy's share is at a new address", dns)
			r.DNSName = dns
			m.saveOrLog(r)
		}
		m.setShare(shareOf(r, management.ShareOn, nil))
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
	switch {
	case ours && r.Adopted:
		m.logf("tailscale: core's address changed, so pluxy forwards the route on port %d, which was there before pluxy shared core, to %s and counts it as its own: unshare removes it", r.Port, target)
	case ours:
		m.logf("tailscale: core's address changed, so pluxy's share on port %d now forwards to it", r.Port)
	case dns != "" && dns != r.DNSName:
		m.logf("tailscale: this computer's name on the tailnet is now %s, so pluxy serves its share under that name", dns)
	default:
		m.logf("tailscale: pluxy's share on port %d was gone; pluxy put it back", r.Port)
	}
	r.Target, r.Adopted = target, false
	if dns != "" {
		r.DNSName = dns
	}
	m.saveOrLog(r)
	m.setShare(shareOf(r, management.ShareOn, nil))
}

func (m *Method) saveOrLog(r record) {
	if err := m.save(r); err != nil {
		m.logf("tailscale: %v", err)
	}
}
