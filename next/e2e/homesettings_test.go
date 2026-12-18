package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

type bundledCore struct {
	linkCore
	bin, index, path string
	stop             func()
}

func startBundledCore(t *testing.T, bin, index string, extra map[string]any) *bundledCore {
	t.Helper()
	dir := t.TempDir()
	cfg := map[string]any{
		"listen":          fmt.Sprintf("127.0.0.1:%d", freePort(t)),
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
	}
	for k, v := range extra {
		cfg[k] = v
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := &bundledCore{bin: bin, index: index, path: filepath.Join(dir, "config.json")}
	if err := os.WriteFile(c.path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	c.start(t)
	return c
}

func (c *bundledCore) start(t *testing.T) {
	t.Helper()
	base, _, stop, err := startCoreEnv(t, nil, c.bin, "-config", c.path, "-bundled", c.index)
	if err != nil {
		t.Fatal(err)
	}
	c.linkCore = linkCore{base: base, state: filepath.Join(filepath.Dir(c.path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	c.stop = stop
}

func chatModel(t *testing.T, c linkCore, model string) int {
	t.Helper()
	return chatWithBody(t, c.base, clientKey, `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
}

func chatWithBody(t *testing.T, base, key, body string) int {
	t.Helper()
	resp := post(t, t.Context(), base, key, body)
	resp.Body.Close()
	return resp.StatusCode
}

func (c linkCore) chainNames(t *testing.T) []string {
	t.Helper()
	r := c.cli(t, "chain", "list", "--json")
	var chains mgmt.ChainsReply
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &chains) != nil {
		t.Fatalf("pluxy chain list: %+v", r)
	}
	var names []string
	for _, ch := range chains.Chains {
		names = append(names, ch.Name)
	}
	return names
}

func (c linkCore) setting(t *testing.T, name string) string {
	t.Helper()
	r := c.cli(t, "settings", "get", name)
	if r.code != 0 {
		t.Fatalf("pluxy settings get %s: %+v", name, r)
	}
	return strings.TrimSpace(r.stdout)
}

func TestADeviceFollowsItsHomesRoutingModelNamesAndExtensions(t *testing.T) {
	t.Parallel()
	const (
		alias = `extensions.example/oauth.model_alias`
		extra = "acme/extra"
		off   = "acme/off"
	)
	srv := oauthtest.New(t)
	index := bundledRegistry(t, map[string]string{oauthProvider: "oauth/oauth", extra: "testext", off: "testext"})
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	bin := buildPluxyWithBundledDigest(t, hex.EncodeToString(sum[:]))

	home := startBundledCore(t, bin, index, nil)
	for _, id := range []string{oauthProvider, extra, off} {
		if r := home.cli(t, "ext", "install", id); r.code != 0 {
			t.Fatalf("pluxy ext install %s on the home: %+v", id, r)
		}
	}
	if r := home.cli(t, "ext", "disable", off); r.code != 0 {
		t.Fatalf("pluxy ext disable %s on the home: %+v", off, r)
	}
	packageLogin(t, home.base, srv, oauthProvider, "work")
	if r := home.cli(t, "settings", "set", alias+`=[{"name":"gpt-test","alias":"fast"}]`, "routing.max_attempts=3"); r.code != 0 {
		t.Fatalf("pluxy settings set on the home: %+v", r)
	}
	if r := home.cli(t, "chain", "set", "smart", "fast@"+oauthProvider); r.code != 0 {
		t.Fatalf("pluxy chain set on the home: %+v", r)
	}
	if chatModel(t, home.linkCore, "smart") != http.StatusOK || chatModel(t, home.linkCore, "fast") != http.StatusOK {
		t.Fatal("the home does not serve its own chain and alias")
	}

	dev := startBundledCore(t, bin, index, map[string]any{
		"routing":    map[string]any{"chains": map[string]any{"own": []any{map[string]any{"model": "gpt-test"}}}},
		"extensions": map[string]any{oauthProvider: map[string]any{"model_alias": []any{map[string]any{"name": "gpt-test", "alias": "mine"}}}},
	})
	ownAlias := dev.setting(t, alias)
	if status := chatModel(t, dev.linkCore, "smart"); status == http.StatusOK {
		t.Fatalf("the device serves the home's chain before it is linked: %d", status)
	}

	linkDevice(t, home.linkCore, dev.linkCore)
	within(t, 30*time.Second, "the device lists the home's chain", func() bool {
		return slices.Equal(dev.chainNames(t), []string{"smart"})
	})
	if got := dev.setting(t, alias); !strings.Contains(got, `"fast"`) || strings.Contains(got, `"mine"`) {
		t.Errorf("pluxy settings get %s on the device = %s, want the home's alias", alias, got)
	}
	if got := dev.setting(t, "routing.max_attempts"); got != "3" {
		t.Errorf("routing.max_attempts on the device = %s, want the home's 3", got)
	}
	within(t, 30*time.Second, "the device routes the home's chain and alias", func() bool {
		return chatModel(t, dev.linkCore, "smart") == http.StatusOK && chatModel(t, dev.linkCore, "fast") == http.StatusOK
	})
	within(t, 30*time.Second, "the device installs the extensions its home has turned on", func() bool {
		var ids []string
		for _, p := range installedPackages(t, dev.base) {
			ids = append(ids, p.ID)
		}
		return slices.Contains(ids, oauthProvider) && slices.Contains(ids, extra)
	})
	for _, p := range installedPackages(t, dev.base) {
		if p.ID == off {
			t.Errorf("the device installed %s, which its home has turned off", off)
		}
	}

	homeName := dev.linkStatus(t).Home.Name
	for _, args := range [][]string{
		{"chain", "set", "smart", "gpt-test"},
		{"chain", "remove", "smart"},
		{"settings", "set", alias + "=[]"},
		{"settings", "set", "routing.strategy=round-robin"},
	} {
		r := dev.cli(t, append(args, "--json")...)
		if r.code != 6 || !strings.Contains(r.stderr, `"code":"conflict"`) || !strings.Contains(r.stderr, homeName) {
			t.Errorf("pluxy %s on the device: %+v, want exit 6, a conflict naming the home %q", strings.Join(args, " "), r, homeName)
		}
	}
	if r := dev.cli(t, "settings", "list", "routing"); r.code != 0 || !strings.Contains(r.stdout, "Managed on your home "+homeName) {
		t.Errorf("pluxy settings list routing on the device does not say the home manages it: %+v", r)
	}
	file, err := os.ReadFile(dev.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(file), "smart") || strings.Contains(string(file), "fast") {
		t.Errorf("the home's settings were written into the device's config file:\n%s", file)
	}

	home.stop()
	dev.stop()
	dev.start(t)
	if got := dev.chainNames(t); !slices.Equal(got, []string{"smart"}) {
		t.Errorf("a device restarted while its home is away lists chains %q, want the home's", got)
	}
	home.start(t)
	within(t, 70*time.Second, "the device reconnects to its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})

	if r := dev.cli(t, "unlink"); r.code != 0 {
		t.Fatalf("pluxy unlink: %+v", r)
	}
	within(t, 10*time.Second, "the device's own chain is back", func() bool {
		return slices.Equal(dev.chainNames(t), []string{"own"})
	})
	if got := dev.setting(t, alias); got != ownAlias {
		t.Errorf("%s after unlinking = %s, want the device's own %s", alias, got, ownAlias)
	}
	if r := dev.cli(t, "settings", "set", "routing.strategy=round-robin"); r.code != 0 {
		t.Errorf("changing routing after unlinking: %+v", r)
	}
	var ids []string
	for _, p := range installedPackages(t, dev.base) {
		ids = append(ids, p.ID)
	}
	if !slices.Contains(ids, extra) {
		t.Errorf("unlinking removed %s from the device: %v", extra, ids)
	}
}

func packageLogin(t *testing.T, base string, srv *oauthtest.Server, extension, id string) {
	t.Helper()
	var l loginReply
	if code := manage(t, base, "POST", "/accounts", map[string]any{
		"id": id, "extension": extension, "method": "device", "settings": map[string]string{"base_url": srv.URL},
	}, &l); code != http.StatusAccepted || l.Login.Prompt == nil {
		t.Fatalf("starting the login: status %d, %+v", code, l.Login)
	}
	srv.ApproveDevice(l.Login.Prompt.UserCode)
	within(t, 15*time.Second, "the login finishes", func() bool {
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
		return l.Login.State != "pending"
	})
	if l.Login.State != "done" {
		t.Fatalf("login ended %s: %+v", l.Login.State, l.Login.Error)
	}
}

func devicePackage(t *testing.T, base, id string) (mgmt.Package, bool) {
	t.Helper()
	for _, p := range installedPackages(t, base) {
		if p.ID == id {
			return p, true
		}
	}
	return mgmt.Package{}, false
}

func TestADeviceFollowsItsHomesPackagesEvenWhenItAlreadyRunsThem(t *testing.T) {
	t.Parallel()
	const extra = "acme/extra"
	index := bundledRegistry(t, map[string]string{extra: "testext"})
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	bin := buildPluxyWithBundledDigest(t, hex.EncodeToString(sum[:]))

	home := startBundledCore(t, bin, index, nil)
	dev := startBundledCore(t, bin, index, nil)
	for _, c := range []linkCore{home.linkCore, dev.linkCore} {
		if r := c.cli(t, "ext", "install", extra); r.code != 0 {
			t.Fatalf("pluxy ext install %s: %+v", extra, r)
		}
	}
	linkDevice(t, home.linkCore, dev.linkCore)
	homeName := dev.linkStatus(t).Home.Name
	enabled := func() bool {
		p, ok := devicePackage(t, dev.base, extra)
		return ok && p.Enabled
	}
	if p, ok := devicePackage(t, dev.base, extra); !ok || p.Home != homeName {
		t.Errorf("GET /packages on the device names %q as the extension's home = %+v, want %q", p.Home, p, homeName)
	}
	if p, ok := devicePackage(t, home.base, extra); !ok || p.Home != "" {
		t.Errorf("GET /packages on the home names %q as the extension's home, want none", p.Home)
	}

	if r := home.cli(t, "ext", "disable", extra); r.code != 0 {
		t.Fatalf("pluxy ext disable %s on the home: %+v", extra, r)
	}
	within(t, 30*time.Second, "the device turns off the extension its home turned off", func() bool { return !enabled() })
	for _, args := range [][]string{{"ext", "enable", extra}, {"ext", "disable", extra}, {"ext", "remove", extra}, {"ext", "install", extra}, {"ext", "pin", extra + "@9.9.9"}} {
		r := dev.cli(t, append(args, "--json")...)
		t.Logf("pluxy %s on the device: exit %d, %s", strings.Join(args, " "), r.code, strings.TrimSpace(r.stderr))
		if r.code != 6 || !strings.Contains(r.stderr, `"code":"conflict"`) || !strings.Contains(r.stderr, homeName) {
			t.Errorf("pluxy %s on the device: %+v, want exit 6, a conflict naming the home %q", strings.Join(args, " "), r, homeName)
		}
	}
	if _, ok := devicePackage(t, dev.base, extra); !ok {
		t.Error("the refused commands removed the extension from the device")
	}

	if r := home.cli(t, "ext", "enable", extra); r.code != 0 {
		t.Fatalf("pluxy ext enable %s on the home: %+v", extra, r)
	}
	within(t, 30*time.Second, "the device turns on the extension its home turned on", enabled)

	if r := home.cli(t, "ext", "remove", extra); r.code != 0 {
		t.Fatalf("pluxy ext remove %s on the home: %+v", extra, r)
	}
	within(t, 30*time.Second, "the device turns off an extension its home removed", func() bool {
		p, ok := devicePackage(t, dev.base, extra)
		return ok && !p.Enabled
	})
	if p, _ := devicePackage(t, dev.base, extra); p.Home != "" {
		t.Errorf("the device still names %q as the home of an extension its home removed", p.Home)
	}
	if r := dev.cli(t, "ext", "enable", extra); r.code != 0 {
		t.Errorf("pluxy ext enable %s on the device after its home removed it: %+v, want it to be the device's own", extra, r)
	}
}

func TestADeviceRunsTheVersionOfEachPackageItsHomeRuns(t *testing.T) {
	const extra = "acme/extra"
	index := bundledReleases(t, map[string]string{extra: "testext"}, "0.2.0", "0.1.0")
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	bin := buildPluxyWithBundledDigest(t, hex.EncodeToString(sum[:]))

	home := startBundledCore(t, bin, index, nil)
	dev := startBundledCore(t, bin, index, nil)
	if r := home.cli(t, "ext", "install", extra+"@0.1.0"); r.code != 0 {
		t.Fatalf("pluxy ext install %s@0.1.0 on the home: %+v", extra, r)
	}
	if r := dev.cli(t, "ext", "install", extra); r.code != 0 {
		t.Fatalf("pluxy ext install %s on the device: %+v", extra, r)
	}
	version := func(c linkCore) string {
		p, _ := devicePackage(t, c.base, extra)
		return p.Version
	}
	if v := version(dev.linkCore); v != "0.2.0" {
		t.Fatalf("the device installed %s, want the newest, 0.2.0", v)
	}
	linkDevice(t, home.linkCore, dev.linkCore)
	within(t, 30*time.Second, "the device moves down to the version its home runs", func() bool { return version(dev.linkCore) == "0.1.0" })

	if r := home.cli(t, "ext", "install", extra+"@0.2.0"); r.code != 0 {
		t.Fatalf("pluxy ext install %s@0.2.0 on the home: %+v", extra, r)
	}
	within(t, 30*time.Second, "the device moves up to the version its home runs", func() bool { return version(dev.linkCore) == "0.2.0" })
	if p, _ := devicePackage(t, dev.base, extra); !p.Enabled || p.Home == "" {
		t.Errorf("after the moves the device has %+v, want it on and managed on the home", p)
	}
}

func TestADeviceRefusesAConfigEditOfWhatItsHomeOwns(t *testing.T) {
	t.Parallel()
	index := bundledRegistry(t, map[string]string{})
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	bin := buildPluxyWithBundledDigest(t, hex.EncodeToString(sum[:]))

	home := startBundledCore(t, bin, index, nil)
	dev := startBundledCore(t, bin, index, nil)
	if r := home.cli(t, "settings", "set", "routing.max_attempts=3"); r.code != 0 {
		t.Fatalf("pluxy settings set on the home: %+v", r)
	}
	linkDevice(t, home.linkCore, dev.linkCore)
	homeName := dev.linkStatus(t).Home.Name
	within(t, 30*time.Second, "the device routes with its home's 3 attempts", func() bool {
		return dev.setting(t, "routing.max_attempts") == "3"
	})

	file, err := os.ReadFile(dev.path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(file, &doc); err != nil {
		t.Fatal(err)
	}
	doc["routing"] = map[string]any{"max_attempts": 9}
	content, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	code := manage(t, dev.base, "PUT", "/config", map[string]any{"content": string(content)}, &reply)
	t.Logf("PUT /config on the device changing routing.max_attempts to 9: HTTP %d, %s", code, reply.Error.Message)
	if code != http.StatusConflict || reply.Error.Code != "conflict" || !strings.Contains(reply.Error.Message, homeName) {
		t.Errorf("PUT /config on the device changing routing = %d %+v, want 409 conflict naming the home %q", code, reply.Error, homeName)
	}
	if got := dev.setting(t, "routing.max_attempts"); got != "3" {
		t.Errorf("routing.max_attempts on the device = %s after the refused write, want the home's 3", got)
	}
}
