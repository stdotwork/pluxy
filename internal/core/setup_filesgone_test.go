package core

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func removeFromHome(t *testing.T, home, rel string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(home, filepath.FromSlash(rel))); err != nil {
		t.Fatal(err)
	}
}

func TestAToolWhoseFilesAreGoneDisconnectsAndConnectsAfresh(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("these are the files of the tools on Linux")
	}
	for _, tc := range []struct{ name, tool, crate, file, original, removed string }{
		{"claude-code", "claude-code", "", ".claude/settings.json", "{\n  \"theme\": \"dark\"\n}\n", ".claude"},
		{"codex", "codex", "", ".codex/config.toml", "model = \"gpt-5.5\"\n", ".codex"},
		{"opencode", "opencode", "opencode", ".config/opencode/opencode.json", "{\n  \"theme\": \"dark\"\n}\n", ".config/opencode"},
		{"opencode, the file alone", "opencode", "opencode", ".config/opencode/opencode.json", "{\n  \"theme\": \"dark\"\n}\n", ".config/opencode/opencode.json"},
		{"pi", "pi", "pi-setup", ".pi/agent/settings.json", "{\n  \"theme\": \"dark\"\n}\n", ".pi"},
		{"omp", "omp", "omp-setup", ".omp/agent/config.yaml", "theme: dark\n", ".omp"},
		{"hermes", "hermes", "hermes-setup", ".hermes/config.yaml", "display:\n  skin: ares\n", ".hermes"},
		{"grok-build", "grok-build", "grok-setup", ".grok/config.toml", "[ui]\ntheme = \"dark\"\n", ".grok"},
		{"gemini-cli", "gemini-cli", "gemini-setup", ".gemini/settings.json", "{\n  \"ui\": {\"theme\": \"Dracula\"}\n}\n", ".gemini"},
		{"aider", "aider", "aider-setup", ".aider.conf.yml", "dark-mode: true\n", ".aider.conf.yml"},
		{"crush", "crush", "crush-setup", ".config/crush/crush.json", "{\n  \"options\": {\n    \"debug\": true\n  }\n}\n", ".config/crush"},
		{"kilo", "kilo", "kilo-setup", ".config/kilo/kilo.json", "{\n  \"theme\": \"dark\"\n}\n", ".config/kilo"},
		{"claude-desktop", "claude-desktop", "claude-desktop", ".config/Claude-3p/claude_desktop_config.json", "{\n  \"theme\": \"dark\"\n}\n", ".config/Claude-3p"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := connectHome(t)
			h, cfgPath := startAgentToolsCore(t, servingCore)
			var crates []string
			if tc.crate != "" {
				crates = []string{tc.crate}
			}
			installClientTools(t, h, crates...)
			record := filepath.Join(filepath.Dir(cfgPath), "state", "tools", tc.tool+".json")
			connect := func(when string) {
				t.Helper()
				if code, reply, body := connectCall(t, h, "connect", tc.tool); code != http.StatusOK || reply.AgentToolsProblem != "" || !reply.Client.ConnectedByPluxy {
					t.Fatalf("connect %s = %d %s", when, code, body)
				}
			}
			disconnect := func(when string) {
				t.Helper()
				code, off, body := connectCall(t, h, "disconnect", tc.tool)
				if code != http.StatusOK || !off.KeyRemoved || off.Client.ConnectedByPluxy || off.Client.AgentTools == management.AgentToolsOn {
					t.Fatalf("disconnect %s = %d %s", when, code, body)
				}
				if _, err := os.Stat(record); !os.IsNotExist(err) {
					t.Fatalf("the record is still there after the disconnect %s: %v", when, err)
				}
				if keys := clientKeys(t, h); len(keys) != 1 {
					t.Fatalf("client keys after the disconnect %s = %+v, want the first one alone", when, keys)
				}
			}

			writeTestFile(t, filepath.Join(home, filepath.FromSlash(tc.file)), tc.original)
			connect("at first")
			removeFromHome(t, home, tc.removed)
			disconnect("with the files gone")
			if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(tc.removed))); !os.IsNotExist(err) {
				t.Errorf("%s is back after the disconnect: %v", tc.removed, err)
			}
			connect("afresh")
			removeFromHome(t, home, tc.removed)
			connect("over files that are gone")
			disconnect("after that")
		})
	}
}

func TestDisconnectClearsTheFilesThatAreLeftWhenOthersAreGone(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("these are the files of the tools on Linux")
	}
	for _, tc := range []struct {
		tool, crate, removed, left, original string
		folderVars                           map[string]string
	}{
		{"claude-code", "", ".claude", ".claude.json", "{\n    \"numStartups\": 3,\n\n    \"numbers\": [1,  2]\n}\n", map[string]string{"CLAUDE_CONFIG_DIR": ""}},
		{"gemini-cli", "gemini-setup", ".gemini/policies", ".gemini/settings.json", "{\n    // mine\n    \"ui\": {\"theme\":   \"Dracula\"}\n}\n", nil},
		{"claude-desktop", "claude-desktop", ".config/Claude-3p/configLibrary", ".config/Claude-3p/claude_desktop_config.json", "{\n    \"theme\": \"dark\",\n\n    \"numbers\": [1,  2]\n}\n", nil},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			home := connectHome(t)
			for name, folder := range tc.folderVars {
				t.Setenv(name, folder)
			}
			h, _ := startAgentToolsCore(t, servingCore)
			var crates []string
			if tc.crate != "" {
				crates = []string{tc.crate}
			}
			installClientTools(t, h, crates...)
			left := filepath.Join(home, filepath.FromSlash(tc.left))
			writeTestFile(t, left, tc.original)
			if code, reply, body := connectCall(t, h, "connect", tc.tool); code != http.StatusOK || reply.AgentToolsProblem != "" {
				t.Fatalf("connect = %d %s", code, body)
			}
			if got := readFileOr(left); got == tc.original {
				t.Fatalf("connect left %s as it was", tc.left)
			}
			removeFromHome(t, home, tc.removed)
			if code, off, body := connectCall(t, h, "disconnect", tc.tool); code != http.StatusOK || !off.KeyRemoved {
				t.Fatalf("disconnect = %d %s", code, body)
			}
			if got := readFileOr(left); got != tc.original {
				t.Errorf("%s after disconnect = %q, want it as it was: %q", tc.left, got, tc.original)
			}
			if inside, _ := os.ReadDir(filepath.Join(home, filepath.FromSlash(tc.removed))); len(inside) > 0 {
				t.Errorf("%s holds %v after the disconnect", tc.removed, inside)
			}
		})
	}
}

func TestDisconnectDoesNotCallAConnectionGoneWhenItsFileWasRenamed(t *testing.T) {
	home := connectHome(t)
	h, _ := startAgentToolsCore(t, servingCore)
	installClientTools(t, h, "opencode")
	folder := filepath.Join(home, ".config", "opencode")
	writeTestFile(t, filepath.Join(folder, "opencode.json"), "{\n  \"theme\": \"dark\"\n}\n")
	if code, _, body := connectCall(t, h, "connect", "opencode"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	if err := os.Rename(filepath.Join(folder, "opencode.json"), filepath.Join(folder, "opencode.jsonc")); err != nil {
		t.Fatal(err)
	}
	if code, _, body := connectCall(t, h, "disconnect", "opencode"); code != http.StatusConflict || !strings.Contains(body, "opencode.jsonc by hand") {
		t.Errorf("disconnect = %d %s, want 409 naming the file that still points at pluxy", code, body)
	}
}
