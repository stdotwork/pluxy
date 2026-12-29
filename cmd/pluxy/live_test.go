package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestLiveViewOffersToStartAStoppedPluxy(t *testing.T) {
	down := &management.UnreachableError{URL: "http://127.0.0.1:1"}
	view := func(x *invocation) *live {
		x.client = &management.Client{URL: "http://127.0.0.1:1"}
		return &live{x: x, seen: &overview{at: time.Now()}, lost: down, lostAt: time.Now()}
	}
	here := view(&invocation{})
	if got := plainLines(here.body(screen{width: 60, height: 30})); !strings.Contains(got, "pluxy does not answer") || !strings.Contains(got, "→ pluxy start") {
		t.Errorf("a stopped pluxy shows\n%s", got)
	}
	if p := here.fixNow(); p == nil || p.command() != "pluxy start" {
		t.Errorf("f fixes %v, want pluxy start", p)
	}
	if p := view(&invocation{urlGiven: true}).fixNow(); p != nil {
		t.Errorf("a pluxy named by its address is started here: %v", p)
	}
	here.lost = nil
	if p := here.fixNow(); p == nil || p.command() != "pluxy setup" {
		t.Errorf("an empty pluxy that answers offers %v, want pluxy setup", p)
	}
	if got := (target{configFrom: fromFlag, config: "/tmp/a b.json"}).startCommand(); got != "pluxy start --config "+quoteArg("/tmp/a b.json") {
		t.Errorf("another config starts with %q", got)
	}
}

func TestLiveDevicesFromHome(t *testing.T) {
	now := time.Now()
	last := now.Add(-15 * time.Minute)
	o := &overview{at: now, devices: []management.Device{
		{Name: "Laptop", Online: true, Address: "private-address", Match: "private-phrase", Requests: &management.DeviceRequests{LastHour: 7, Today: 32}},
		{Name: "Studio", LastSeen: &last},
	}}
	o.keep([]management.Account{person("a", "Work", "codex")})
	v := &live{x: &invocation{client: &management.Client{URL: "http://127.0.0.1:7589"}}, seen: o}
	s := screen{width: 60, height: 18}
	v.press("j")
	top := v.body(s)
	if got := plainLines([]line{top[0].cut(s.width), top[1].cut(s.width)}); !strings.Contains(got, "d Devices") || !strings.Contains(got, "1 of 2 online") {
		t.Errorf("device shortcut and online count missing at 60 columns:\n%s", got)
	}
	v.press("d")
	got := plainLines(v.body(s))
	for _, want := range []string{"Laptop", "Studio", "offline", "15m", "Last report", "1h", "Today", "7", "32", "pluxy device show"} {
		if !strings.Contains(got, want) {
			t.Fatalf("device view lacks %q:\n%s", want, got)
		}
	}
	wide := plainLines(v.body(screen{width: 80, height: 18}))
	if !strings.Contains(wide, "Last hour") || !strings.Contains(wide, "Requests today") {
		t.Errorf("device view lacks request counts at 80 columns:\n%s", wide)
	}
	if strings.Contains(got, "private-") {
		t.Errorf("device view leaked private fields:\n%s", got)
	}
	if v.press("\x1b") || !strings.Contains(plainLines(v.body(s)), "› Work") {
		t.Error("Esc did not return to the selected account")
	}
}

func TestLiveDevicesFromLinkedComputer(t *testing.T) {
	h := &management.LinkStatus{State: management.LinkLinked, Name: "Laptop", Home: &management.LinkHome{Name: "Studio", Address: "private-address"}, Connection: management.ConnectionOffline}
	o := &overview{at: time.Now(), link: h}
	o.keep([]management.Account{person("a", "Borrowed", "codex", func(a *management.Account) { a.Source = "home" }), person("b", "Local", "codex")})
	v := &live{x: &invocation{client: &management.Client{}}, seen: o}
	s := screen{width: 60, height: 18}
	v.press("d")
	got := plainLines(v.body(s))
	if !strings.Contains(got, "Laptop") || !strings.Contains(got, "Studio") || !strings.Contains(got, "offline") || !strings.Contains(got, "Borrowed") || strings.Contains(got, "Local") || strings.Contains(got, "private-address") || !strings.Contains(got, "pluxy link status") {
		t.Fatalf("linked computer does not show its home and borrowed accounts:\n%s", got)
	}
	h.Connection = management.ConnectionOnline
	if got := plainLines(v.body(s)); !strings.Contains(got, "online") || strings.Contains(got, "offline") {
		t.Fatalf("stale after reconnect:\n%s", got)
	}
}

func TestLiveDeviceRefreshReadsOnlyCoreState(t *testing.T) {
	srv, calls := fakeConfigCore(t, map[string]string{
		"GET /status":   `{}`,
		"GET /accounts": `{"accounts":[{"id":"a","name":"Work","extension":"pluxy/codex","kind":"oauth"}]}`,
		"GET /devices":  `{"devices":[{"id":"d","name":"Laptop","online":true}]}`,
	})
	x := &invocation{ctx: t.Context(), client: &management.Client{URL: srv.URL, HTTP: srv.Client()}}
	o := &overview{at: time.Now(), devices: []management.Device{{ID: "d", Name: "Laptop"}}}
	o.keep([]management.Account{person("a", "Work", "codex")})
	v := &live{x: x, seen: o, wake: make(chan struct{}, 1)}
	v.press("j")
	v.press("d")
	v.press("r")
	select {
	case <-v.wake:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not update the screen")
	}
	if got := plainLines(v.body(screen{width: 60, height: 18})); !strings.Contains(got, "1 of 1 online") {
		t.Fatalf("refresh did not pick up the new connection:\n%s", got)
	}
	for _, c := range calls() {
		if c.method != "GET" || strings.HasSuffix(c.path, "/quota") {
			t.Errorf("device refresh called %s %s", c.method, c.path)
		}
	}
}

func TestLiveDevicesScrollAndResize(t *testing.T) {
	o := &overview{devices: []management.Device{{Name: "One"}, {Name: "Two"}, {Name: "Three"}, {Name: "Four"}}}
	v := &live{seen: o, x: &invocation{client: &management.Client{}}}
	v.press("d")
	s := screen{width: 40, height: 8}
	if got := plainLines(v.body(s)); !strings.Contains(got, "One") || strings.Contains(got, "Four") || !strings.Contains(plainLines(v.foot(s, time.Now())), "scroll") {
		t.Fatalf("short screen did not offer scrolling:\n%s", got)
	}
	v.press("\x1b[B")
	if got := plainLines(v.body(s)); strings.Contains(got, "One") || !strings.Contains(got, "Four") || !strings.Contains(got, "Connection") {
		t.Fatalf("scroll lost the heading or the last device:\n%s", got)
	}
	s.height = 24
	if got := plainLines(v.body(s)); !strings.Contains(got, "One") || !strings.Contains(got, "Four") {
		t.Fatalf("resize left devices out of sight:\n%s", got)
	}
}

func TestLiveSpaceUsesSelectionBeforeMoving(t *testing.T) {
	for _, tc := range []struct {
		name        string
		selectFirst bool
		wantPath    string
	}{
		{"move from Alpha to Beta", true, "/accounts/a"},
		{"move from no selection to Alpha", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := fakeConfigCore(t, map[string]string{
				"PATCH /accounts/a": `{}`,
				"PATCH /accounts/b": `{}`,
			})
			x := &invocation{ctx: t.Context(), client: &management.Client{URL: srv.URL, HTTP: srv.Client()}}
			o := &overview{at: time.Now()}
			a := person("a", "Alpha", "codex")
			a.PauseRevision = "seen"
			o.keep([]management.Account{a, person("b", "Beta", "codex")})
			v := &live{x: x, seen: o, loading: true, wake: make(chan struct{}, 1)}
			if tc.selectFirst {
				v.press("j")
			}
			v.press(" ")
			v.press("j")
			select {
			case <-v.wake:
			case <-time.After(5 * time.Second):
				t.Fatal("Space did not update the screen")
			}
			got := calls()
			if tc.wantPath == "" {
				if len(got) != 0 {
					t.Fatalf("Space without a selection sent %v", got)
				}
			} else if len(got) != 1 || got[0].method != "PATCH" || got[0].path != tc.wantPath {
				t.Fatalf("Space followed by j sent %v, want PATCH %s", got, tc.wantPath)
			} else if !strings.Contains(got[0].body, `"pause_revision":"seen"`) {
				t.Fatalf("Space edited the account without its pause revision: %s", got[0].body)
			}
		})
	}
}

func TestLiveSplitKeys(t *testing.T) {
	for _, tc := range []struct {
		chunks []string
		want   []string
	}{
		{[]string{"\x1b", "[", "B"}, []string{"\x1b[B"}},
		{[]string{"j\x1b[", "Ak"}, []string{"j", "\x1b[A", "k"}},
		{[]string{"\x1bO", "B\x1b", "OA"}, []string{"\x1bOB", "\x1bOA"}},
		{[]string{"\x1b[1;", "5", "B "}, []string{"\x1b[1;5B", " "}},
		{[]string{"\x1b", "f"}, []string{"\x1bf"}},
		{[]string{"\x1b[", "\x03"}, []string{"\x03"}},
		{[]string{"\x1b[1;", "\x1b[B"}, []string{"\x1b[B"}},
	} {
		var input liveKeys
		var got []string
		for _, chunk := range tc.chunks {
			got = append(got, input.split(chunk)...)
		}
		if !slices.Equal(got, tc.want) || input.timeout != nil {
			t.Errorf("reads %q gave %q with %q pending, want %q", tc.chunks, got, input.pending, tc.want)
		}
	}
}

func TestLiveEscapeTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, prefix := range []string{"\x1b", "\x1b[", "\x1bO", "\x1b[1;"} {
			var input liveKeys
			if got := input.split(prefix); len(got) != 0 {
				t.Fatalf("acted on %q immediately: %q", prefix, got)
			}
			select {
			case <-input.timeout:
				if input.expire() != (prefix == "\x1b") {
					t.Errorf("wrong Escape action for %q", prefix)
				}
			case <-time.After(200 * time.Millisecond):
				t.Fatalf("still waiting for more of %q", prefix)
			}
			if got := input.split("j"); !slices.Equal(got, []string{"j"}) {
				t.Errorf("j after %q timed out gave %q", prefix, got)
			}
		}
	})
}
