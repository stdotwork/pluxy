package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/management"
)

func init() {
	commands = append(commands, networkCommands()...)
	commandExamples["network"] = []example{
		{"pluxy network", "how other computers can reach core: on the local network and through Tailscale, with what to fix for each"},
		{"pluxy network status --json", "the same, as GET /network replies"},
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
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func printNetworkStatus(x *invocation, s management.NetworkStatus) {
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
	if p := m.Problem; p != nil {
		x.eprintf("warning: %s: %s\n", x.errCell(m.Label), x.errCell(p.Message))
		if p.Fix != "" {
			x.eprintf("to fix: %s\n", x.errCell(p.Fix))
		}
	}
	for _, n := range m.Notes {
		x.eprintf("note: %s: %s\n", x.errCell(m.Label), x.errCell(n.Message))
		if n.Fix != "" {
			x.eprintf("to fix: %s\n", x.errCell(n.Fix))
		}
	}
}
