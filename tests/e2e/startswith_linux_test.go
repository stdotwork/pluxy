//go:build linux

package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/service"
	mgmt "github.com/stdotwork/pluxy/management"
)

func TestStatusSaysWhetherPluxyStartsWithTheComputer(t *testing.T) {
	t.Parallel()
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "systemctl"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := newPluxyHome(t)
	root := strings.TrimPrefix(h.env[0], "HOME=")
	env := append(h.env, "PATH="+tools+":"+os.Getenv("PATH"))
	if r := h.run(t, t.TempDir(), nil, "init", "-port", "0"); r.code != 0 {
		t.Fatalf("init: %s", r)
	}
	served := func(settled func(mgmt.Status) bool) mgmt.Status {
		t.Helper()
		base, _, stop, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "serve")
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		var s mgmt.Status
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && !settled(s); time.Sleep(50 * time.Millisecond) {
			s = mgmt.Status{}
			if code, body := managed(t, base, localKey(t, h.homeCfg), http.MethodGet, "/status"); code != http.StatusOK || json.Unmarshal(body, &s) != nil {
				t.Fatalf("GET /status: %d %s", code, body)
			}
		}
		return s
	}
	known := func(s mgmt.Status) bool { return s.StartsWithComputer != nil }

	if !service.RunByAnotherManager(os.Getenv) {
		const command = "pluxy stop && pluxy service install"
		if s := served(known); !known(s) || *s.StartsWithComputer || s.ServiceCommand != command {
			t.Errorf("pluxy serve by hand: starts %v, command %q, want %q", s.StartsWithComputer, s.ServiceCommand, command)
		}
	}

	unit, err := service.Unit{Program: "/opt/pluxy/pluxy", Config: h.homeCfg}.Render()
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, ".config", "systemd", "user")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, service.Name), unit, 0o644); err != nil {
		t.Fatal(err)
	}
	if s := served(known); !known(s) || !*s.StartsWithComputer || s.ServiceCommand != "" {
		t.Errorf("with pluxy's service for this config: starts %v, command %q", s.StartsWithComputer, s.ServiceCommand)
	}
}

const switchingSystemctl = `#!/bin/sh
[ "$1" = --user ] && shift
case "$1" in
show) printf 'LoadState=loaded\nActiveState=active\nUnitFileState=%s\nFragmentPath=%s\n' "$(cat "$SWITCH_STATE")" "$HOME/.config/systemd/user/pluxy.service" ;;
enable) printf enabled > "$SWITCH_STATE" ;;
disable) [ "$2" = --now ] && exit 1; printf disabled > "$SWITCH_STATE" ;;
esac
`

func TestStartWithTheComputerIsSwitchedWhilePluxyRuns(t *testing.T) {
	t.Parallel()
	tools := t.TempDir()
	for name, script := range map[string]string{"systemctl": switchingSystemctl, "loginctl": "#!/bin/sh\nexit 1\n"} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	unitState := filepath.Join(tools, "state")
	if err := os.WriteFile(unitState, []byte("disabled"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newPluxyHome(t)
	root := strings.TrimPrefix(h.env[0], "HOME=")
	env := append(h.env, "PATH="+tools+":"+os.Getenv("PATH"), "SWITCH_STATE="+unitState)
	if r := h.run(t, t.TempDir(), nil, "init", "-port", strconv.Itoa(freePort(t))); r.code != 0 {
		t.Fatalf("init: %s", r)
	}
	unit, err := service.Unit{Program: "/opt/pluxy/pluxy", Config: h.homeCfg}.Render()
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, ".config", "systemd", "user")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "pluxy.service"), unit, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _, stop, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "serve")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	key := localKey(t, h.homeCfg)
	starts := func() (s mgmt.Status) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && s.StartsWithComputer == nil; time.Sleep(50 * time.Millisecond) {
			if code, body := managed(t, base, key, http.MethodGet, "/status"); code != http.StatusOK || json.Unmarshal(body, &s) != nil {
				t.Fatalf("GET /status: %d %s", code, body)
			}
		}
		if s.StartsWithComputer == nil || !s.CanStartWith {
			t.Fatalf("status %+v", s)
		}
		return s
	}
	if *starts().StartsWithComputer {
		t.Error("a unit that is turned off counts as starting with the computer")
	}
	for _, on := range []bool{true, false} {
		if code, body := managedJSON(t, base, key, http.MethodPut, "/start-with-computer", mgmt.StartWithComputer{On: on}); code != http.StatusOK {
			t.Fatalf("set to %v: %d %s", on, code, body)
		}
		if got := *starts().StartsWithComputer; got != on {
			t.Errorf("set to %v, status says %v", on, got)
		}
	}
}
