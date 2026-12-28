package tailscale

import (
	"cmp"
	"context"
	"encoding/json"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

type rawServe struct {
	TCP         map[string]rawTCP   `json:"TCP"`
	Web         map[string]rawWeb   `json:"Web"`
	AllowFunnel map[string]bool     `json:"AllowFunnel"`
	Foreground  map[string]rawServe `json:"Foreground"`
}

type rawTCP struct {
	HTTP         bool   `json:"HTTP"`
	HTTPS        bool   `json:"HTTPS"`
	TCPForward   string `json:"TCPForward"`
	TerminateTLS string `json:"TerminateTLS"`
}

type rawWeb struct {
	Handlers map[string]rawHandler `json:"Handlers"`
}

type rawHandler struct {
	Proxy string `json:"Proxy"`
	Path  string `json:"Path"`
	Text  string `json:"Text"`
}

func (h rawHandler) target() string {
	switch {
	case h.Proxy != "":
		return h.Proxy
	case h.Path != "":
		return h.Path
	case h.Text != "":
		return "text"
	}
	return ""
}

func hostPort(hp string) (int, bool) {
	_, p, err := net.SplitHostPort(hp)
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(p)
	return n, err == nil && n > 0 && n < 1<<16
}

func (s rawServe) funnels(port int) bool {
	for hp, on := range s.AllowFunnel {
		if p, ok := hostPort(hp); on && ok && p == port {
			return true
		}
	}
	return false
}

func (s rawServe) routes(foreground bool, into []management.TailscaleRoute) []management.TailscaleRoute {
	for key, tcp := range s.TCP {
		port, err := strconv.Atoi(key)
		if err != nil || port <= 0 || port >= 1<<16 {
			continue
		}
		base := management.TailscaleRoute{Port: port, Funnel: s.funnels(port), Foreground: foreground}
		switch {
		case tcp.TCPForward != "" && tcp.TerminateTLS != "":
			base.Scheme, base.Target = "tls-terminated-tcp", tcp.TCPForward
			into = append(into, base)
			continue
		case tcp.TCPForward != "":
			base.Scheme, base.Target = "tcp", tcp.TCPForward
			into = append(into, base)
			continue
		case tcp.HTTPS:
			base.Scheme = "https"
		default:
			base.Scheme = "http"
		}
		found := false
		for hp, web := range s.Web {
			if p, ok := hostPort(hp); !ok || p != port {
				continue
			}
			host, _, _ := net.SplitHostPort(hp)
			for path, h := range web.Handlers {
				r := base
				r.Host, r.Path, r.Target = sameName(host), path, h.target()
				into = append(into, r)
				found = true
			}
		}
		if !found {
			into = append(into, base)
		}
	}
	for hp, on := range s.AllowFunnel {
		port, ok := hostPort(hp)
		if _, routed := s.TCP[strconv.Itoa(port)]; on && ok && !routed {
			into = append(into, management.TailscaleRoute{Port: port, Scheme: "https", Funnel: true, Foreground: foreground})
		}
	}
	for _, fg := range s.Foreground {
		into = fg.routes(true, into)
	}
	return into
}

func compareBool(a, b bool) int {
	if a == b {
		return 0
	}
	if a {
		return 1
	}
	return -1
}

func parseServe(b []byte) ([]management.TailscaleRoute, bool) {
	var raw *rawServe
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, false
	}
	out := []management.TailscaleRoute{}
	if raw != nil {
		out = raw.routes(false, out)
	}
	slices.SortFunc(out, func(a, b management.TailscaleRoute) int {
		return cmp.Or(
			compareBool(a.Foreground, b.Foreground),
			cmp.Compare(a.Port, b.Port),
			strings.Compare(a.Host, b.Host),
			strings.Compare(a.Path, b.Path),
			strings.Compare(a.Target, b.Target),
			strings.Compare(a.Scheme, b.Scheme),
			compareBool(a.Funnel, b.Funnel))
	})
	return slices.Compact(out), true
}

func (c CLI) serveRoutes(ctx context.Context, limitSeconds int) ([]management.TailscaleRoute, *Problem) {
	const what = "tailscale serve status"
	r := c.run(ctx, "serve", "status", "--json")
	if !r.ok() {
		return nil, classify(r, what, limitSeconds, c.Program)
	}
	routes, ok := parseServe(r.stdout)
	if !ok {
		return nil, unreadable(what)
	}
	return routes, nil
}

func sameName(name string) string { return strings.ToLower(strings.TrimSuffix(name, ".")) }

func forHost(routes []management.TailscaleRoute, host string) []management.TailscaleRoute {
	var out []management.TailscaleRoute
	for _, r := range routes {
		if r.Host == "" || r.Host == sameName(host) {
			out = append(out, r)
		}
	}
	return out
}
