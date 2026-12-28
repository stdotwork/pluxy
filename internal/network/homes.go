package network

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/bounded"
)

type Probing struct {
	HTTPSPorts  []int
	HTTPPorts   []int
	DirectPort  int
	Limit       time.Duration
	AtOnce      int
	PeersAtMost int
	Overall     time.Duration
}

func StandardProbing() Probing {
	return Probing{
		HTTPSPorts:  []int{443, 8443},
		HTTPPorts:   []int{80, 8080},
		DirectPort:  link.DefaultPort,
		Limit:       2 * time.Second,
		AtOnce:      16,
		PeersAtMost: 100,
		Overall:     15 * time.Second,
	}
}

const descriptorAtMost = 4 << 10

type reach int

const (
	reachHTTPSName reach = iota
	reachDirect
	reachHTTPName
)

type peerAt struct {
	method management.NetworkMethod
	peer   management.NetworkPeer
}

type candidate struct {
	peer  int
	url   string
	pin   netip.AddrPort
	reach reach
}

type answer struct {
	candidate
	d management.Descriptor
}

func FindHomes(ctx context.Context, st management.NetworkStatus, encrypts func(context.Context, netip.Addr) bool, self string, p Probing) management.HomesNearby {
	out := management.HomesNearby{Homes: []management.HomeNearby{}, Complete: true}
	peers := onlinePeers(st, p.PeersAtMost)
	out.Online = countOnline(st)
	if len(peers) == 0 {
		out.Note = nothingToLookAt(st)
		return out
	}
	var list []candidate
	var httpsOnly []peerAt
	withoutAddress := 0
	for i, pa := range peers {
		got, plain := candidates(ctx, i, pa, encrypts, p)
		if len(got) == 0 {
			withoutAddress++
		}
		list = append(list, got...)
		if !plain {
			httpsOnly = append(httpsOnly, pa)
		}
	}
	answers, cut, silent := probeAll(ctx, list, p)
	type found struct {
		coreID string
		peer   int
	}
	best := map[found]answer{}
	var order []found
	machines := map[string]int{}
	for _, a := range answers {
		if a.d.CoreID == self {
			continue
		}
		key := found{a.d.CoreID, a.peer}
		kept, ok := best[key]
		if !ok {
			order = append(order, key)
			machines[a.d.CoreID]++
		}
		if !ok || a.reach < kept.reach {
			best[key] = a
		}
	}
	for _, key := range order {
		a := best[key]
		pa := peers[a.peer]
		out.Homes = append(out.Homes, management.HomeNearby{
			CoreID:      a.d.CoreID,
			Name:        cmp.Or(link.CleanName(a.d.Name), link.CleanName(pa.peer.Name)),
			Machine:     link.CleanName(pa.peer.Name),
			OS:          link.CleanName(pa.peer.OS),
			Address:     a.url,
			Link:        a.d.Link,
			Method:      pa.method.ID,
			MethodLabel: pa.method.Label,
			DuplicateID: machines[a.d.CoreID] > 1,
		})
	}
	slices.SortStableFunc(out.Homes, func(a, b management.HomeNearby) int {
		return cmp.Or(
			boolRank(a.Link != management.LinkOpen)-boolRank(b.Link != management.LinkOpen),
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.Machine, b.Machine),
			strings.Compare(a.CoreID, b.CoreID))
	})
	out.Checked = len(peers) - withoutAddress - len(cut)
	for _, unanswered := range silent {
		if unanswered {
			out.Unanswered++
		}
	}
	out.Complete = out.Checked == out.Online && out.Unanswered == 0
	if len(out.Homes) == 0 && len(httpsOnly) > 0 {
		out.Note = httpsOnlyNote(httpsOnly, withoutAddress)
	}
	return out
}

func httpsOnlyNote(skipped []peerAt, withoutAddress int) *management.NetworkProblem {
	m := skipped[0].method
	lead := "pluxy "
	if withoutAddress > 0 {
		lead += "had no https address to try for " + countMachines(withoutAddress) + " and "
	}
	if tried := len(skipped) - withoutAddress; tried > 0 {
		lead += "tried only https at " + countMachines(tried) + ", not plain http, "
	} else {
		lead += "skipped plain http "
	}
	end := ", so a home that serves plain http is not found"
	if m.State != management.TailscaleRunning && m.Problem != nil {
		return &management.NetworkProblem{Code: management.HomesHTTPSOnly,
			Message: lead + "because " + m.Label + " does not encrypt yet (" + strings.TrimSuffix(m.Problem.Message, ".") + ")" + end,
			Fix:     "look again once " + m.Label + " runs, or give your home's https:// address"}
	}
	for _, n := range m.Notes {
		if n.Code == management.TailscaleProblemUserspace {
			return &management.NetworkProblem{Code: management.HomesHTTPSOnly,
				Message: lead + "because " + m.Label + " here runs in userspace networking: this computer's own connections to tailnet addresses do not go through it, so they never reach the tailnet from here and a home on it is not found",
				Fix:     "run " + m.Label + " with its own network interface, or give an address of your home this computer reaches without " + m.Label + ", such as an https:// one"}
		}
	}
	return &management.NetworkProblem{Code: management.HomesHTTPSOnly,
		Message: lead + "because " + m.Label + " did not say it encrypts plain http to them" + end,
		Fix:     "look again in a moment, or give your home's https:// address"}
}

func countMachines(n int) string {
	if n == 1 {
		return "1 machine"
	}
	return strconv.Itoa(n) + " machines"
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func reportsPeers(m management.NetworkMethod) bool { return m.ID != management.NetworkLocal }

func onlinePeers(st management.NetworkStatus, most int) []peerAt {
	var out []peerAt
	for _, m := range st.Methods {
		if !reportsPeers(m) {
			continue
		}
		for _, p := range m.Peers {
			if p.Online && len(peerIPs(p)) > 0 && len(out) < most {
				out = append(out, peerAt{method: m, peer: p})
			}
		}
	}
	return out
}

func countOnline(st management.NetworkStatus) int {
	n := 0
	for _, m := range st.Methods {
		if !reportsPeers(m) {
			continue
		}
		for _, p := range m.Peers {
			if p.Online && len(peerIPs(p)) > 0 {
				n++
			}
		}
	}
	return n
}

func nothingToLookAt(st management.NetworkStatus) *management.NetworkProblem {
	var running []string
	for _, m := range st.Methods {
		if !reportsPeers(m) {
			continue
		}
		if m.Problem == nil {
			running = append(running, m.Label)
		}
	}
	if len(running) > 0 {
		return &management.NetworkProblem{Code: management.HomesNoMachines,
			Message: "no other machine is online on " + strings.Join(running, " or ") + ", so pluxy found no home.",
			Fix:     "turn on the computer your home runs on, or give your home's address"}
	}
	for _, m := range st.Methods {
		if reportsPeers(m) && m.Problem != nil {
			fix := m.Problem.Fix
			if fix == "" {
				fix = "give your home's address"
			}
			return &management.NetworkProblem{Code: management.HomesNoNetwork,
				Message: "pluxy finds homes on the other machines " + m.Label + " sees, and " + m.Label + " does not work here: " + m.Problem.Message,
				Fix:     fix}
		}
	}
	return &management.NetworkProblem{Code: management.HomesNoNetwork,
		Message: "pluxy finds homes through a network method that sees other machines, such as Tailscale, and none runs here.",
		Fix:     "give your home's address"}
}

func peerIPs(p management.NetworkPeer) []netip.Addr {
	var v4, v6 []netip.Addr
	for _, s := range p.Addresses {
		a, err := netip.ParseAddr(s)
		switch {
		case err != nil:
		case a.Unmap().Is4():
			v4 = append(v4, a.Unmap())
		default:
			v6 = append(v6, a)
		}
	}
	return append(v4, v6...)
}

func peerName(p management.NetworkPeer) string {
	for _, s := range p.Addresses {
		if _, err := netip.ParseAddr(s); err != nil && validHostName(s) {
			return strings.TrimSuffix(s, ".")
		}
	}
	return ""
}

func validHostName(s string) bool {
	s = strings.TrimSuffix(s, ".")
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

func hostURL(scheme, host string, port int) string {
	if scheme == "https" && port == 443 {
		return scheme + "://" + host
	}
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func candidates(ctx context.Context, i int, pa peerAt, encrypts func(context.Context, netip.Addr) bool, p Probing) ([]candidate, bool) {
	ip := peerIPs(pa.peer)[0]
	plain := link.PlainAllowed(ctx, ip, encrypts)
	var out []candidate
	if name := peerName(pa.peer); name != "" {
		for _, port := range p.HTTPSPorts {
			out = append(out, candidate{peer: i, url: hostURL("https", name, port), pin: netip.AddrPortFrom(ip, uint16(port)), reach: reachHTTPSName})
		}
		if plain {
			for _, port := range p.HTTPPorts {
				out = append(out, candidate{peer: i, url: hostURL("http", name, port), pin: netip.AddrPortFrom(ip, uint16(port)), reach: reachHTTPName})
			}
		}
	}
	if plain {
		ap := netip.AddrPortFrom(ip, uint16(p.DirectPort))
		out = append(out, candidate{peer: i, url: "http://" + ap.String(), pin: ap, reach: reachDirect})
	}
	return out, plain
}

func probeAll(ctx context.Context, list []candidate, p Probing) (answers []answer, cut, silent map[int]bool) {
	ctx, cancel := context.WithTimeout(ctx, p.Overall)
	defer cancel()
	results := make([]*management.Descriptor, len(list))
	finished := make([]bool, len(list))
	replied := make([]bool, len(list))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(max(p.AtOnce, 1), len(list)) {
		wg.Go(func() {
			for {
				i := int(next.Add(1) - 1)
				if i >= len(list) || ctx.Err() != nil {
					return
				}
				results[i], replied[i] = probe(ctx, list[i], p.Limit)
				finished[i] = results[i] != nil || ctx.Err() == nil
			}
		})
	}
	wg.Wait()
	cut, silent = map[int]bool{}, map[int]bool{}
	heard := map[int]bool{}
	for i, c := range list {
		switch {
		case !finished[i]:
			cut[c.peer] = true
		case replied[i]:
			heard[c.peer] = true
			if results[i] != nil {
				answers = append(answers, answer{candidate: c, d: *results[i]})
			}
		}
	}
	for _, c := range list {
		silent[c.peer] = !cut[c.peer] && !heard[c.peer]
	}
	return answers, cut, silent
}

func probe(ctx context.Context, c candidate, limit time.Duration) (d *management.Descriptor, replied bool) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	d, err := fetchDescriptor(ctx, c)
	return d, err == nil || ctx.Err() == nil
}

func fetchDescriptor(ctx context.Context, c candidate) (*management.Descriptor, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+link.WellKnown, nil)
	if err != nil {
		return nil, err
	}
	resp, err := pinnedClient(c.pin).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil
	}
	b, err := bounded.ReadAll(resp.Body, descriptorAtMost)
	if err != nil {
		return nil, err
	}
	var d management.Descriptor
	if json.Unmarshal(b, &d) != nil || !link.ValidCoreID(d.CoreID) || (d.Link != management.LinkOpen && d.Link != management.LinkClosed) {
		return nil, nil
	}
	return &d, nil
}

func pinnedClient(pin netip.AddrPort) *http.Client {
	d := &net.Dialer{}
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return d.DialContext(ctx, network, pin.String())
	}
	return &http.Client{
		Transport: &http.Transport{Proxy: nil, DialContext: dial, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true, MaxResponseHeaderBytes: descriptorAtMost},
		CheckRedirect: func(*http.Request, []*http.Request) error { return fmt.Errorf("a home's descriptor never redirects") },
	}
}
