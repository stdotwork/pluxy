package main

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/management"
)

func init() {
	commands = append(commands, tailscaleCommands()...)
	commandExamples["tailscale status"] = []example{
		{"pluxy tailscale status", "whether Tailscale runs on core's computer, its tailnet, what it serves and the machines on it"},
		{"pluxy tailscale status --json", "the same, as GET /tailscale replies"},
	}
}

func tailscaleCommands() []command {
	return []command{
		{words: "tailscale status", readOnly: true, routes: []string{"GET /tailscale"},
			summary: "Tailscale on the computer core runs on: whether it runs and is signed in, its tailnet, MagicDNS and HTTPS certificates, what it serves, the other machines on the tailnet, and what to fix before core can be shared there",
			run: func(x *invocation) error {
				var s management.TailscaleStatus
				return x.call(http.MethodGet, "/tailscale", nil, nil, &s, func() { printTailscaleStatus(x, s) })
			}},
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func printTailscaleStatus(x *invocation, s management.TailscaleStatus) {
	line := "tailscale: " + strings.ReplaceAll(s.State, "_", " ")
	if s.Version != "" {
		line += " (version " + x.cell(s.Version) + ")"
	}
	if s.Program != "" {
		line += ", " + x.cell(s.Program)
	}
	x.printf("%s\n", line)
	if s.State == management.TailscaleRunning {
		x.printf("tailnet: %s, MagicDNS %s, HTTPS certificates %s\n", dash(x.cell(s.Tailnet)), onOff(s.MagicDNS), onOff(s.HTTPS))
		if s.Self != nil {
			x.printf("this computer: %s (%s) %s\n", x.cell(s.Self.Name), dash(x.cell(s.Self.DNSName)), dash(x.cell(strings.Join(s.Self.IPs, ", "))))
		}
	}
	if p := s.Problem; p != nil {
		x.eprintf("warning: %s\n", x.errCell(p.Message))
		if p.Fix != "" {
			x.eprintf("to fix: %s\n", x.errCell(p.Fix))
		}
	}
	for _, n := range s.Notes {
		x.eprintf("note: %s\n", x.errCell(n.Message))
		if n.Fix != "" {
			x.eprintf("to fix: %s\n", x.errCell(n.Fix))
		}
	}
	if len(s.Serve) > 0 {
		x.printf("\nTailscale serves on this computer:\n")
		rows := [][]string{{"PORT", "SCHEME", "PATH", "TARGET", "FUNNEL", "KEPT"}}
		for _, r := range s.Serve {
			kept := "yes"
			if r.Foreground {
				kept = "while its command runs"
			}
			rows = append(rows, []string{strconv.Itoa(r.Port), r.Scheme, dash(r.Path), dash(r.Target), yesNo(r.Funnel), kept})
		}
		x.table(rows)
	}
	if len(s.Peers) > 0 {
		x.printf("\nother machines on the tailnet:\n")
		rows := [][]string{{"NAME", "ONLINE", "OS", "ADDRESSES", "DNS NAME"}}
		for _, p := range s.Peers {
			rows = append(rows, []string{p.Name, yesNo(p.Online), dash(p.OS), dash(strings.Join(p.IPs, ", ")), dash(p.DNSName)})
		}
		x.table(rows)
	}
}
