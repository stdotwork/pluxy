package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/events"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

func startEventsCore(t *testing.T) *Core {
	t.Helper()
	cfg, _ := json.Marshal(map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key",
		"packages": map[string]any{"dir": filepath.Join(t.TempDir(), "packages")},
	})
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

func nextPackageChange(t *testing.T, sub *events.Subscription) management.PackageChanged {
	t.Helper()
	select {
	case ev, ok := <-sub.Events():
		if !ok {
			t.Fatal("the event stream closed")
		}
		if ev.Type != management.EventPackageChanged {
			t.Fatalf("event %q, want package.changed", ev.Type)
		}
		var p management.PackageChanged
		if err := json.Unmarshal(ev.Data, &p); err != nil {
			t.Fatal(err)
		}
		return p
	case <-time.After(10 * time.Second):
		t.Fatal("no package.changed event")
	}
	return management.PackageChanged{}
}

func expectNoEvent(t *testing.T, sub *events.Subscription) {
	t.Helper()
	select {
	case ev := <-sub.Events():
		t.Fatalf("unexpected event %s %s", ev.Type, ev.Data)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestPackageChangedFollowsInstallEnableDisableUpgradeAndRemoval(t *testing.T) {
	c := startEventsCore(t)
	sub := c.Events().Subscribe([]string{management.EventPackageChanged}, "")
	defer sub.Close()
	folder := themeFolder(t)
	install := func(src string, replace bool) {
		t.Helper()
		_, err := c.Install(context.Background(), InstallRequest{Source: &packages.Source{Kind: packages.SourceFolder, Path: src}, AllowUnverified: true, Enable: true, Replace: replace})
		if err != nil {
			t.Fatal(err)
		}
	}

	steps := []struct {
		do   func()
		want management.PackageChanged
	}{
		{func() { install(folder, false) }, management.PackageChanged{ID: "acme/themes", Version: "1.0.0", OldState: management.PackageNotInstalled, State: "active"}},
		{func() { mustView(t)(c.SetEnabled("acme/themes", false)) }, management.PackageChanged{ID: "acme/themes", Version: "1.0.0", OldState: "active", State: "disabled"}},
		{func() { mustView(t)(c.SetEnabled("acme/themes", true)) }, management.PackageChanged{ID: "acme/themes", Version: "1.0.0", OldState: "disabled", State: "active"}},
		{func() {
			next := themeFolder(t)
			b, _ := os.ReadFile(filepath.Join(next, "pluxy-extension.json"))
			if err := os.WriteFile(filepath.Join(next, "pluxy-extension.json"), []byte(strings.Replace(string(b), `"1.0.0"`, `"1.1.0"`, 1)), 0o644); err != nil {
				t.Fatal(err)
			}
			install(next, true)
		}, management.PackageChanged{ID: "acme/themes", Version: "1.1.0", OldState: "active", State: "active"}},
		{func() {
			if err := c.RemovePackage("acme/themes", false); err != nil {
				t.Fatal(err)
			}
		}, management.PackageChanged{ID: "acme/themes", Version: "1.1.0", OldState: "active", State: management.PackageNotInstalled}},
	}
	for i, s := range steps {
		s.do()
		if got := nextPackageChange(t, sub); got != s.want {
			t.Errorf("step %d: event %+v, want %+v", i, got, s.want)
		}
	}
	expectNoEvent(t, sub)
}

func TestPackageChangedStaysQuietWhenNothingShownChanged(t *testing.T) {
	c := startEventsCore(t)
	sub := c.Events().Subscribe([]string{management.EventPackageChanged}, "")
	defer sub.Close()
	if _, err := c.Install(context.Background(), InstallRequest{Source: &packages.Source{Kind: packages.SourceFolder, Path: themeFolder(t)}, AllowUnverified: true, Enable: true}); err != nil {
		t.Fatal(err)
	}
	nextPackageChange(t, sub)
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	expectNoEvent(t, sub)
}

func TestPackageViewsStayCurrentWithNoListener(t *testing.T) {
	c := startEventsCore(t)
	if _, err := c.Install(context.Background(), InstallRequest{Source: &packages.Source{Kind: packages.SourceFolder, Path: themeFolder(t)}, AllowUnverified: true, Enable: true}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	sub := c.Events().Subscribe([]string{management.EventPackageChanged}, "")
	defer sub.Close()
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	expectNoEvent(t, sub)
}

func mustView(t *testing.T) func(PackageView, error) {
	return func(_ PackageView, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestAChangedManagementKeyEndsOpenStreams(t *testing.T) {
	c := startEventsCore(t)
	sub := c.Events().Subscribe(nil, "")
	defer sub.Close()
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	select {
	case _, open := <-sub.Events():
		if !open {
			t.Fatal("a reload that kept the key ended the stream")
		}
	case <-time.After(200 * time.Millisecond):
	}
	b, err := os.ReadFile(c.opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.opts.ConfigPath, []byte(strings.Replace(string(b), "mgmt-key", "mgmt-key-rotated", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	select {
	case _, open := <-sub.Events():
		if open {
			t.Fatal("an event arrived instead of the stream ending")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the stream opened with the old key is still open")
	}
	later := c.Events().Subscribe(nil, "")
	defer later.Close()
	if !c.Events().Listening() {
		t.Fatal("the bus stopped taking subscriptions after the key changed")
	}
}
