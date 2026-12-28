package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/tailscale/tailscaletest"
	mgmt "github.com/stdotwork/pluxy/management"
)

const homePort = 7589

func spareLoopback(t *testing.T, ports ...int) string {
	t.Helper()
	for range 50 {
		ip := fmt.Sprintf("127.%d.%d.%d", 1+rand.IntN(254), rand.IntN(256), 1+rand.IntN(254))
		free := true
		for _, port := range append([]int{homePort}, ports...) {
			ln, err := net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
			if err != nil {
				free = false
				break
			}
			ln.Close()
		}
		if free {
			return ip
		}
	}
	t.Skip("no loopback address other than 127.0.0.1 is free on port 7589 here (macOS gives only 127.0.0.1)")
	return ""
}

func startLinkCoreAt(t *testing.T, listen string) linkCore {
	t.Helper()
	base, path, _ := runCoreArgs(t, map[string]any{"listen": listen, "client_keys": []string{clientKey}, "management_key": managementKeyHash})
	return linkCore{base: base, state: filepath.Join(filepath.Dir(path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
}

func openHomeAt(t *testing.T, ip string) linkCore {
	t.Helper()
	h := startLinkCoreAt(t, net.JoinHostPort(ip, strconv.Itoa(homePort)))
	if r := h.cli(t, "device", "add"); r.code != 0 {
		t.Fatalf("pluxy device add: %+v", r)
	}
	return h
}

func serveAt(t *testing.T, addr string, h http.Handler) {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { srv.Close() })
}

func coreIDOf(t *testing.T, base string) string {
	t.Helper()
	resp, err := http.Get(base + "/.well-known/pluxy")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var d mgmt.Descriptor
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
		t.Fatal(err)
	}
	return d.CoreID
}

func homesOf(t *testing.T, c linkCore) (mgmt.HomesNearby, time.Duration) {
	t.Helper()
	start := time.Now()
	r := c.cli(t, "link", "--json")
	took := time.Since(start)
	var h mgmt.HomesNearby
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &h) != nil {
		t.Fatalf("pluxy link --json: %+v", r)
	}
	return h, took
}

func TestFindHomesOnTheMachinesTailscaleSees(t *testing.T) {
	openIP, closedIP, plainIP, otherIP, redirectIP, slowIP, aliasIP, hiddenIP := spareLoopback(t, 8080), spareLoopback(t), spareLoopback(t), spareLoopback(t), spareLoopback(t), spareLoopback(t), spareLoopback(t), spareLoopback(t)
	open := startLinkCoreAt(t, net.JoinHostPort(openIP, strconv.Itoa(homePort)))
	closed := startLinkCoreAt(t, net.JoinHostPort(closedIP, strconv.Itoa(homePort)))
	startLinkCoreAt(t, net.JoinHostPort(plainIP, strconv.Itoa(homePort)))
	hidden := startLinkCoreAt(t, net.JoinHostPort(hiddenIP, strconv.Itoa(homePort)))
	for _, h := range []linkCore{open, hidden} {
		if r := h.cli(t, "device", "add"); r.code != 0 {
			t.Fatalf("pluxy device add: %+v", r)
		}
	}
	linkDevice(t, closed, startLinkCore(t))
	if r := closed.cli(t, "device", "close"); r.code != 0 {
		t.Fatalf("pluxy device close: %+v", r)
	}

	toOpen, _ := url.Parse(open.base)
	serveAt(t, net.JoinHostPort(openIP, "8080"), httputil.NewSingleHostReverseProxy(toOpen))
	serveAt(t, net.JoinHostPort(aliasIP, strconv.Itoa(homePort)), httputil.NewSingleHostReverseProxy(toOpen))
	serveAt(t, net.JoinHostPort(otherIP, strconv.Itoa(homePort)), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "<html>a printer's page</html>")
	}))
	serveAt(t, net.JoinHostPort(redirectIP, strconv.Itoa(homePort)), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			fmt.Fprintf(w, `{"core_id":"%s","version":"x","name":"moved","link":"open"}`, strings.Repeat("cd", 16))
			return
		}
		http.Redirect(w, r, "/moved", http.StatusFound)
	}))
	serveAt(t, net.JoinHostPort(slowIP, strconv.Itoa(homePort)), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(6 * time.Second):
		case <-r.Context().Done():
			return
		}
		fmt.Fprintf(w, `{"core_id":"%s","version":"x","name":"slow","link":"open"}`, strings.Repeat("ab", 16))
	}))

	st := tailscaletest.Running("device", "tail.example", false).
		WithPeer("server", "linux", true, openIP, "fd7a:115c:a1e0::2").
		WithPeer("server-alias", "linux", true, aliasIP).
		WithPeer("nas", "linux", true, closedIP).
		WithPeer("desktop", "windows", true, plainIP).
		WithPeer("printer", "linux", true, otherIP).
		WithPeer("bouncer", "linux", true, redirectIP).
		WithPeer("sleepy", "linux", true, slowIP).
		WithPeer("public", "linux", true, "203.0.113.9").
		WithPeer("asleep", "linux", false, hiddenIP)
	dev := startNetworkCore(t, tailscaletest.State{Status: st}, "")

	before := statusReads(dev.fake)
	h, took := homesOf(t, dev.linkCore)
	t.Logf("GET /link/homes took %s: %+v", took, h)
	if reads := statusReads(dev.fake) - before; reads != 1 {
		t.Errorf("finding homes ran tailscale status %d times; want once, for the machines, under its time limit", reads)
	}
	if h.Online != 8 || h.Checked != 8 || h.Unanswered > 1 || h.Complete != (h.Unanswered == 0) || h.Note != nil {
		t.Fatalf("online %d, checked %d, unanswered %d, complete %v, note %+v; want the 8 machines online all looked at, and only public, whose https requests go to 203.0.113.9 where a network may drop them, allowed not to answer", h.Online, h.Checked, h.Unanswered, h.Complete, h.Note)
	}
	if took > 5*time.Second {
		t.Errorf("finding homes took %s although the slow machine gets 2 seconds", took)
	}
	want := []mgmt.HomeNearby{
		{CoreID: coreIDOf(t, open.base), Machine: "server", OS: "linux", Address: "http://" + net.JoinHostPort(openIP, strconv.Itoa(homePort)), Link: mgmt.LinkOpen, Method: mgmt.NetworkTailscale, MethodLabel: "Tailscale", DuplicateID: true},
		{CoreID: coreIDOf(t, open.base), Machine: "server-alias", OS: "linux", Address: "http://" + net.JoinHostPort(aliasIP, strconv.Itoa(homePort)), Link: mgmt.LinkOpen, Method: mgmt.NetworkTailscale, MethodLabel: "Tailscale", DuplicateID: true},
		{CoreID: coreIDOf(t, closed.base), Machine: "nas", OS: "linux", Address: "http://" + net.JoinHostPort(closedIP, strconv.Itoa(homePort)), Link: mgmt.LinkClosed, Method: mgmt.NetworkTailscale, MethodLabel: "Tailscale"},
	}
	if len(h.Homes) != len(want) {
		t.Fatalf("homes %+v; want the open home on each machine that answers as it, both marked, then the closed one", h.Homes)
	}
	for i, got := range h.Homes {
		w := want[i]
		w.Name = got.Name
		if got != w || got.Name == "" {
			t.Errorf("home %d: %+v\nwant %+v", i, got, w)
		}
	}

	r := dev.cli(t, "link")
	if r.code != 0 || !strings.Contains(r.stderr, "server and server-alias claim to be the same home: only one can be, so check which is yours before you link") {
		t.Errorf("pluxy link without a terminal: %+v; want it to say two machines claim to be the same home", r)
	}

	if r := open.cli(t, "link", "--json"); r.code != 6 || !strings.Contains(r.stderr, "this pluxy is a home") {
		t.Errorf("pluxy link on a home: %+v; want exit 6, as it cannot link to another home", r)
	}
}

func statusReads(f *tailscaletest.Fake) int {
	n := 0
	for _, c := range f.Calls() {
		if strings.Join(c, " ") == "status --json" {
			n++
		}
	}
	return n
}

func TestFindHomesKeepsTheIPAddressWhileMagicDNSIsOff(t *testing.T) {
	t.Parallel()
	directIP, frontIP := spareLoopback(t), spareLoopback(t, 8080)
	openHomeAt(t, directIP)
	behind := openHomeAt(t, spareLoopback(t))
	toBehind, _ := url.Parse(behind.base)
	serveAt(t, net.JoinHostPort(frontIP, "8080"), httputil.NewSingleHostReverseProxy(toBehind))
	st := tailscaletest.Running("device", "tail.example", false).
		WithPeer("server", "linux", true, directIP).
		WithPeer("front", "linux", true, frontIP)
	for _, magicDNS := range []bool{true, false} {
		t.Run(fmt.Sprintf("MagicDNS %v", magicDNS), func(t *testing.T) {
			st.CurrentTailnet.MagicDNSEnabled = magicDNS
			dev := startNetworkCore(t, tailscaletest.State{Status: st}, "")
			h, _ := homesOf(t, dev.linkCore)
			want := map[string]string{"server": "http://" + net.JoinHostPort(directIP, strconv.Itoa(homePort))}
			if magicDNS {
				want["front"] = "http://front.tail.example:8080"
			}
			got := map[string]string{}
			for _, home := range h.Homes {
				got[home.Machine] = home.Address
			}
			if !maps.Equal(got, want) {
				t.Errorf("homes at %v; want %v: a machine's name only while MagicDNS makes it resolve", got, want)
			}
		})
	}
}

func TestFindHomesSaysWhichMachinesDidNotAnswerInsteadOfFindingNoHome(t *testing.T) {
	t.Parallel()
	silentIP := spareLoopback(t)
	silent, err := net.Listen("tcp", net.JoinHostPort(silentIP, strconv.Itoa(homePort)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { silent.Close() })
	homeIP := spareLoopback(t)
	home := openHomeAt(t, homeIP)
	st := tailscaletest.Running("device", "tail.example", false).
		WithPeer("server", "linux", true, homeIP).
		WithPeer("laptop", "macOS", true, silentIP)
	st.CurrentTailnet.MagicDNSEnabled = false
	dev := startNetworkCore(t, tailscaletest.State{Status: st}, "")

	h, _ := homesOf(t, dev.linkCore)
	if len(h.Homes) != 1 || h.Homes[0].CoreID != coreIDOf(t, home.base) || h.Online != 2 || h.Checked != 2 || h.Unanswered != 1 || h.Complete {
		t.Fatalf("%+v; want the home on server, and laptop, which accepts the connection and never answers, counted as not answering", h)
	}
	r := dev.cli(t, "link")
	if r.code != 0 || !strings.Contains(r.stderr, "1 machine of the 2 online did not answer in time, so pluxy cannot tell whether a home runs there: try again in a moment") || strings.Contains(r.stderr, "found no pluxy home") {
		t.Errorf("pluxy link without a terminal: %+v; want it to say one machine did not answer", r)
	}
}

func TestFindHomesSaysWhyNothingWasLookedAt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		st      tailscaletest.State
		program string
		code    string
		says    []string
	}{
		{"Tailscale not installed", tailscaletest.State{}, "/nonexistent/tailscale", mgmt.HomesNoNetwork, []string{"Tailscale does not work here", "to fix: set PLUXY_TAILSCALE"}},
		{"no other machine online", tailscaletest.State{Status: tailscaletest.Running("device", "tail.example", false).WithPeer("server", "linux", false, "100.64.0.9")}, "", mgmt.HomesNoMachines, []string{"no other machine is online on Tailscale", "give your home's address"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dev := startNetworkCore(t, tc.st, tc.program)
			h, _ := homesOf(t, dev.linkCore)
			if len(h.Homes) != 0 || h.Note == nil || h.Note.Code != tc.code {
				t.Fatalf("%+v; want no homes and a %s note", h, tc.code)
			}
			r := dev.cli(t, "link")
			for _, s := range tc.says {
				if !strings.Contains(r.stderr, s) {
					t.Errorf("pluxy link without a terminal: %+v; want stderr to say %q", r, s)
				}
			}
			if r.code != 0 || dev.linkStatus(t).State != mgmt.LinkNone {
				t.Errorf("pluxy link without a terminal: %+v; want exit 0 and nothing linked", r)
			}
		})
	}
}

func TestFindHomesSkipsMachinesWithoutMagicDNSInUserspaceNetworking(t *testing.T) {
	t.Parallel()
	st := tailscaletest.Running("device", "tail.example", false).WithPeer("server", "linux", true, "100.64.0.9")
	st.CurrentTailnet.MagicDNSEnabled = false
	st.TUN = false
	dev := startNetworkCore(t, tailscaletest.State{Status: st}, "")

	h, _ := homesOf(t, dev.linkCore)
	if len(h.Homes) != 0 || h.Online != 1 || h.Checked != 0 || h.Unanswered != 0 || h.Complete || h.Note == nil || h.Note.Code != mgmt.HomesHTTPSOnly {
		t.Fatalf("%+v; want one machine online, none checked and an %s note", h, mgmt.HomesHTTPSOnly)
	}
	r := dev.cli(t, "link")
	for _, s := range []string{"pluxy had no https address to try for 1 machine", "skipped plain http because Tailscale here runs in userspace networking", "never reach the tailnet from here and a home on it is not found", "to fix: run Tailscale with its own network interface, or give an address of your home this computer reaches without Tailscale, such as an https:// one"} {
		if !strings.Contains(r.stderr, s) {
			t.Errorf("pluxy link without a terminal: %+v; want stderr to say %q", r, s)
		}
	}
	if r.code != 0 || dev.linkStatus(t).State != mgmt.LinkNone {
		t.Errorf("pluxy link without a terminal: %+v; want exit 0 and nothing linked", r)
	}
}
