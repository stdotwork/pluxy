package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var startEnv []string

const testHomeRootEnv = "PLUXY_TEST_CLI_HOME_ROOT"

func TestMain(m *testing.M) {
	startEnv = os.Environ()
	root := os.Getenv(testHomeRootEnv)
	home, err := os.MkdirTemp(root, "pluxy-cli-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if root == "" {
		os.Setenv(testHomeRootEnv, home)
	}
	xdg := filepath.Join(home, ".xdg")
	for k, v := range map[string]string{
		"HOME":              home,
		"USERPROFILE":       home,
		"XDG_CONFIG_HOME":   filepath.Join(home, ".config"),
		"XDG_DATA_HOME":     filepath.Join(xdg, "data"),
		"XDG_STATE_HOME":    filepath.Join(xdg, "state"),
		"XDG_CACHE_HOME":    filepath.Join(xdg, "cache"),
		"CODEX_HOME":        filepath.Join(home, ".codex"),
		"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude"),
		"APPDATA":           filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA":      filepath.Join(home, "AppData", "Local"),
	} {
		os.Setenv(k, v)
	}
	os.Unsetenv("PLUXY_HOME")
	removeExtensionLeftovers = func() []string { return nil }
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

func TestInitPagesListen(t *testing.T) {
	for _, c := range []struct {
		env, want string
		bad       bool
	}{
		{"", "", false},
		{"0.0.0.0:8401", "0.0.0.0:8401", false},
		{"[::]:8401", "[::]:8401", false},
		{"8401", "", true},
		{"pages.example:8401", "", true},
		{"0.0.0.0:70000", "", true},
	} {
		got, err := initPagesListen(func(k string) string {
			if k == "PLUXY_INIT_PAGES_LISTEN" {
				return c.env
			}
			return ""
		})
		if c.bad {
			if err == nil || !strings.Contains(err.Error(), "PLUXY_INIT_PAGES_LISTEN") {
				t.Errorf("%q: err = %v", c.env, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%q: %q %v, want %q", c.env, got, err, c.want)
		}
	}
}

func TestInitListen(t *testing.T) {
	for _, c := range []struct {
		env, host string
		port      int
		bad       bool
	}{
		{"", "127.0.0.1", 18555, false},
		{"0.0.0.0:8400", "0.0.0.0", 8400, false},
		{"[::]:0", "::", 0, false},
		{"8400", "", 0, true},
		{"example.com:8400", "", 0, true},
		{"0.0.0.0:70000", "", 0, true},
	} {
		host, port, err := initListen(func(k string) string {
			switch k {
			case "PLUXY_INIT_LISTEN":
				return c.env
			case "PLUXY_INIT_PORT":
				return "18555"
			}
			return ""
		})
		if c.bad {
			if err == nil || !strings.Contains(err.Error(), "PLUXY_INIT_LISTEN") {
				t.Errorf("%q: err = %v", c.env, err)
			}
			continue
		}
		if err != nil || host != c.host || port != c.port {
			t.Errorf("%q: %q %d %v, want %q %d", c.env, host, port, err, c.host, c.port)
		}
	}
}
