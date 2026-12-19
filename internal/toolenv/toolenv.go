package toolenv

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	ClaudeConfigDir   = "CLAUDE_CONFIG_DIR"
	CodexHome         = "CODEX_HOME"
	XDGConfigHome     = "XDG_CONFIG_HOME"
	PiCodingAgentDir  = "PI_CODING_AGENT_DIR"
	PiConfigDir       = "PI_CONFIG_DIR"
	OMPProfile        = "OMP_PROFILE"
	PiProfile         = "PI_PROFILE"
	HermesHome        = "HERMES_HOME"
	GrokHome          = "GROK_HOME"
	GeminiCLIHome     = "GEMINI_CLI_HOME"
	CrushGlobalConfig = "CRUSH_GLOBAL_CONFIG"
	T3CodeHome        = "T3CODE_HOME"
)

var Names = []string{
	ClaudeConfigDir, CodexHome, XDGConfigHome, PiCodingAgentDir, PiConfigDir,
	OMPProfile, PiProfile, HermesHome, GrokHome, GeminiCLIHome, CrushGlobalConfig, T3CodeHome,
}

type Env struct {
	set  map[string]string
	look func(string) (string, bool)
}

func New(set map[string]string) Env { return Env{set: set, look: os.LookupEnv} }

func With(set map[string]string, look func(string) (string, bool)) Env {
	return Env{set: set, look: look}
}

func (e Env) lookup(name string) (string, bool) {
	if v, ok := e.set[name]; ok {
		return v, true
	}
	if e.look == nil {
		return "", false
	}
	return e.look(name)
}

func (e Env) Get(name string) string {
	v, _ := e.lookup(name)
	return strings.TrimSpace(v)
}

func (e Env) Pairs() []string {
	var out []string
	for _, n := range Names {
		if _, defined := e.lookup(n); defined && (e.Get(n) != "" || n == OMPProfile) {
			out = append(out, n+"="+e.Get(n))
		}
	}
	return out
}

func Check(name, value string) error {
	if !slices.Contains(Names, name) {
		return fmt.Errorf("%s is not a variable a tool's folder can be moved by: %s", name, strings.Join(Names, ", "))
	}
	v := strings.TrimSpace(value)
	if v == "" {
		return fmt.Errorf("%s is empty: remove it to use core's own environment", name)
	}
	if strings.ContainsRune(v, 0) {
		return fmt.Errorf("%s holds a NUL byte, which no environment variable can hold", name)
	}
	switch name {
	case PiConfigDir:
		if !configDirName(v) {
			return fmt.Errorf("%s %s, not %q", name, configDirWhy, value)
		}
	case OMPProfile, PiProfile:
		if v != "default" && !profileName(v) {
			return fmt.Errorf("%s is a profile name of lowercase letters, digits, dots, underscores and dashes that is not a name Windows keeps for a device (such as nul), not %q", name, value)
		}
	case PiCodingAgentDir, HermesHome, T3CodeHome:
		if !filepath.IsAbs(v) && v != "~" && !strings.HasPrefix(v, "~/") {
			return fmt.Errorf("%s must be an absolute path (or start with ~/), not %q", name, value)
		}
	default:
		if !filepath.IsAbs(v) {
			return fmt.Errorf("%s must be an absolute path, not %q", name, value)
		}
	}
	return nil
}

type Moved struct {
	Var   string
	Value string
	Why   string
}

func (m *Moved) Error() string { return fmt.Sprintf("%s is %q: %s", m.Var, m.Value, m.Why) }

func absolute(e Env, name string) (string, error) {
	v := e.Get(name)
	if v == "" {
		return "", nil
	}
	if !filepath.IsAbs(v) {
		return "", &Moved{Var: name, Value: v, Why: "it must be an absolute path"}
	}
	return filepath.Clean(v), nil
}

func tilde(v, home string) string {
	if v == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(v, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return v
}

func agentDir(e Env, name, home string) (string, error) {
	v := tilde(e.Get(name), home)
	if v == "" {
		return "", nil
	}
	if !filepath.IsAbs(v) {
		return "", &Moved{Var: name, Value: e.Get(name), Why: "it must be an absolute path"}
	}
	return filepath.Clean(v), nil
}

func Folder(tool string, e Env, home, goos string) (string, error) {
	switch tool {
	case "claude-code":
		return orDefault(absolute(e, ClaudeConfigDir))(filepath.Join(home, ".claude"))
	case "codex":
		return orDefault(absolute(e, CodexHome))(filepath.Join(home, ".codex"))
	case "grok-build":
		return orDefault(absolute(e, GrokHome))(filepath.Join(home, ".grok"))
	case "gemini-cli":
		root, err := absolute(e, GeminiCLIHome)
		if err != nil {
			return "", err
		}
		if root == "" {
			root = home
		}
		return filepath.Join(root, ".gemini"), nil
	case "opencode", "kilo", "crush":
		if tool == "crush" {
			if dir, err := absolute(e, CrushGlobalConfig); err != nil || dir != "" {
				return dir, err
			}
		}
		xdg, err := absolute(e, XDGConfigHome)
		if err != nil {
			return "", err
		}
		if xdg == "" {
			xdg = filepath.Join(home, ".config")
		}
		return filepath.Join(xdg, map[string]string{"opencode": "opencode", "kilo": "kilo", "crush": "crush"}[tool]), nil
	case "pi":
		return orDefault(agentDir(e, PiCodingAgentDir, home))(filepath.Join(home, ".pi", "agent"))
	case "omp":
		return OMPAgent(e, home)
	case "hermes":
		return orDefault(agentDir(e, HermesHome, home))(HermesRoot(e, home, goos))
	}
	return "", fmt.Errorf("no folder is known for %q", tool)
}

func orDefault(v string, err error) func(string) (string, error) {
	return func(def string) (string, error) {
		if err != nil {
			return "", err
		}
		if v == "" {
			return def, nil
		}
		return v, nil
	}
}

func HermesRoot(e Env, home, goos string) string {
	if goos != "windows" {
		return filepath.Join(home, ".hermes")
	}
	local := e.Get("LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		local = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(local, "hermes")
}

func OMPAgent(e Env, home string) (string, error) {
	name, profile := OMPProfile, e.Get(OMPProfile)
	if _, defined := e.lookup(OMPProfile); !defined {
		name, profile = PiProfile, e.Get(PiProfile)
	}
	if profile != "" && profile != "default" {
		if !profileName(profile) {
			return "", &Moved{Var: name, Value: profile, Why: "a profile name starts with a lowercase letter or digit and has lowercase letters, digits, dots, underscores and dashes, at most 64 characters, does not end with a dot, and is not a name Windows keeps for a device"}
		}
		root, err := ompRoot(e, home)
		if err != nil {
			return "", err
		}
		return filepath.Join(root, "profiles", profile, "agent"), nil
	}
	if dir, err := agentDir(e, PiCodingAgentDir, home); err != nil || dir != "" {
		return dir, err
	}
	root, err := ompRoot(e, home)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "agent"), nil
}

func ompRoot(e Env, home string) (string, error) {
	dir := e.Get(PiConfigDir)
	if dir == "" {
		return filepath.Join(home, ".omp"), nil
	}
	if !configDirName(dir) {
		return "", &Moved{Var: PiConfigDir, Value: dir, Why: "it " + configDirWhy}
	}
	return filepath.Join(home, dir), nil
}

const configDirWhy = "is a folder name inside the home folder, such as .omp: no path, drive, character Windows refuses in a name, trailing dot or name Windows keeps for a device"

func configDirName(s string) bool {
	if s == "" || strings.HasSuffix(s, ".") || strings.ContainsAny(s, `/\:<>"|?*`) || windowsDevice(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file
func windowsDevice(s string) bool {
	base, _, _ := strings.Cut(s, ".")
	base = strings.Map(asciiUpper, strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if rest, ok := strings.CutPrefix(base, "COM"); ok {
		return isDeviceNumber(rest)
	}
	if rest, ok := strings.CutPrefix(base, "LPT"); ok {
		return isDeviceNumber(rest)
	}
	return false
}

func asciiUpper(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return r - 'a' + 'A'
	}
	return r
}

func isDeviceNumber(s string) bool {
	return len(s) == 1 && s[0] >= '1' && s[0] <= '9' || s == "¹" || s == "²" || s == "³"
}

func profileName(s string) bool {
	if s == "" || len(s) > 64 || strings.HasSuffix(s, ".") || windowsDevice(s) {
		return false
	}
	for i, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || i > 0 && (r == '.' || r == '_' || r == '-')
		if !ok {
			return false
		}
	}
	return true
}
