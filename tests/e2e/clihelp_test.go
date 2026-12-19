package e2e

import (
	"strings"
	"testing"
)

func TestTopLevelHelpFlagsListTheCommandsAndWhereToStart(t *testing.T) {
	t.Parallel()
	for _, flag := range []string{"--help", "-h", "-help"} {
		r := runCLI(t, nil, flag)
		if r.code != 0 || !strings.Contains(r.stdout, "start here:\n  pluxy setup ") || !strings.Contains(r.stdout, "pluxy setup --yes --json") ||
			!strings.Contains(r.stdout, "  account add <provider>") {
			t.Errorf("pluxy %s: %s", flag, r)
		}
	}
	r := runCLI(t, nil, "serve", "-h")
	if r.code != 0 || !strings.Contains(r.stdout, "-safe-mode") || !strings.Contains(r.stdout, "examples:\n  pluxy serve") || strings.Contains(r.stdout, "start here:") {
		t.Errorf("pluxy serve -h: %s", r)
	}
}
