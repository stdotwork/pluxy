package host

import (
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/toolenv"
)

func TestAppToolEnvPassesTheFolderVariablesOfTheTools(t *testing.T) {
	tool := &AppTool{ID: "pluxy/codex-setup", Home: "/home/a"}
	t.Setenv("CODEX_HOME", "/elsewhere/codex")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "/elsewhere/xdg")
	t.Setenv("GROK_HOME", "/elsewhere/grok")
	t.Setenv("SSH_AUTH_SOCK", "/not/passed")
	env := appToolEnv(tool, "/data")
	for _, want := range []string{"CODEX_HOME=/elsewhere/codex", "XDG_CONFIG_HOME=/elsewhere/xdg", "GROK_HOME=/elsewhere/grok"} {
		if !slices.Contains(env, want) {
			t.Errorf("env %v lacks %s", env, want)
		}
	}
	for _, e := range env {
		if e == "CLAUDE_CONFIG_DIR=" || e == "SSH_AUTH_SOCK=/not/passed" {
			t.Errorf("env holds %q", e)
		}
	}
}

func TestAppToolEnvTakesTheFolderVariablesCoreChose(t *testing.T) {
	t.Setenv("CODEX_HOME", "/from/the/process")
	tool := &AppTool{ID: "pluxy/codex-setup", Home: "/home/a", Folders: toolenv.New(map[string]string{"CODEX_HOME": "/from/the/setting"}).Pairs()}
	env := appToolEnv(tool, "/data")
	if !slices.Contains(env, "CODEX_HOME=/from/the/setting") || slices.Contains(env, "CODEX_HOME=/from/the/process") {
		t.Errorf("env %v", env)
	}
}
