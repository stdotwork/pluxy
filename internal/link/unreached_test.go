package link

import (
	"context"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestAFailedLinkSaysWhatMostLikelyKeepsTheComputersApart(t *testing.T) {
	lan := []string{"127.0.0.1/8", "192.168.1.30/24"}
	timeout := error(context.DeadlineExceeded)
	for name, c := range map[string]struct {
		ifaces []string
		errs   map[string]error
		code   string
		says   string
	}{
		"another network": {lan, map[string]error{"http://10.0.0.5:7589": timeout}, management.HomeElsewhere, "same one"},
		"no Tailscale here": {lan, map[string]error{"https://home.tail1.ts.net": &net.DNSError{IsNotFound: true}, "http://100.90.1.2:7589": timeout},
			management.HomeElsewhere, "Tailscale on both"},
		"a firewall there":              {lan, map[string]error{"http://192.168.1.20:7589": timeout}, management.HomeBlocked, "firewall"},
		"one shared network of two":     {lan, map[string]error{"http://172.17.0.1:7589": timeout, "http://192.168.1.20:7589": timeout}, management.HomeBlocked, "firewall"},
		"a silent machine on a tailnet": {append(lan, "100.90.1.9/32"), map[string]error{"http://100.90.1.2:7589": timeout}, management.HomeBlocked, "asleep"},
		"a machine that is off":         {lan, map[string]error{"http://192.168.1.20:7589": syscall.EHOSTUNREACH}, management.HomeOff, "Check that it is on"},
		"no pluxy there":                {lan, map[string]error{"http://10.0.0.5:7589": timeout, "http://192.168.1.20:7589": syscall.ECONNREFUSED}, management.HomeNotRunning, "pluxy on it does not"},
		"a name nobody knows":           {lan, map[string]error{"https://pluxy.example.com": &net.DNSError{IsNotFound: true}}, "", ""},
		"a public address":              {lan, map[string]error{"https://203.0.113.4": timeout}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var ifaces []net.Addr
			for _, s := range c.ifaces {
				ip, n, err := net.ParseCIDR(s)
				if err != nil {
					t.Fatal(err)
				}
				ifaces = append(ifaces, &net.IPNet{IP: ip, Mask: n.Mask})
			}
			var addresses []string
			for a := range c.errs {
				addresses = append(addresses, a)
			}
			code, why := unreached(addresses, c.errs, ifaces)
			if code != c.code || !strings.Contains(why, c.says) {
				t.Errorf("got %q %q, want %q saying %q", code, why, c.code, c.says)
			}
		})
	}
}
