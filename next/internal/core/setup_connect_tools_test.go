package core

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

type connectCase struct {
	tool     string
	crate    string
	files    []string
	original map[string]string
}

var connectCases = []connectCase{
	{tool: "opencode", crate: "opencode", files: []string{".config/opencode/opencode.jsonc"},
		original: map[string]string{".config/opencode/opencode.jsonc": "{\n  // mine\n  \"theme\": \"tokyonight\"\n}\n"}},
	{tool: "pi", crate: "pi-setup", files: []string{".pi/agent/cliproxyapi.json", ".pi/agent/settings.json", ".pi/agent/cliproxyapi-models.json"},
		original: map[string]string{".pi/agent/settings.json": "{\n  \"theme\": \"dark\"\n}\n"}},
	{tool: "omp", crate: "omp-setup", files: []string{".omp/agent/models.yml", ".omp/agent/config.yml"},
		original: map[string]string{".omp/agent/config.yml": "theme: dark\n"}},
	{tool: "hermes", crate: "hermes-setup", files: []string{".hermes/config.yaml"},
		original: map[string]string{".hermes/config.yaml": "display:\n  skin: ares\n"}},
	{tool: "grok-build", crate: "grok-setup", files: []string{".grok/config.toml"},
		original: map[string]string{".grok/config.toml": "[ui]\ntheme = \"dark\"\n"}},
	{tool: "claude-desktop", crate: "claude-desktop", files: []string{".config/Claude-3p/claude_desktop_config.json", ".config/Claude-3p/configLibrary/00000000-0000-4000-8000-000000831700.json", ".config/Claude-3p/configLibrary/_meta.json"},
		original: map[string]string{".config/Claude-3p/claude_desktop_config.json": "{\n  \"theme\": \"dark\"\n}\n"}},
}

func readAll(t *testing.T, home string, rels []string) string {
	t.Helper()
	var all strings.Builder
	for _, rel := range rels {
		b, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel)))
		if err == nil {
			all.Write(b)
		}
	}
	return all.String()
}

func TestToolConnectInputStartsOnItsOwnProvidersModel(t *testing.T) {
	served := []route.ServedModel{
		{Model: protocol.Model{ID: "claude-opus-5-5"}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "claude-sonnet-5-5"}, Extension: "pluxy/claude"},
		{Model: protocol.Model{ID: "fake-gpt-1"}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "grok-4.6"}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "grok-code-fast-2"}, Extension: "pluxy/xai"},
	}
	preview := toolPreview{Config: json.RawMessage(`{"state":"not-configured"}`), Settings: json.RawMessage(`{"state":"not-configured"}`)}
	c := &Core{}
	for id, want := range map[string]string{
		"grok-build":     "grok-code-fast-2",
		"claude-desktop": "claude-sonnet-5-5",
		"opencode":       "claude-opus-5-5",
		"pi":             "claude-opus-5-5",
		"omp":            "claude-opus-5-5",
		"hermes":         "claude-opus-5-5",
	} {
		t.Run(id, func(t *testing.T) {
			_, chosen, err := c.toolConnectInput(id, "", preview, served)
			if err != nil || chosen != want {
				t.Errorf("%s starts on %q (%v), want %q", id, chosen, err, want)
			}
		})
	}
}

func TestConnectDisconnectEveryTool(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("these are the files of the tools on Linux")
	}
	for _, tc := range connectCases {
		t.Run(tc.tool+"/fresh", func(t *testing.T) {
			home := connectHome(t)
			h, _ := startManagementCore(t, servingCore)
			installClientTools(t, h, tc.crate)

			code, reply, body := connectCall(t, h, "connect", tc.tool)
			if code != http.StatusOK {
				t.Fatalf("connect = %d %s", code, body)
			}
			if !reply.KeyMade || reply.Model == "" || reply.Client.State != stateConfigured || !reply.Client.ConnectedByPluxy || !reply.Client.CanConnect {
				t.Errorf("connect reply = %+v", reply)
			}
			written := readAll(t, home, tc.files)
			if !strings.Contains(written, reply.Model) || !strings.Contains(written, "sk-") || strings.Contains(body, "sk-") {
				t.Errorf("the model %q or a key is not in the files, or the reply shows a key:\n%s\n%s", reply.Model, written, body)
			}
			for _, f := range reply.Files {
				if f.Change != management.ClientFileCreated && f.Change != management.ClientFileUnchanged {
					t.Errorf("file %+v of a fresh connect", f)
				}
			}
			if code, again, body := connectCall(t, h, "connect", tc.tool); code != http.StatusOK || again.KeyMade || !slices.ContainsFunc(again.Files, func(f management.ClientConnectionFile) bool { return f.Change == management.ClientFileUnchanged }) {
				t.Errorf("connect again = %d %+v %s", code, again, body)
			}
			code, off, body := connectCall(t, h, "disconnect", tc.tool)
			if code != http.StatusOK || !off.KeyRemoved || off.Client.ConnectedByPluxy || off.Client.State != stateNotConfigured {
				t.Errorf("disconnect = %d %+v %s", code, off, body)
			}
			if left := readAll(t, home, tc.files); left != "" {
				t.Errorf("files left after disconnect:\n%s", left)
			}
		})
		t.Run(tc.tool+"/existing", func(t *testing.T) {
			home := connectHome(t)
			h, _ := startManagementCore(t, servingCore)
			installClientTools(t, h, tc.crate)
			for rel, content := range tc.original {
				writeTestFile(t, filepath.Join(home, filepath.FromSlash(rel)), content)
			}
			if code, _, body := connectCall(t, h, "connect", tc.tool); code != http.StatusOK {
				t.Fatalf("connect = %d %s", code, body)
			}
			for rel, content := range tc.original {
				if now, _ := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel))); string(now) == content {
					t.Errorf("%s is unchanged after connect", rel)
				}
			}
			if code, _, body := connectCall(t, h, "disconnect", tc.tool); code != http.StatusOK {
				t.Fatalf("disconnect = %d %s", code, body)
			}
			for rel, content := range tc.original {
				if now, _ := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel))); string(now) != content {
					t.Errorf("%s after disconnect = %q, want %q", rel, now, content)
				}
			}
		})
	}
}

func TestConnectWithNoServedModelTouchesNothing(t *testing.T) {
	home := connectHome(t)
	h, cfgPath := startManagementCore(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	installClientTools(t, h, "opencode", "claude-desktop")
	for _, tool := range []string{"opencode", "claude-desktop"} {
		rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tool+"/connect", "")
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "add an account") {
			t.Errorf("connect %s with no served model = %d %s, want a refusal asking for an account", tool, rec.Code, rec.Body)
		}
	}
	if keys := clientKeys(t, h); len(keys) != 1 {
		t.Errorf("client keys after refused connects = %+v, want the one there was", keys)
	}
	for _, rel := range []string{".config/opencode", ".config/Claude-3p"} {
		if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Errorf("%s was made by a refused connect: %v", rel, err)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(filepath.Dir(cfgPath), "state", "tools")); err == nil && len(entries) > 0 {
		t.Errorf("records after refused connects: %v", entries)
	}
}

func TestConnectOpenCodeKeepsItsModelsAndTakesTheOneAsked(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h, "opencode")
	file := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
	writeTestFile(t, file, `{"provider":{"pluxy":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":"http://elsewhere/v1","apiKey":"old"},"models":{"mine":{"name":"My model"}}}}}`)
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/opencode/connect", `{"model":"gpt-6.1-sol"}`)
	var reply management.ClientConnection
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || reply.Model != "gpt-6.1-sol" {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	b, _ := os.ReadFile(file)
	for _, want := range []string{`"mine"`, `"My model"`, `"gpt-6.1-sol"`, `"claude-sonnet-5-5"`, `"model": "pluxy/gpt-6.1-sol"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config lacks %s:\n%s", want, b)
		}
	}
}

func TestConnectClaudeDesktopTakesOnlyClaudeModels(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h, "claude-desktop")
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-desktop/connect", "")
	var reply management.ClientConnection
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || reply.Model != "claude-sonnet-5-5" {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	b := readAll(t, home, []string{".config/Claude-3p/configLibrary/00000000-0000-4000-8000-000000831700.json"})
	if !strings.Contains(b, "claude-sonnet-5-5") || strings.Contains(b, "gpt-") {
		t.Errorf("the gateway profile lists models other than the served Claude ones:\n%s", b)
	}
}

func TestDisconnectRemovesTheAddOnConnectInstalledAndKeepsOneYouInstalled(t *testing.T) {
	connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	for _, tool := range []string{"claude-code", "codex"} {
		if code, _, body := connectCall(t, h, "connect", tool); code != http.StatusOK {
			t.Fatalf("connect %s = %d %s", tool, code, body)
		}
		if code, _, body := connectCall(t, h, "disconnect", tool); code != http.StatusOK {
			t.Fatalf("disconnect %s = %d %s", tool, code, body)
		}
	}
	rec := manageCall(t, h, http.MethodGet, "/packages", "")
	for _, id := range []string{"pluxy/claude-code", "pluxy/codex-setup"} {
		if !strings.Contains(rec.Body.String(), id) {
			t.Errorf("%s, installed by hand, is gone after disconnect: %s", id, rec.Body)
		}
	}
}
