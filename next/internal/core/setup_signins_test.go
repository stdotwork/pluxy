package core

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	"github.com/stdotwork/pluxy/next/management"
)

const claudeCodeSignedIn = `{"numStartups":3,"projects":{"/work/a":{"allowedTools":[],"history":[{"display":"oauthAccount"}]}},` +
	`"oauthAccount":{"accountUuid":"fake-uuid","emailAddress":"person@example.invalid"},"hasCompletedOnboarding":true}`

func TestScanSignInsOnMacSeesClaudeCodeSignedInWithoutItsFile(t *testing.T) {
	keychain := []management.SetupSignIn{{Provider: "pluxy/claude", From: "claude-code", Label: claudeCodeKeychain}}
	file := []management.SetupSignIn{{Provider: "pluxy/claude", From: "claude-code", Label: "Claude Code is signed in on this computer"}}
	for _, tc := range []struct {
		name  string
		goos  string
		files map[string]string
		want  []management.SetupSignIn
	}{
		{"signed in", "darwin", map[string]string{".claude.json": claudeCodeSignedIn}, keychain},
		{"signed in on linux", "linux", map[string]string{".claude.json": claudeCodeSignedIn}, nil},
		{"signed in on windows", "windows", map[string]string{".claude.json": claudeCodeSignedIn}, nil},
		{"signed out", "darwin", map[string]string{".claude.json": `{"numStartups":3,"hasCompletedOnboarding":true}`}, nil},
		{"account null", "darwin", map[string]string{".claude.json": `{"oauthAccount":null}`}, nil},
		{"account empty", "darwin", map[string]string{".claude.json": `{"oauthAccount":{}}`}, nil},
		{"account not an object", "darwin", map[string]string{".claude.json": `{"oauthAccount":"x"}`}, nil},
		{"not json", "darwin", map[string]string{".claude.json": `oauthAccount`}, nil},
		{"cut short", "darwin", map[string]string{".claude.json": claudeCodeSignedIn[:40]}, nil},
		{"no config", "darwin", nil, nil},
		{"the legacy config wins", "darwin", map[string]string{
			".claude/.config.json": claudeCodeSignedIn,
			".claude.json":         `{"numStartups":1}`,
		}, keychain},
		{"the legacy config signed out", "darwin", map[string]string{
			".claude/.config.json": `{"numStartups":1}`,
			".claude.json":         claudeCodeSignedIn,
		}, nil},
		{"the file Claude Code falls back to", "darwin", map[string]string{
			".claude/.credentials.json": "{}",
			".claude.json":              claudeCodeSignedIn,
		}, file},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			for name, content := range tc.files {
				writeTestFile(t, filepath.Join(home, filepath.FromSlash(name)), content)
			}
			got := scanSignInsOn(tc.goos, home)
			if len(got) != len(tc.want) || len(got) == 1 && got[0] != tc.want[0] {
				t.Errorf("scanSignInsOn(%s) = %+v, want %+v", tc.goos, got, tc.want)
			}
		})
	}
}

func TestScanSignInsOnMacFollowsALinkedClaudeConfig(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(t.TempDir(), "claude.json")
	writeTestFile(t, target, claudeCodeSignedIn)
	testenv.Symlink(t, target, filepath.Join(home, ".claude.json"))
	if got := scanSignInsOn("darwin", home); len(got) != 1 || got[0].Label != claudeCodeKeychain {
		t.Errorf("a linked ~/.claude.json = %+v, want Claude Code's sign-in", got)
	}
}

func TestClaudeCodeSignInNotMovableSaysWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		goos, from string
		want       []string
	}{
		{"darwin", "claude-code", []string{"macOS Keychain", "does not read", "pluxy account add pluxy/claude", "Accounts"}},
		{"linux", "claude-code", []string{"pluxy cannot take claude-code's sign-in yet"}},
		{"windows", "claude-code", []string{"pluxy cannot take claude-code's sign-in yet"}},
	} {
		var ee *editError
		if err := signInNotMovable(tc.goos, tc.from); !errors.As(err, &ee) || ee.status != http.StatusConflict || ee.code != "unsupported" {
			t.Errorf("signInNotMovable(%s, %s) = %v, want 409 unsupported", tc.goos, tc.from, err)
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(ee.msg, w) {
				t.Errorf("signInNotMovable(%s, %s) = %q, want it to say %q", tc.goos, tc.from, ee.msg, w)
			}
		}
		if tc.goos != "darwin" && strings.Contains(ee.msg, "Keychain") {
			t.Errorf("signInNotMovable(%s, %s) = %q names the Keychain off macOS", tc.goos, tc.from, ee.msg)
		}
	}
}
