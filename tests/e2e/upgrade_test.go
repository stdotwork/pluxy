package e2e

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/management"
)

var recordedValue = regexp.MustCompile(`@@(?:(id|sha|core):)?([a-z0-9-]+)@@`)

type recordedPair struct {
	t      *testing.T
	dir    string
	values map[string]string
}

func (p *recordedPair) value(name string) string {
	if v, ok := p.values[name]; ok {
		return v
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	p.values[name] = hex.EncodeToString(b)
	return p.values[name]
}

func (p *recordedPair) homeKeys() *configdoc.Redactor {
	keys, err := configdoc.LoadKeyID(filepath.Join(p.dir, "home", "state", "key-id.key"))
	if err != nil {
		p.t.Fatal(err)
	}
	return keys
}

func (p *recordedPair) fill(text string) string {
	return recordedValue.ReplaceAllStringFunc(text, func(m string) string {
		parts := recordedValue.FindStringSubmatch(m)
		switch parts[1] {
		case "id":
			return p.homeKeys().ID(p.value(parts[2]))
		case "sha":
			sum := sha256.Sum256([]byte(p.value(parts[2])))
			return hex.EncodeToString(sum[:])
		case "core":
			key, _ := hex.DecodeString(p.value(parts[2] + "-account-key"))
			h := hmac.New(sha256.New, key)
			h.Write([]byte("pluxy core id"))
			return hex.EncodeToString(h.Sum(nil)[:16])
		}
		return p.value(parts[2])
	})
}

func (p *recordedPair) restore(side string) {
	p.t.Helper()
	src := filepath.Join("testdata", "upgrade", side)
	dst := filepath.Join(p.dir, side)
	if err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		rel = strings.Replace(rel, "day.jsonl", p.value("day")+".jsonl", 1)
		rel = strings.Replace(rel, filepath.Join("packages", "settings"), filepath.Join("packages", ".settings"), 1)
		to := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		return os.WriteFile(to, []byte(p.fill(string(b))), 0o600)
	}); err != nil {
		p.t.Fatal(err)
	}
}

func (p *recordedPair) installed(side string, programs map[string]string) {
	p.t.Helper()
	for id, program := range programs {
		version := "0.1.0"
		if id == "pluxy/cache-keeper" {
			version = "0.2.0"
		}
		manifest := map[string]any{"manifest_version": 0, "id": id, "version": version, "protocol": []int{0}, "programs": map[string]string{platform: testenv.Exe("program")}}
		if id == "pluxy/quota-alerts" {
			manifest["manifest_version"], manifest["title"], manifest["summary"] = 2, "Quota alerts", "Tells you when a limit runs low."
			manifest["config"] = map[string]any{"version": 0, "schema": map[string]any{"type": "object", "properties": map[string]any{"low_percent": map[string]any{"type": "integer", "title": "Low"}}}}
		}
		dir := filepath.Join(p.dir, side, "packages", filepath.FromSlash(id), version)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			p.t.Fatal(err)
		}
		b, _ := json.Marshal(manifest)
		if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), b, 0o600); err != nil {
			p.t.Fatal(err)
		}
		if err := os.Link(filepath.Join(binDir, testenv.Exe(program)), filepath.Join(dir, testenv.Exe("program"))); err != nil {
			body, err := os.ReadFile(filepath.Join(binDir, testenv.Exe(program)))
			if err == nil {
				err = os.WriteFile(filepath.Join(dir, testenv.Exe("program")), body, 0o700)
			}
			if err != nil {
				p.t.Fatal(err)
			}
		}
		files, err := host.Fingerprint(filepath.Join(dir, "pluxy-extension.json"))
		if err != nil {
			p.t.Fatal(err)
		}
		p.values[strings.TrimPrefix(id, "pluxy/")+"-files"] = files
	}
}

func upgradeUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			if r.Header.Get("Anthropic-Version") != "" {
				_, _ = io.WriteString(w, `{"data":[{"type":"model","id":"claude-opus-5-5","display_name":"Opus","created_at":"2026-01-01T00:00:00Z"}],"has_more":false}`)
				return
			}
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"glm-5","object":"model"}]}`)
		case strings.HasSuffix(r.URL.Path, "/v1/messages"):
			_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":2}}`)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			_, _ = io.WriteString(w, `{"id":"c1","object":"chat.completion","created":1,"model":"glm-5","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (c *bundledCore) accountLines(t *testing.T) []string {
	t.Helper()
	var l struct{ Accounts []mgmt.Account }
	r := c.cli(t, "account", "list", "--json")
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &l) != nil {
		t.Fatalf("pluxy account list: %+v", r)
	}
	out := []string{}
	for _, a := range l.Accounts {
		line := a.ID + " " + a.Name + " " + a.Health.State
		if a.Source == "home" {
			line += " lent"
		}
		out = append(out, line)
	}
	slices.Sort(out)
	return out
}

func TestAHomeAndADeviceOfAnOlderPluxyKeepEverythingWhenUpdated(t *testing.T) {
	upstream := upgradeUpstream(t)
	p := &recordedPair{t: t, dir: t.TempDir(), values: map[string]string{
		"day": time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly), "expires": fmt.Sprint(time.Now().Add(8 * time.Hour).Unix()),
		"home": fmt.Sprintf("127.0.0.1:%d", freePort(t)), "device": fmt.Sprintf("127.0.0.1:%d", freePort(t)),
		"upstream": upstream.URL, "management": managementKeyHash, "dir": filepath.ToSlash(t.TempDir()),
	}}
	programs := map[string]string{
		"pluxy/claude": filepath.Join("claude", "pluxy-claude"), "pluxy/openai-compatible": "openai-compatible",
		"pluxy/quota-alerts": "testext", "pluxy/cache-keeper": "testext",
	}
	index := bundledRegistry(t, programs)
	start := func(side string) *bundledCore {
		c := &bundledCore{bin: filepath.Join(binDir, "pluxy"), index: index, path: filepath.Join(p.dir, side, "config.json")}
		p.installed(side, programs)
		p.restore(side)
		c.start(t)
		return c
	}
	home, device := start("home"), start("device")

	check := func(when string) {
		t.Helper()
		within(t, 20*time.Second, when+": the device is online", func() bool {
			return strings.Contains(home.cli(t, "device", "list").stdout, "online")
		})
		for name, c := range map[string]struct {
			core *bundledCore
			want []string
		}{
			"home":   {home, []string{"acc_464a11ad Spare key disabled", "acc_c38119cd Compat ok", "claude-alice Work Claude ok", "claude-bobby Bobby ok"}},
			"device": {device, []string{"acc_c38119cd Compat ok lent", "claude-alice Work Claude ok lent", "claude-bobby Bobby ok lent", "claude-danny danny@example.test ok"}},
		} {
			within(t, 20*time.Second, when+": the accounts of the "+name, func() bool { return slices.Equal(c.core.accountLines(t), c.want) })
		}
		for _, side := range []struct {
			name string
			core *bundledCore
			args []string
			want string
		}{
			{"home", home, []string{"settings", "get", "routing.strategy", "routing.max_wait_ms", "logs.to_file"}, `round-robin[\s\S]*12000[\s\S]*true`},
			{"home", home, []string{"chain", "list"}, `best[\s\S]*claude-opus-5-5`},
			{"device", device, []string{"chain", "list"}, `best[\s\S]*claude-opus-5-5`},
			{"home", home, []string{"key", "list"}, `Claude Code[\s\S]*Codex[\s\S]*OpenCode`},
			{"home", home, []string{"key", "quota", "list"}, p.homeKeys().ID(p.value("home-quota-1"))},
			{"home", home, []string{"key", "agent", "list"}, p.homeKeys().ID(p.value("home-agent-1"))},
			{"home", home, []string{"appearance"}, `mode +dark`},
			{"home", home, []string{"account", "show", "claude-bobby", "--json"}, `"priority": ?5,"weight": ?3,"max_concurrency": ?4`},
			{"home", home, []string{"ext", "list"}, `pluxy/cache-keeper .*disabled`},
			{"home", home, []string{"ext", "settings", "pluxy/quota-alerts"}, `low_percent[^\n]*15`},
		} {
			if r := side.core.cli(t, side.args...); r.code != 0 || !regexp.MustCompile(side.want).MatchString(r.stdout) {
				t.Errorf("%s: on the %s pluxy %s prints (exit %d)\n%s%s\nwant %s", when, side.name, strings.Join(side.args, " "), r.code, r.stdout, r.stderr, side.want)
			}
		}
	}
	requests := func(c *bundledCore) string {
		return strings.SplitN(c.cli(t, "usage", "--since", "72h").stdout, " ", 2)[0]
	}

	check("after the update")
	if h, d := requests(home), requests(device); h != "6" || d != "3" {
		t.Errorf("the usage history has %s requests on the home and %s on the device, want 6 and 3", h, d)
	}
	for side, c := range map[string]*bundledCore{"home": home, "device": device} {
		for _, model := range []string{"claude-opus-5-5", "cp/glm-5", "best"} {
			if code := chatWithBody(t, c.base, p.value(side+"-client-1"), `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`); code != http.StatusOK {
				t.Errorf("%s through the %s's own key: status %d", model, side, code)
			}
		}
	}
	if code := chatWithBody(t, device.base, p.value("home-client-3"), `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`); code != http.StatusOK {
		t.Errorf("the home's key on the device: status %d", code)
	}
	within(t, 20*time.Second, "your home has the device's new requests", func() bool { return requests(home) == "13" && requests(device) == "7" })

	home.stop()
	device.stop()
	device.start(t)
	home.start(t)
	check("after a restart")
	if h, d := requests(home), requests(device); h != "13" || d != "7" {
		t.Errorf("after a restart the usage history has %s and %s requests, want 13 and 7", h, d)
	}
}
