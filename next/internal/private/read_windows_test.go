package private

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadsReachAFileDeeperThanThePathLimit(t *testing.T) {
	dir := t.TempDir()
	for len(dir) < 300 {
		dir = filepath.Join(dir, strings.Repeat("d", 40))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("deep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(path); err != nil || string(b) != "deep" {
		t.Fatalf("ReadFile = %q, %v", b, err)
	}
	f, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if got := longPath(`C:\short`); got != `C:\short` {
		t.Errorf("longPath of a short path = %q", got)
	}
	if got := longPath(path); !strings.HasPrefix(got, `\\?\`) {
		t.Errorf("longPath of a %d-character path = %q", len(path), got)
	}
}
