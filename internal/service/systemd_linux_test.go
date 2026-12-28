//go:build linux

package service_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/internal/service/servicetest"
)

func lingerOn(f *servicetest.Fake) bool {
	_, err := os.Stat(filepath.Join(f.LingerDir, f.User))
	return err == nil
}

func TestInstallStartsAndLingers(t *testing.T) {
	ctx := context.Background()
	f := servicetest.New(t.TempDir())
	sd := f.Systemd()
	want := service.Unit{Program: "/opt/pluxy/pluxy", Config: "/home/someone/.local/share/pluxy/config.json"}
	res, err := sd.Install(ctx, want)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Written || !res.Started || res.Restarted || res.Unit.Linger != service.LingerByPluxy {
		t.Errorf("first install: %+v", res)
	}
	if f.Active() != "active" || !f.Enabled() || !lingerOn(f) {
		t.Errorf("after install: active %q, enabled %v, linger %v", f.Active(), f.Enabled(), lingerOn(f))
	}
	got, found, err := sd.ReadUnit()
	if err != nil || !found || got.Config != want.Config || got.Program != want.Program {
		t.Fatalf("ReadUnit = %+v, %v, %v", got, found, err)
	}

	res, err = sd.Install(ctx, want)
	if err != nil {
		t.Fatal(err)
	}
	if res.Written || res.Started || res.Restarted || res.Unit.Linger != service.LingerByPluxy {
		t.Errorf("same install again changed something: %+v", res)
	}

	want.Program = "/opt/pluxy-2/pluxy"
	res, err = sd.Install(ctx, want)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Written || !res.Restarted {
		t.Errorf("a new program did not restart the service: %+v", res)
	}
}

func TestStartsWithTheComputerWithoutTouchingWhatRuns(t *testing.T) {
	ctx := context.Background()
	f := servicetest.New(t.TempDir())
	sd := f.Systemd()
	want := service.Unit{Program: "/opt/pluxy/pluxy", Config: "/home/someone/.local/share/pluxy/config.json"}
	if err := sd.SetStarts(ctx, want, true); err != nil {
		t.Fatal(err)
	}
	if f.Active() != "inactive" || !f.Enabled() || !lingerOn(f) {
		t.Fatalf("turned on beside a pluxy started by hand: active %q, enabled %v, linger %v", f.Active(), f.Enabled(), lingerOn(f))
	}
	if err := sd.SetStarts(ctx, want, false); err != nil {
		t.Fatal(err)
	}
	if _, found, err := sd.ReadUnit(); found || err != nil || lingerOn(f) {
		t.Fatalf("turned off with nothing running: found %v, linger %v, %v", found, lingerOn(f), err)
	}
	if _, err := sd.Install(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := sd.SetStarts(ctx, want, false); err != nil {
		t.Fatal(err)
	}
	if f.Active() != "active" || f.Enabled() {
		t.Fatalf("turned off while the service runs: active %q, enabled %v", f.Active(), f.Enabled())
	}
	if err := sd.SetStarts(ctx, want, true); err != nil {
		t.Fatal(err)
	}
	if f.Active() != "active" || !f.Enabled() {
		t.Fatalf("turned on again: active %q, enabled %v", f.Active(), f.Enabled())
	}
	want.Config = "/home/someone/other.json"
	var other *service.OtherConfigError
	if err := sd.SetStarts(ctx, want, true); !errors.As(err, &other) {
		t.Fatalf("another config: %v", err)
	}
}

func TestInstallRefusesAnotherConfig(t *testing.T) {
	ctx := context.Background()
	f := servicetest.New(t.TempDir())
	sd := f.Systemd()
	if _, err := sd.Install(ctx, service.Unit{Program: "/p", Config: "/a/config.json"}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(sd.UnitPath())
	_, err := sd.Install(ctx, service.Unit{Program: "/p", Config: "/b/config.json"})
	var other *service.OtherConfigError
	if !errors.As(err, &other) || other.Config != "/a/config.json" {
		t.Fatalf("err = %v, want OtherConfigError for /a/config.json", err)
	}
	after, _ := os.ReadFile(sd.UnitPath())
	if string(before) != string(after) {
		t.Error("the refused install changed the unit file")
	}
	if _, err := sd.Remove(ctx, "/b/config.json"); !errors.As(err, &other) {
		t.Fatalf("Remove for another config: err = %v", err)
	}
	if err := sd.SetStarts(ctx, service.Unit{Config: "/b/config.json"}, false); !errors.As(err, &other) || !f.Enabled() {
		t.Errorf("disable for another config: err = %v, enabled = %v", err, f.Enabled())
	}
	if _, err := os.Stat(sd.UnitPath()); err != nil {
		t.Error("the refused remove took the unit file out")
	}
}

func TestLingerTurnedOnBeforeStaysOn(t *testing.T) {
	ctx := context.Background()
	f := servicetest.New(t.TempDir())
	if err := os.MkdirAll(f.LingerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.LingerDir, f.User), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	sd := f.Systemd()
	res, err := sd.Install(ctx, service.Unit{Program: "/p", Config: "/c.json"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Unit.Linger != service.LingerBefore {
		t.Errorf("linger owner %q, want %q", res.Unit.Linger, service.LingerBefore)
	}
	rem, err := sd.Remove(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if rem.LingerOff || !lingerOn(f) {
		t.Error("remove turned off lingering that was on before pluxy")
	}
}

func TestLingerRefusedStillInstalls(t *testing.T) {
	ctx := context.Background()
	f := servicetest.New(t.TempDir())
	f.LingerFails = errors.New("Access denied")
	res, err := f.Systemd().Install(ctx, service.Unit{Program: "/p", Config: "/c.json"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Unit.Linger != service.LingerOff || res.LingerErr == nil || !strings.Contains(res.LingerErr.Error(), "Access denied") {
		t.Errorf("install with lingering refused: %+v", res)
	}
	if f.Active() != "active" {
		t.Error("the service did not start")
	}
}

func TestRemoveLeavesNothing(t *testing.T) {
	ctx := context.Background()
	f := servicetest.New(t.TempDir())
	sd := f.Systemd()
	if _, err := sd.Install(ctx, service.Unit{Program: "/p", Config: "/c.json"}); err != nil {
		t.Fatal(err)
	}
	res, err := sd.Remove(ctx, "/c.json")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Found || !res.LingerOff {
		t.Errorf("remove: %+v", res)
	}
	if _, err := os.Stat(sd.UnitPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("unit file still there: %v", err)
	}
	if _, err := os.Stat(f.UnitDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("unit folder still there: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(f.UnitDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("systemd folder still there: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(filepath.Dir(f.UnitDir))); err != nil {
		t.Errorf("the config folder above systemd went too: %v", err)
	}
	st, err := sd.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Loaded() || f.Active() != "inactive" || f.Enabled() || lingerOn(f) {
		t.Errorf("after remove: state %+v, active %q, enabled %v, linger %v", st, f.Active(), f.Enabled(), lingerOn(f))
	}

	res, err = sd.Remove(ctx, "")
	if err != nil || res.Found {
		t.Errorf("second remove: %+v, %v", res, err)
	}
}

func TestInstallSaysWhenSystemdReadsAnotherFile(t *testing.T) {
	f := servicetest.New(t.TempDir())
	f.Fragment = "/etc/systemd/user/pluxy.service"
	_, err := f.Systemd().Install(context.Background(), service.Unit{Program: "/p", Config: "/c.json"})
	if err == nil || !strings.Contains(err.Error(), "/etc/systemd/user/pluxy.service") {
		t.Fatalf("err = %v", err)
	}
	if slices.ContainsFunc(f.Calls(), func(c string) bool {
		return strings.Contains(c, " start ") || strings.HasSuffix(c, " enable pluxy.service")
	}) {
		t.Errorf("enabled or started a unit systemd does not read from pluxy's file: %q", f.Calls())
	}
}

func TestControlRefusesAnotherLoadedUnit(t *testing.T) {
	ctx := t.Context()
	f := servicetest.New(t.TempDir())
	sd := f.Systemd()
	if _, err := sd.Install(ctx, service.Unit{Program: "/p", Config: "/c.json"}); err != nil {
		t.Fatal(err)
	}
	f.Fragment = "/etc/systemd/user/pluxy.service"
	if err := sd.Control(ctx, "stop"); err == nil || !strings.Contains(err.Error(), f.Fragment) || f.Active() != "active" {
		t.Errorf("stop: %v, active: %q", err, f.Active())
	}
}

func TestDisableRefusesAnotherLoadedUnit(t *testing.T) {
	ctx := context.Background()
	f := servicetest.New(t.TempDir())
	sd := f.Systemd()
	want := service.Unit{Program: "/p", Config: "/c.json"}
	if _, err := sd.Install(ctx, want); err != nil {
		t.Fatal(err)
	}
	f.Fragment = "/etc/systemd/user/pluxy.service"
	if err := sd.SetStarts(ctx, want, false); err == nil || !strings.Contains(err.Error(), f.Fragment) {
		t.Errorf("disable: %v", err)
	}
	if _, err := sd.Remove(ctx, want.Config); err == nil || !strings.Contains(err.Error(), f.Fragment) {
		t.Errorf("remove: %v", err)
	}
	if f.Active() != "active" || !f.Enabled() || !lingerOn(f) {
		t.Errorf("changed another unit: %v", f.Calls())
	}
}

func TestCheckWithoutSystemctl(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	sd, err := service.NewSystemd(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if err := sd.Check(context.Background()); !errors.Is(err, service.ErrUnsupported) {
		t.Errorf("Check = %v", err)
	}
}

func TestCheckWithoutUserManager(t *testing.T) {
	f := servicetest.New(t.TempDir())
	f.NoManager = true
	err := f.Systemd().Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no systemd user manager") || !strings.Contains(err.Error(), "No medium found") {
		t.Fatalf("err = %v", err)
	}
}

func TestControlNeedsAnInstall(t *testing.T) {
	f := servicetest.New(t.TempDir())
	if err := f.Systemd().Control(context.Background(), "start"); !errors.Is(err, service.ErrNotInstalled) {
		t.Fatalf("err = %v", err)
	}
}

func TestRemoveKeepsAUnitFolderThatHoldsOtherFiles(t *testing.T) {
	ctx := context.Background()
	f := servicetest.New(t.TempDir())
	sd := f.Systemd()
	if _, err := sd.Install(ctx, service.Unit{Program: "/p", Config: "/c.json"}); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(f.UnitDir, "other.service")
	if err := os.WriteFile(other, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sd.Remove(ctx, "/c.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("remove took a file that is not pluxy's: %v", err)
	}
}

func TestRemoveKeepsLinkedUnitFolders(t *testing.T) {
	for _, level := range []string{"user", "systemd", "moved"} {
		t.Run(level, func(t *testing.T) {
			f := servicetest.New(t.TempDir())
			link, dir := f.UnitDir, t.TempDir()
			if level == "systemd" {
				link = filepath.Dir(link)
			}
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dir, link); err != nil {
				t.Fatal(err)
			}
			sd := f.Systemd()
			if _, err := sd.Install(t.Context(), service.Unit{Program: "/p", Config: "/c.json"}); err != nil {
				t.Fatal(err)
			}
			other := "other.service"
			if level == "moved" {
				other, dir = service.Name, t.TempDir()
				sd.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
					if name == "systemctl" && args[1] == "disable" {
						if err := os.Remove(link); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(dir, link); err != nil {
							t.Fatal(err)
						}
					}
					return f.Run(ctx, name, args...)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, other), []byte("other"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := sd.Remove(t.Context(), "/c.json"); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(filepath.Join(link, other)); err != nil || string(b) != "other" {
				t.Fatalf("other unit via link: %q, %v", b, err)
			}
		})
	}
}
