package core

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestAConnectedToolWhoseSettingsAreEditedIsReportedAndPutRight(t *testing.T) {
	home := connectHome(t)
	c, h, _ := startAgentToolsEventsCore(t)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	writeTestFile(t, settings, "{}\n")
	if code, _, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	good, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	setupClientNamed(t, h, "claude-code")
	sub := c.Events().Subscribe([]string{management.EventClientChanged}, "")
	defer sub.Close()
	c.checkClientFiles(t.Context())
	noClientChanged(t, sub, "an unchanged file")

	for _, edit := range []struct{ text, state string }{
		{`{"env": {,}}`, stateRefused},
		{string(good), stateConfigured},
		{"{}\n", stateNotConfigured},
	} {
		writeTestFile(t, settings, edit.text)
		for deadline := time.Now().Add(2 * time.Minute); len(sub.Events()) == 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			c.checkClientFiles(t.Context())
		}
		if got := nextClientChanged(t, sub, edit.state); got.ID != "claude-code" || got.State != edit.state || !got.ConnectedByPluxy {
			t.Errorf("after an edit: %+v, want %s and still connected by pluxy", got, edit.state)
		}
	}
}

func TestAShownSettingsPathLeadsToItsFile(t *testing.T) {
	home := connectHome(t)
	local := filepath.Join(home, "AppData", "Local")
	for _, c := range []struct{ goos, file string }{
		{"linux", filepath.Join(home, ".claude", "settings.json")},
		{"windows", filepath.Join(home, ".claude")},
		{"windows", filepath.Join(local, "tool")},
	} {
		shown := homePathOn(c.goos, home, local, c.file)
		got, err := shownFile(shown)
		if err != nil || filepath.Clean(strings.ReplaceAll(got, `\`, string(filepath.Separator))) != c.file {
			t.Errorf("%s leads to %s, %v; want %s", shown, got, err, c.file)
		}
	}
}
