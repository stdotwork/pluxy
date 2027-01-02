package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestLiveDeviceSelectionAndDetails(t *testing.T) {
	o := &overview{}
	for i := 1; i <= 20; i++ {
		o.devices = append(o.devices, management.Device{
			ID: fmt.Sprint(i), Name: fmt.Sprintf("melbourne-studio-macbook-pro-%02d", i), Online: true,
		})
	}
	o.devices[18].Group = "Night shift"
	v := &live{seen: o}
	s := screen{width: 60, height: 10}
	view := func(want string) {
		t.Helper()
		body := v.body(s)
		got := plainLines(body)
		if !strings.Contains(got, want) || len(body) > s.height-2 {
			t.Fatalf("want %q on screen, got\n%s", want, got)
		}
	}
	v.press("d")
	view("melbourne-studio-macbook-pro-01")
	for range 19 {
		v.press("\x1b[B")
	}
	view("melbourne-studio-macbook-pro-20")
	view("› ")
	v.press("k")
	view("melbourne-studio-macbook-pro-19")
	v.press("\r")
	view("Night shift")
	for range 30 {
		v.press("j")
	}
	view("pluxy device")
	slices.Reverse(o.devices)
	o.devices[1].Name = "Library laptop"
	s.height = 24
	view("Library laptop")
	view("Night shift")
	v.press("\x1b")
	view("› Library laptop")
	v.press("\n")
	view("Night shift")
	o.devices = slices.Delete(o.devices, 1, 2)
	view("Devices")
	if got := plainLines(v.body(s)); strings.Contains(got, "Night shift") || strings.Contains(got, "Library laptop") {
		t.Fatalf("removal left a detail screen open:\n%s", got)
	}
}

func TestDeviceListShowsCompleteComputerNames(t *testing.T) {
	r := management.DevicesReply{Devices: []management.Device{
		{ID: "one", Name: "melbourne-studio-macbook-pro-01", Online: true},
		{ID: "two", Name: "melbourne-studio-macbook-pro-02"},
	}}
	for _, width := range []int{40, 60, 80, 120} {
		got := plainLines((&overview{}).deviceLines(r, width))
		for _, d := range r.Devices {
			if !strings.Contains(got, d.Name) {
				t.Errorf("missing %q at %d columns:\n%s", d.Name, width, got)
			}
		}
	}
}

func TestNarrowDeviceListFitsRoutingStatus(t *testing.T) {
	current := true
	d := management.Device{Name: "device-1", Online: true, Status: &management.DeviceStatus{
		Current: &current, RoutingCurrent: &current, RoutingState: management.RoutingRejected,
	}}
	lines := (&overview{}).deviceLines(management.DevicesReply{Devices: []management.Device{d}}, 36)
	mustContain(t, "device list", plainLines(lines), d.Name, "rejected")
	for _, l := range lines {
		if l.width() > 36 {
			t.Errorf("line overflows 36 columns: %q", l.plain())
		}
	}
}

func TestLiveBorrowedAccountsStillScroll(t *testing.T) {
	o := &overview{link: &management.LinkStatus{Name: "Laptop", Home: &management.LinkHome{Name: "Studio"}, Connection: management.ConnectionOnline}}
	for _, name := range []string{"First", "Second", "Third", "Fourth"} {
		o.accounts = append(o.accounts, management.Account{ID: name, Name: name, Source: "home"})
	}
	v := &live{seen: o}
	s := screen{width: 60, height: 8}
	v.press("d")
	if got := plainLines(v.body(s)); !strings.Contains(got, "First") || strings.Contains(got, "Fourth") {
		t.Fatalf("wrong first screen:\n%s", got)
	}
	v.press("\r")
	v.press("j")
	v.press("j")
	if got := plainLines(v.body(s)); !strings.Contains(got, "Fourth") || strings.Contains(got, "First") {
		t.Fatalf("wrong last screen:\n%s", got)
	}
}

func TestLiveDeviceNamesKeepDistinctSuffixes(t *testing.T) {
	const prefix = "制作部-melbourne-studio-macbook-pro-"
	v := &live{seen: &overview{devices: []management.Device{
		{ID: "a", Name: prefix + "01", Online: true},
		{ID: "b", Name: prefix + "02", Online: true},
	}}}
	v.press("d")
	for _, width := range []int{40, 60, 80, 120} {
		s := screen{width: width, height: 12}
		body := v.body(s)
		got := plainLines(body)
		if !strings.Contains(got, prefix+"01") || !strings.Contains(got, "02") {
			t.Errorf("indistinguishable names at %d columns:\n%s", width, got)
		}
		for _, l := range append(body, v.foot(s, v.seen.at)...) {
			if l.width() > width {
				t.Errorf("line overflows %d columns: %q", width, l.plain())
			}
		}
	}
}

func TestLiveDeviceSelectionShowsWrappedReport(t *testing.T) {
	now := time.Now()
	last := now.Add(-(120*24 + 23) * time.Hour)
	current := true
	o := &overview{at: now}
	for i := 1; i <= 4; i++ {
		o.devices = append(o.devices, management.Device{
			ID: fmt.Sprint(i), Name: fmt.Sprintf("制作部-laptop-%02d", i), Online: i != 4, LastSeen: &last,
			Requests: &management.DeviceRequests{LastHour: 7, Today: 32},
			Status: &management.DeviceStatus{Current: &current, RoutingCurrent: &current, RoutingState: management.RoutingRejected,
				Accounts: []management.DeviceAccount{{ID: "chatgpt", State: "ready"}}},
		})
	}
	for _, width := range []int{36, 40, 48, 54, 60, 80, 120} {
		v := &live{seen: o}
		v.press("d")
		v.press("k")
		s := screen{width: width, height: 10}
		body := v.body(s)
		foot := v.foot(s, now)
		got := plainLines(body)
		if len(body)+len(foot) > s.height || !strings.Contains(got, "制作部-laptop-04") || !strings.Contains(got, "› ") || !strings.Contains(got, "rejected") || !strings.Contains(got, "disconnect") || (width >= 48 && !strings.Contains(got, "23h")) {
			t.Errorf("incomplete selection at %d columns:\n%s", width, got)
		}
		for _, l := range append(body, foot...) {
			if l.width() > width {
				t.Errorf("line overflows %d columns: %q", width, l.plain())
			}
		}
	}
}

func TestLiveDeviceShortScreen(t *testing.T) {
	before := screenOf
	size := screen{width: 40, height: 8}
	screenOf = func(io.Writer, func(string) string) screen { return size }
	t.Cleanup(func() { screenOf = before })
	h := &management.LinkStatus{State: management.LinkLinked, Name: "melbourne-studio-macbook-pro-01", Home: &management.LinkHome{Name: "Studio"}, Connection: management.ConnectionOffline}
	o := &overview{link: h}
	for _, name := range []string{"Borrowed", "Borrowed2"} {
		o.accounts = append(o.accounts, person(name, name, "codex", func(a *management.Account) { a.Source = "home" }))
	}
	v := &live{x: &invocation{stdout: io.Discard, client: &management.Client{}}, seen: o}
	check := func(key string, want ...string) {
		t.Helper()
		v.press(key)
		v.draw()
		got := strings.Join(v.drawn, "\n")
		for _, part := range want {
			if !strings.Contains(got, part) {
				t.Fatalf("missing %q at %dx%d after %q:\n%s", part, size.width, size.height, key, got)
			}
		}
	}
	check("d", h.Name, "Home offline", "pluxy link status", "Borrowed ", "↑↓ scroll")
	check("j", "Borrowed2")
	h.Name = strings.Repeat("東", 61) + "-02"
	check("k", "-02", "Home offline", "Borrowed ")
	size = screen{width: 48, height: 9}
	check("\x1b[B", "-02", "Borrowed2")
	size = screen{width: 80, height: 24}
	h.Connection = management.ConnectionOnline
	check("k", "Home online", "Borrowed ", "Borrowed2")

	size = screen{width: 40, height: 8}
	current := true
	o.link = nil
	o.devices = []management.Device{
		{ID: "studio", Name: "Studio", Online: true, Status: &management.DeviceStatus{Current: &current, RoutingCurrent: &current, RoutingState: management.RoutingApplied}},
		{ID: "laptop", Name: h.Name, Status: &management.DeviceStatus{}},
	}
	check("", "Studio", "applied")
	check("j", "-02", "› ", "offline", "disconnect")
}
