//go:build linux

package e2e

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/management"
)

func beforeCall(t *testing.T, dev linkCore, method, path string, do func()) linkCore {
	t.Helper()
	target, err := url.Parse(dev.base)
	if err != nil {
		t.Fatal(err)
	}
	once := sync.OnceFunc(do)
	proxy := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) { pr.SetURL(target) }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == method && strings.HasPrefix(strings.TrimPrefix(r.URL.Path, "/v0/management"), path) {
			once()
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return linkCore{base: srv.URL, env: []string{"PLUXY_URL=" + srv.URL, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
}

func keepsItsAccount(t *testing.T, dev linkCore, homes ...linkCore) {
	t.Helper()
	time.Sleep(3 * time.Second)
	for _, h := range homes {
		if got := h.sources(t); len(got) != 0 {
			t.Errorf("a home holds %v, want nothing given", got)
		}
	}
	if got := dev.sources(t)["mine"]; got != "login" {
		t.Errorf("the account here is %q, want this computer's own", got)
	}
}

func TestLinkGivesNoAccountOnceItsRequestWasReplaced(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		other bool
		says  string
	}{
		{"by a link to another home", true, "to link to the first one instead, run pluxy unlink, then pluxy link"},
		{"by a later link to that home", false, "a later request linked this pluxy to that home"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home, dev := homeAndDeviceWithAccounts(t, "mine")
			next := home
			if tc.other {
				next = oauthLinkCore(t)
				openForDevices(t, next)
			}
			unanswered := make(chan struct{})
			front := beforeCall(t, dev, http.MethodGet, "/link", func() { <-unanswered })
			r := onTerminal(t, append(os.Environ(), front.env...), "link", home.base, "--move-accounts", "mine")
			r.expect(`match phrase: `)
			if c := dev.cli(t, "unlink"); c.code != 0 {
				t.Fatalf("pluxy unlink: %+v", c)
			}
			linkDeviceAt(t, next, dev, next.base, "--move-accounts", "none")
			close(unanswered)
			r.exitsWith(6)
			if !strings.Contains(r.text(), tc.says) {
				t.Errorf("pluxy link does not say %q:\n%s", tc.says, r.text())
			}
			keepsItsAccount(t, dev, home, next)
		})
	}
}

func TestStoppingALinkLeavesALaterRequestWaiting(t *testing.T) {
	t.Parallel()
	home, dev := homeAndDeviceWithAccounts(t, "mine")
	other := oauthLinkCore(t)
	openForDevices(t, other)
	front := beforeCall(t, dev, http.MethodDelete, "/link", func() {
		if c := dev.cli(t, "unlink"); c.code != 0 {
			t.Errorf("pluxy unlink: %+v", c)
		}
		if c := dev.cli(t, "link", other.base, "--no-wait"); c.code != 7 {
			t.Errorf("pluxy link --no-wait: %+v", c)
		}
	})
	r := onOwnTerminal(t, append(os.Environ(), front.env...), "link", home.base)
	r.expect(`match phrase: `)
	r.stopsOnCtrlC()
	r.expect(`was left waiting`)
	if s := dev.linkStatus(t); s.State != mgmt.LinkWaiting || s.Home.Address != other.base {
		t.Errorf("Ctrl-C left the link %+v, want the later request waiting", s)
	}
	if n := len(other.devices(t).Requests); n != 1 {
		t.Errorf("the other home has %d requests, want the later one", n)
	}
}

func TestTheAccountLinkAsksAboutIsTheOneItGives(t *testing.T) {
	t.Parallel()
	home, dev := homeAndDeviceWithAccounts(t, "mine")
	next := user(t, 2)
	front := beforeCall(t, dev, http.MethodGet, "/accounts", func() {
		if c := dev.cli(t, "account", "remove", "mine"); c.code != 0 {
			t.Errorf("pluxy account remove: %+v", c)
		}
		deviceLoginWith(t, dev.base, next, map[string]any{"id": "mine", "only_here": true})
	})
	r := onTerminal(t, append(os.Environ(), front.env...), "link", home.base)
	approveShown(t, home, r)
	r.expect(`1\. user2@example\.test`)
	r.expect(whichOnes)
	r.send("1\n")
	r.expect(`your home has this account now: user2@example\.test`)
	r.exitsWith(0)
	if strings.Contains(r.text(), "user1@example.test") {
		t.Errorf("pluxy link names an account that is gone:\n%s", r.text())
	}
	lendsBack(t, home, dev, "mine")
}

func TestSetupStopsOnceItsLinkRequestWasReplaced(t *testing.T) {
	t.Parallel()
	homeIP := spareLoopback(t)
	home, other := openHomeAt(t, homeIP), oauthLinkCore(t)
	openForDevices(t, other)
	r, onDevice := setUpAsADeviceOf(t, homeIP)
	r.expect(`match phrase: `)
	if c := onDevice("unlink"); c.code != 0 {
		t.Fatalf("pluxy unlink: %s", c)
	}
	if c := onDevice("link", other.base, "--no-wait"); c.code != 7 {
		t.Fatalf("pluxy link --no-wait: %s", c)
	}
	r.exitsWith(6)
	if said := r.text(); !strings.Contains(said, "was replaced meanwhile") || !strings.Contains(said, "setup stopped") || strings.Contains(said, "1/2 Tools") {
		t.Errorf("setup went on, or does not say its request was replaced:\n%s", said)
	}
	if n := len(other.devices(t).Requests); n != 1 || len(home.devices(t).Devices) != 0 {
		t.Errorf("the other home has %d requests, want the later one left waiting", n)
	}
}
