package e2e

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

func listenerProvider(t *testing.T) map[string]any {
	t.Helper()
	dir := t.TempDir()
	if err := os.Link(filepath.Join(binDir, testenv.Exe("testext")), filepath.Join(dir, testenv.Exe("testext"))); err != nil {
		t.Fatal(err)
	}
	m, _ := json.Marshal(map[string]any{"manifest_version": 0, "id": "test/local", "version": "0.1.0", "protocol": []int{0},
		"programs": map[string]string{platform: testenv.Exe("testext")}})
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), m, 0o644); err != nil {
		t.Fatal(err)
	}
	return map[string]any{"manifest": filepath.Join(dir, "pluxy-extension.json"), "accounts": []any{map[string]any{
		"id": "quota-1", "models": []string{"fake-model"}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-e2e-listener-0001"}}}}
}

func mutedListener(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "muted")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prog, err := os.ReadFile(filepath.Join(binDir, "testlistener", testenv.Exe("testlistener")))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	b, _ := os.ReadFile(filepath.Join(binDir, "testlistener", "pluxy-extension.json"))
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m["id"], m["title"], m["permissions"] = "pluxy-test/muted", "Muted notifier", []string{protocol.PermQuotaRead}
	b, _ = json.Marshal(m)
	for name, f := range map[string]struct {
		body []byte
		mode os.FileMode
	}{"pluxy-extension.json": {b, 0o644}, testenv.Exe("testlistener"): {prog, 0o755}} {
		if err := os.WriteFile(filepath.Join(dir, name), f.body, f.mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestListenerPackageRaisesANotificationOnAQuotaReading(t *testing.T) {
	t.Parallel()
	cfg := eventsConfig(t)
	cfg["extension"] = listenerProvider(t)
	base, _, logs := runCoreArgs(t, cfg, noWatch...)
	env := []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	if res := runCLIInAgreeing(t, binDir, env, "ext", "install", "./testlistener"); res.code != 0 || !strings.Contains(res.stdout, "pluxy-test/notifier ") {
		t.Fatalf("installing the listener: %s", res)
	}
	if res := runCLIIn(t, binDir, env, "ext", "list"); !strings.Contains(res.stdout, "pluxy-test/notifier") || !strings.Contains(res.stdout, "active") {
		t.Fatalf("ext list: %s", res)
	}

	cmd := exec.Command(filepath.Join(binDir, "pluxy"), "events", "--type", "notification", "--json")
	cmd.Env, cmd.Dir = env, t.TempDir()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	readQuota := func() {
		t.Helper()
		var reply mgmt.QuotaReply
		if code := manage(t, base, http.MethodGet, "/accounts/quota-1/quota", nil, &reply); code != http.StatusOK || reply.Quota == nil {
			t.Fatalf("GET quota: %d %+v", code, reply)
		}
	}
	var ev mgmt.Event
	for attempt := 0; ev.Type == ""; attempt++ {
		if attempt == 20 {
			t.Fatal("pluxy events printed no notification after 20 quota readings")
		}
		readQuota()
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("pluxy events ended")
			}
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				t.Fatalf("pluxy events printed %q: %v", line, err)
			}
		case <-time.After(500 * time.Millisecond):
		}
	}
	var note mgmt.Notification
	if err := json.Unmarshal(ev.Data, &note); err != nil {
		t.Fatal(err)
	}
	want := mgmt.Notification{ID: note.ID, Package: "pluxy-test/notifier", PackageTitle: "Test notifier", Title: "Quota read for quota-1",
		Body: "five_hour 42% used\nweekly 7% used", Tone: protocol.ToneWarn, Account: "quota-1", At: note.At}
	if ev.Type != mgmt.EventNotification || note != want || !strings.HasPrefix(note.ID, "n-") || note.At.IsZero() {
		t.Fatalf("event %s %+v, want %+v", ev.Type, note, want)
	}

	res := runCLIIn(t, binDir, env, "notifications", "--json")
	var listed mgmt.NotificationsReply
	if err := json.Unmarshal([]byte(res.stdout), &listed); res.code != 0 || err != nil || len(listed.Notifications) == 0 {
		t.Fatalf("pluxy notifications --json: %s (%v)", res, err)
	}
	found := false
	for _, n := range listed.Notifications {
		found = found || (n.ID == note.ID && n.Title == note.Title && n.Package == note.Package && n.Account == note.Account && n.At.Equal(note.At))
	}
	if !found || listed.Notifications[0].ID < listed.Notifications[len(listed.Notifications)-1].ID {
		t.Fatalf("pluxy notifications lists %+v, want %s among them, newest first", listed.Notifications, note.ID)
	}
	if res := runCLIIn(t, binDir, env, "notifications"); res.code != 0 || !strings.Contains(res.stdout, "Test notifier  warn  Quota read for quota-1\nfive_hour 42% used\nweekly 7% used\n") {
		t.Fatalf("pluxy notifications: %s", res)
	}

	muted := mutedListener(t)
	if res := runCLIInAgreeing(t, filepath.Dir(muted), env, "ext", "install", "./muted"); res.code != 0 || !strings.Contains(res.stdout, "pluxy-test/muted ") {
		t.Fatalf("installing the muted listener: %s", res)
	}
	readQuota()
	logs.waitFor(t, `"code":"permission_denied","message":"pluxy-test/muted did not list the permission notify, which notify needs"`)
	res = runCLIIn(t, binDir, env, "notifications", "--json")
	var after mgmt.NotificationsReply
	if err := json.Unmarshal([]byte(res.stdout), &after); err != nil {
		t.Fatal(err)
	}
	for _, n := range after.Notifications {
		if n.Package != "pluxy-test/notifier" {
			t.Errorf("a notification from %s, which has no notify permission: %+v", n.Package, n)
		}
	}
}
