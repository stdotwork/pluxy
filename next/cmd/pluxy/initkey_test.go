package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/server"
)

func TestInitShowsTheManagementKeyOnlyOnATerminal(t *testing.T) {
	shownKey := regexp.MustCompile(`management key \(shown once[^:]*\): (\S+)`)
	for _, terminal := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "config.json")
		old := stdoutIsTerminal
		stdoutIsTerminal = func(io.Writer) bool { return terminal }
		var out, errOut bytes.Buffer
		code := initConfig([]string{"-port", "0", "-config", path}, &out, &errOut, noEnv)
		stdoutIsTerminal = old
		if code != exitOK {
			t.Fatalf("init (terminal %v): %d %q", terminal, code, errOut.String())
		}
		cfg, err := server.LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(path)
		if !server.IsKeyHash(cfg.ManagementKey) || !strings.Contains(string(b), cfg.ManagementKey) {
			t.Fatalf("init (terminal %v) wrote management key %q, want a bcrypt hash", terminal, cfg.ManagementKey)
		}
		m := shownKey.FindStringSubmatch(out.String())
		switch {
		case terminal && (m == nil || !server.KeyMatches(cfg.ManagementKey, m[1])):
			t.Errorf("init on a terminal did not show the key of the hash: %q", out.String())
		case !terminal && m != nil:
			t.Errorf("init to a pipe showed a key: %q", out.String())
		}
		mustContain(t, "init", out.String()+errOut.String(), "pluxy key rotate-management --show-key")
	}
}
