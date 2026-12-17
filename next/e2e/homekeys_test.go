package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

const homeClientKey = "home-client-key-e2e-0123456789"

func chatWith(t *testing.T, base, key string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp := post(t, ctx, base, key, plainBody)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func clientKeysOn(t *testing.T, c linkCore) []mgmt.ClientKey {
	t.Helper()
	r := c.cli(t, "key", "list", "--json")
	var keys mgmt.ClientKeysReply
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &keys) != nil {
		t.Fatalf("pluxy key list: %+v", r)
	}
	return keys.Keys
}

type restartableDevice struct {
	linkCore
	path string
	stop func()
}

func startRestartableDevice(t *testing.T, upstreamURL string) *restartableDevice {
	t.Helper()
	dir := t.TempDir()
	cfg, err := json.Marshal(map[string]any{
		"listen":         fmt.Sprintf("127.0.0.1:%d", freePort(t)),
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "device-own",
				"settings":   map[string]any{"base_url": upstreamURL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": "sk-device"},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	d := &restartableDevice{path: filepath.Join(dir, "config.json")}
	if err := os.WriteFile(d.path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	d.start(t)
	return d
}

func (d *restartableDevice) start(t *testing.T) {
	t.Helper()
	base, _, stop, err := startCoreStoppable(t, filepath.Join(binDir, "pluxy"), "-config", d.path)
	if err != nil {
		t.Fatal(err)
	}
	d.linkCore = linkCore{base: base, state: filepath.Join(filepath.Dir(d.path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	d.stop = stop
}

func TestADeviceTakesItsHomesClientKeysUntilItIsUnlinked(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) { okReply(w) }
	home := startStoppableHome(t)
	homeCfg, err := os.ReadFile(home.path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(homeCfg, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["client_keys"] = []string{homeClientKey}
	homeCfg, _ = json.Marshal(cfg)
	home.stop()
	if err := os.WriteFile(home.path, homeCfg, 0o600); err != nil {
		t.Fatal(err)
	}
	home.start(t)
	dev := startRestartableDevice(t, u.URL)

	if status := chatWith(t, dev.base, homeClientKey); status != http.StatusUnauthorized {
		t.Fatalf("the home's client key on a device not linked yet: %d, want 401", status)
	}
	linkDevice(t, home.linkCore, dev.linkCore)
	within(t, 10*time.Second, "the device takes the home's client key", func() bool {
		return chatWith(t, dev.base, homeClientKey) == http.StatusOK
	})
	if status := chatWith(t, dev.base, clientKey); status != http.StatusOK {
		t.Fatalf("the device's own client key while linked: %d, want 200", status)
	}
	if status := chatWith(t, home.base, clientKey); status != http.StatusUnauthorized {
		t.Fatalf("the device's own key on the home: %d, want 401: keys go from the home to its devices only", status)
	}

	keys := clientKeysOn(t, dev.linkCore)
	i := slices.IndexFunc(keys, func(k mgmt.ClientKey) bool { return k.Source == mgmt.KeySourceHome })
	if i < 0 || len(keys) != 2 || strings.Contains(keys[i].Masked, homeClientKey) {
		t.Fatalf("pluxy key list on the device: %+v, want its own key and the home's, masked and from home", keys)
	}
	homeKeyID := keys[i].ID
	if r := dev.cli(t, "key", "list"); r.code != 0 || !strings.Contains(r.stdout, "from home") {
		t.Errorf("pluxy key list on the device does not say which key is from home: %+v", r)
	}
	homeName := dev.linkStatus(t).Home.Name
	for _, args := range [][]string{{"key", "remove", homeKeyID}, {"key", "set", homeKeyID, "label=mine"}} {
		r := dev.cli(t, append(args, "--json")...)
		if r.code != 6 || !strings.Contains(r.stderr, `"code":"conflict"`) || !strings.Contains(r.stderr, homeName) {
			t.Errorf("pluxy %s on the device: %+v, want exit 6 with a conflict naming the home %q", strings.Join(args, " "), r, homeName)
		}
	}
	if r := dev.cli(t, "key", "show", homeKeyID); r.code == 0 || strings.Contains(r.stdout, homeClientKey) {
		t.Errorf("pluxy key show of the home's key on the device: %+v, want it refused", r)
	}
	if status := chatWith(t, dev.base, homeClientKey); status != http.StatusOK {
		t.Fatalf("the home's client key after the refused edits: %d, want 200", status)
	}

	home.stop()
	dev.stop()
	dev.start(t)
	if status := chatWith(t, dev.base, homeClientKey); status != http.StatusOK {
		t.Fatalf("the home's client key on a device restarted while its home is away: %d, want 200", status)
	}
	home.start(t)
	within(t, 70*time.Second, "the device reconnects to its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})

	if r := dev.cli(t, "unlink"); r.code != 0 {
		t.Fatalf("pluxy unlink: %+v", r)
	}
	if status := chatWith(t, dev.base, homeClientKey); status != http.StatusUnauthorized {
		t.Fatalf("the home's client key after unlinking: %d, want 401", status)
	}
	if status := chatWith(t, dev.base, clientKey); status != http.StatusOK {
		t.Fatalf("the device's own client key after unlinking: %d, want 200", status)
	}
	if keys := clientKeysOn(t, dev.linkCore); len(keys) != 1 || keys[0].Source != "" {
		t.Errorf("pluxy key list after unlinking: %+v, want only the device's own key", keys)
	}
}
