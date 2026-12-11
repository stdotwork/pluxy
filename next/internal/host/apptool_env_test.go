package host

import (
	"slices"
	"testing"
)

func TestAppToolEnvPassesTheFolderVariablesOfTheTools(t *testing.T) {
	tool := &AppTool{ID: "pluxy/codex-setup", Home: "/home/a"}
	t.Setenv("CODEX_HOME", "/elsewhere/codex")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "/not/passed")
	env := appToolEnv(tool, "/data")
	if !slices.Contains(env, "CODEX_HOME=/elsewhere/codex") {
		t.Errorf("env %v lacks CODEX_HOME", env)
	}
	for _, e := range env {
		if e == "CLAUDE_CONFIG_DIR=" || e == "XDG_CONFIG_HOME=/not/passed" {
			t.Errorf("env holds %q", e)
		}
	}
}
