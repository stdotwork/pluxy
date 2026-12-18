package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecondCoreOnOneCredentialsFolderIsRefused(t *testing.T) {
	t.Parallel()
	c := newBrokenCredentialCore(t)
	base, stop := c.start()
	holder, err := os.ReadFile(filepath.Join(c.credDir, ".lock"))
	if err != nil {
		t.Fatal(err)
	}
	_, logs, _, err := c.tryStart()
	if err == nil {
		t.Fatal("a second core started on a credentials folder the first one holds")
	}
	want := c.credDir + " is in use by another pluxy core (process " + strings.TrimSpace(string(holder)) + ")"
	if !logs.contains(want) {
		logs.mu.Lock()
		t.Errorf("second core's log:\n%s\nwant a line with %q", strings.Join(logs.lines, "\n"), want)
		logs.mu.Unlock()
	}
	resp, err := http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("the first core answers %d after the second was refused, want 200", resp.StatusCode)
	}
	stop()
	_, stop = c.start()
	stop()
}
