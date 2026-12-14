package toolenv

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func lookup(vars map[string]string) func(string) (string, bool) {
	return func(n string) (string, bool) {
		v, ok := vars[n]
		return v, ok
	}
}

func TestFolderIsWhereEachToolReadsItsSettings(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "me")
	moved := filepath.Join(string(filepath.Separator), "srv", "moved")
	in := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }
	tests := []struct {
		name string
		tool string
		env  map[string]string
		set  map[string]string
		goos string
		want string
	}{
		{"claude default", "claude-code", nil, nil, "linux", in(".claude")},
		{"claude moved", "claude-code", map[string]string{ClaudeConfigDir: moved}, nil, "linux", moved},
		{"codex default", "codex", nil, nil, "linux", in(".codex")},
		{"codex moved", "codex", map[string]string{CodexHome: moved}, nil, "linux", moved},
		{"codex blanks are not a value", "codex", map[string]string{CodexHome: "  "}, nil, "linux", in(".codex")},
		{"codex moved by the setting", "codex", map[string]string{CodexHome: "/ignored"}, map[string]string{CodexHome: moved}, "linux", moved},
		{"grok default", "grok-build", nil, nil, "linux", in(".grok")},
		{"grok moved", "grok-build", map[string]string{GrokHome: moved}, nil, "windows", moved},
		{"opencode default", "opencode", nil, nil, "linux", in(".config", "opencode")},
		{"opencode default on windows", "opencode", nil, nil, "windows", in(".config", "opencode")},
		{"opencode xdg", "opencode", map[string]string{XDGConfigHome: moved}, nil, "linux", filepath.Join(moved, "opencode")},
		{"pi default", "pi", nil, nil, "linux", in(".pi", "agent")},
		{"pi moved", "pi", map[string]string{PiCodingAgentDir: moved}, nil, "linux", moved},
		{"pi expands the home folder", "pi", map[string]string{PiCodingAgentDir: "~/agents/pi"}, nil, "linux", in("agents", "pi")},
		{"omp default", "omp", nil, nil, "linux", in(".omp", "agent")},
		{"omp config dir", "omp", map[string]string{PiConfigDir: ".omp-work"}, nil, "linux", in(".omp-work", "agent")},
		{"omp agent dir", "omp", map[string]string{PiCodingAgentDir: moved}, nil, "linux", moved},
		{"omp profile", "omp", map[string]string{OMPProfile: "work"}, nil, "linux", in(".omp", "profiles", "work", "agent")},
		{"omp profile beats the agent dir", "omp", map[string]string{OMPProfile: "work", PiCodingAgentDir: moved}, nil, "linux", in(".omp", "profiles", "work", "agent")},
		{"omp legacy profile", "omp", map[string]string{PiProfile: "old"}, nil, "linux", in(".omp", "profiles", "old", "agent")},
		{"omp empty profile is the default one", "omp", map[string]string{OMPProfile: "", PiProfile: "old"}, nil, "linux", in(".omp", "agent")},
		{"omp default profile named", "omp", map[string]string{OMPProfile: "default"}, nil, "linux", in(".omp", "agent")},
		{"gemini default", "gemini-cli", nil, nil, "linux", in(".gemini")},
		{"gemini home moved", "gemini-cli", map[string]string{GeminiCLIHome: moved}, nil, "windows", filepath.Join(moved, ".gemini")},
		{"crush default", "crush", nil, nil, "linux", in(".config", "crush")},
		{"crush default on windows", "crush", nil, nil, "windows", in(".config", "crush")},
		{"crush xdg", "crush", map[string]string{XDGConfigHome: moved}, nil, "linux", filepath.Join(moved, "crush")},
		{"crush global config beats xdg", "crush", map[string]string{XDGConfigHome: "/x", CrushGlobalConfig: moved}, nil, "linux", moved},
		{"kilo default", "kilo", nil, nil, "linux", in(".config", "kilo")},
		{"kilo xdg", "kilo", map[string]string{XDGConfigHome: moved}, nil, "linux", filepath.Join(moved, "kilo")},
		{"hermes default", "hermes", nil, nil, "linux", in(".hermes")},
		{"hermes default on windows", "hermes", map[string]string{"LOCALAPPDATA": filepath.Join(home, "AppData", "Local")}, nil, "windows", in("AppData", "Local", "hermes")},
		{"hermes moved", "hermes", map[string]string{HermesHome: moved}, nil, "windows", moved},
		{"hermes expands the home folder", "hermes", map[string]string{HermesHome: "~/my-hermes"}, nil, "linux", in("my-hermes")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Folder(tc.tool, With(tc.set, lookup(tc.env)), home, tc.goos)
			if err != nil || got != tc.want {
				t.Errorf("Folder = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestFolderRefusesAValueNoToolWouldTakeAsItIs(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "me")
	for tool, env := range map[string]map[string]string{
		"claude-code": {ClaudeConfigDir: "rel"},
		"codex":       {CodexHome: "rel"},
		"opencode":    {XDGConfigHome: "rel"},
		"pi":          {PiCodingAgentDir: "rel"},
		"omp":         {PiCodingAgentDir: "rel"},
		"hermes":      {HermesHome: "rel"},
		"grok-build":  {GrokHome: "rel"},
		"gemini-cli":  {GeminiCLIHome: "rel"},
		"crush":       {CrushGlobalConfig: "rel"},
		"kilo":        {XDGConfigHome: "rel"},
	} {
		_, err := Folder(tool, With(nil, lookup(env)), home, "linux")
		var moved *Moved
		if !errors.As(err, &moved) || !strings.Contains(err.Error(), "absolute") {
			t.Errorf("%s with %v: %v", tool, env, err)
		}
	}
	if _, err := Folder("omp", With(nil, lookup(map[string]string{OMPProfile: "../x"})), home, "linux"); err == nil {
		t.Error("a profile name that is a path was taken")
	}
	if _, err := Folder("nothing", New(nil), home, "linux"); err == nil {
		t.Error("an unknown tool has a folder")
	}
}

func TestPairsAreWhatAnAddOnIsGiven(t *testing.T) {
	e := With(map[string]string{CodexHome: " /a "}, lookup(map[string]string{CodexHome: "/b", GrokHome: "/g", HermesHome: "", "SSH_AUTH_SOCK": "x", OMPProfile: ""}))
	got := strings.Join(e.Pairs(), ";")
	if got != "CODEX_HOME=/a;OMP_PROFILE=;GROK_HOME=/g" {
		t.Errorf("Pairs = %q", got)
	}
}

func TestCheckSaysWhyAValueIsRefused(t *testing.T) {
	for _, tc := range []struct{ name, value, want string }{
		{"PATH", "/bin", "not a variable"},
		{CodexHome, "", "is empty"},
		{CodexHome, "dir", "absolute"},
		{PiCodingAgentDir, "~/x", ""},
		{PiCodingAgentDir, "x", "absolute"},
		{PiConfigDir, ".omp-work", ""},
		{PiConfigDir, "/abs", "folder name"},
		{PiConfigDir, "..", "folder name"},
		{PiConfigDir, ".", "folder name"},
		{OMPProfile, "work", ""},
		{OMPProfile, "a/b", "profile name"},
		{HermesHome, "~/my-hermes", ""},
		{T3CodeHome, "~/.t3", ""},
	} {
		err := Check(tc.name, tc.value)
		if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Check(%s, %q) = %v, want %q", tc.name, tc.value, err, tc.want)
		}
	}
}
