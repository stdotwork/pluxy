package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

func init() {
	commands = append(commands, networkCommands()...)
	commandExamples["network"] = []example{
		{"pluxy network", "how other computers can reach core: on the local network and through Tailscale, with what to fix for each"},
		{"pluxy network status --json", "the same, as GET /network replies"},
	}
	commandExamples["network share"] = []example{{"pluxy network share tailscale", "serve core on your tailnet, at https://<this computer>.<tailnet>.ts.net when the tailnet has HTTPS certificates"}}
	commandExamples["network unshare"] = []example{{"pluxy network unshare tailscale", "take core off the tailnet, leaving what else Tailscale serves as it is"}}
}

type networkRefusal struct {
	err     error
	problem management.NetworkProblem
}

func (e networkRefusal) Error() string { return e.err.Error() }
func (e networkRefusal) Unwrap() error { return e.err }
func (e networkRefusal) humanText() string {
	if e.problem.Fix == "" {
		return e.problem.Message
	}
	return e.problem.Message + "\nto fix: " + e.problem.Fix
}

func withNetworkFix(err error) error {
	var ae *management.APIError
	if !errors.As(err, &ae) {
		return err
	}
	var body struct {
		Error management.NetworkProblem `json:"error"`
	}
	if json.Unmarshal(ae.Body, &body) != nil || body.Error.Message == "" || body.Error.Fix == "" {
		return err
	}
	return networkRefusal{err: err, problem: body.Error}
}

func runShare(x *invocation) error {
	var m management.NetworkMethod
	return withNetworkFix(x.call(http.MethodPost, "/network/"+url.PathEscape(x.args[0])+"/share", nil, nil, &m, func() { printShare(x, m) }))
}

func runUnshare(x *invocation) error {
	before, known := onlineDevices(x)
	var m management.NetworkMethod
	err := withNetworkFix(x.call(http.MethodDelete, "/network/"+url.PathEscape(x.args[0])+"/share", nil, nil, &m, func() { printShare(x, m) }))
	if err != nil {
		return err
	}
	var after []management.Device
	if len(before) > 0 {
		after, known = onlineDevices(x)
	}
	if !known {
		x.eprintf("warning: could not check device connections. Run pluxy device list to see which devices are online.\n")
		return nil
	}
	var gone []string
	for _, d := range before {
		if !slices.ContainsFunc(after, func(a management.Device) bool { return a.ID == d.ID }) {
			gone = append(gone, x.errCell(d.Name))
		}
	}
	if len(gone) > 0 {
		x.eprintf("warning: %s went offline when core stopped sharing; devices that linked through the share come back once it is shared again (pluxy network share %s)\n", strings.Join(gone, ", "), x.errCell(x.args[0]))
	}
	return nil
}

func onlineDevices(x *invocation) ([]management.Device, bool) {
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil || r.Devices == nil {
		return nil, false
	}
	var on []management.Device
	for _, d := range r.Devices {
		if d.Online {
			on = append(on, d)
		}
	}
	return on, true
}

func printShare(x *invocation, m management.NetworkMethod) {
	sh := m.Share
	switch {
	case sh == nil:
		x.printf("%s does not share core\n", x.cell(m.Label))
	case sh.State == management.ShareOn:
		x.printf("core is shared through %s at %s (it forwards to %s)\n", x.cell(m.Label), x.cell(sh.URL), x.cell(sh.Target))
		x.printf("devices link with: pluxy link %s\n", x.cell(sh.URL))
		printNotes(x, m)
	case sh.State == management.ShareTrouble:
		x.printf("core's share through %s at %s is not working now\n", x.cell(m.Label), x.cell(sh.URL))
		if p := sh.Problem; p != nil {
			x.eprintf("warning: %s\n", x.errCell(p.Message))
			if p.Fix != "" {
				x.eprintf("to fix: %s\n", x.errCell(p.Fix))
			}
		}
	default:
		x.printf("core is not shared through %s\n", x.cell(m.Label))
	}
}

func networkCommands() []command {
	return []command{
		{words: "network", aliases: []string{"network status"}, readOnly: true, routes: []string{"GET /network"},
			summary: "how other computers can reach core, one network method at a time (the local network, Tailscale): its state, core's addresses through it, the other machines it sees, and what to fix",
			run: func(x *invocation) error {
				var s management.NetworkStatus
				return x.call(http.MethodGet, "/network", nil, nil, &s, func() { printNetworkStatus(x, s) })
			}},
		{words: "network share", args: []string{"method"}, routes: []string{"POST /network/{method}/share"},
			summary: "share core through a network method, so other computers on it reach core while core keeps listening only on this computer; tailscale serves it with tailscale serve, never Funnel: over https on port 443 when the tailnet has HTTPS certificates (8443 when something else has 443), else plain http on port 80 (or 8080), and puts the share back when it goes missing, until pluxy network unshare tailscale",
			run:     runShare},
		{words: "network unshare", args: []string{"method"}, routes: []string{"DELETE /network/{method}/share", "GET /devices"},
			summary: "stop sharing core through a network method; tailscale removes only the route pluxy set up, and leaves what else Tailscale serves as it is, and names the linked devices that went offline with the share",
			run:     runUnshare},
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func printNetworkStatus(x *invocation, s management.NetworkStatus) {
	if x.draw(func(width int) []line { return networkLines(s, width) }) {
		return
	}
	for i, m := range s.Methods {
		if i > 0 {
			x.printf("\n")
		}
		printNetworkMethod(x, m)
	}
	for _, m := range s.Methods {
		if m.ID == management.NetworkTailscale {
			var d management.TailscaleDetail
			if json.Unmarshal(m.Detail, &d) == nil && len(d.Serve) > 0 {
				x.printf("\nTailscale serves on this computer:\n")
				rows := [][]string{{"PORT", "SCHEME", "PATH", "TARGET", "FUNNEL", "KEPT"}}
				for _, r := range d.Serve {
					kept := "yes"
					if r.Foreground {
						kept = "while its command runs"
					}
					rows = append(rows, []string{strconv.Itoa(r.Port), r.Scheme, dash(r.Path), dash(r.Target), yesNo(r.Funnel), kept})
				}
				x.table(rows)
			}
		}
		if len(m.Peers) > 0 {
			x.printf("\nother machines %s sees:\n", x.cell(m.Label))
			rows := [][]string{{"NAME", "ONLINE", "OS", "ADDRESSES"}}
			for _, p := range m.Peers {
				rows = append(rows, []string{p.Name, yesNo(p.Online), dash(p.OS), dash(strings.Join(p.Addresses, ", "))})
			}
			x.table(rows)
		}
	}
}

func printNetworkMethod(x *invocation, m management.NetworkMethod) {
	line := x.cell(m.Label) + ": " + strings.ReplaceAll(x.cell(m.State), "_", " ")
	switch m.ID {
	case management.NetworkLocal:
		var d management.LocalDetail
		if json.Unmarshal(m.Detail, &d) == nil && d.Listen != "" {
			line += ", core listens on " + x.cell(d.Listen) + " over " + x.cell(d.Scheme)
		}
		x.printf("%s\n", line)
	case management.NetworkTailscale:
		var d management.TailscaleDetail
		_ = json.Unmarshal(m.Detail, &d)
		if d.Version != "" {
			line += " (version " + x.cell(d.Version) + ")"
		}
		if d.Program != "" {
			line += ", " + x.cell(d.Program)
		}
		x.printf("%s\n", line)
		if m.State == management.TailscaleRunning {
			x.printf("  tailnet: %s, MagicDNS %s, HTTPS certificates %s\n", dash(x.cell(d.Tailnet)), onOff(d.MagicDNS), onOff(d.HTTPS))
			if d.Self != nil {
				x.printf("  this computer: %s (%s) %s\n", x.cell(d.Self.Name), dash(x.cell(d.Self.DNSName)), dash(x.cell(strings.Join(d.Self.IPs, ", "))))
			}
		}
	default:
		x.printf("%s\n", line)
	}
	if len(m.Addresses) == 0 {
		x.printf("  core's addresses through it: none\n")
	}
	for i, a := range m.Addresses {
		lead := "  core's addresses through it: "
		if i > 0 {
			lead = strings.Repeat(" ", len(lead))
		}
		x.printf("%s%s (%s)\n", lead, x.cell(a.URL), addressKindName(a.Kind))
	}
	if sh := m.Share; sh != nil && sh.State != management.ShareOff {
		state := "works"
		if sh.State == management.ShareTrouble {
			state = "not working now"
		}
		x.printf("  core is shared at %s, forwarded to %s: %s\n", x.cell(sh.URL), x.cell(sh.Target), state)
		if p := sh.Problem; p != nil {
			x.eprintf("warning: %s share: %s\n", x.errCell(m.Label), x.errCell(p.Message))
			if p.Fix != "" {
				x.eprintf("to fix: %s\n", x.errCell(p.Fix))
			}
		}
	}
	if p := m.Problem; p != nil {
		x.eprintf("warning: %s: %s\n", x.errCell(m.Label), x.errCell(p.Message))
		if p.Fix != "" {
			x.eprintf("to fix: %s\n", x.errCell(p.Fix))
		}
	}
	printNotes(x, m)
}

func printNotes(x *invocation, m management.NetworkMethod) {
	for _, n := range m.Notes {
		x.eprintf("note: %s: %s\n", x.errCell(m.Label), x.errCell(n.Message))
		if n.Fix != "" {
			x.eprintf("to fix: %s\n", x.errCell(n.Fix))
		}
	}
}
