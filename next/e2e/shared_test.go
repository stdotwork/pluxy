package e2e

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
)

func TestAHomeRenewsItsSignInsWithoutRequestsOnceADeviceLinks(t *testing.T) {
	const life = 5*time.Minute + 4*time.Second
	srv := oauthtest.New(t)
	srv.AccessTTL = func(n int) time.Duration {
		if n == 1 {
			return life
		}
		return time.Hour
	}
	base, logs := runCoreLogged(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	home := linkCore{base: base, env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	deviceLogin(t, base, srv, "work")

	time.Sleep(6 * time.Second)
	if n := srv.RefreshCalls(); n != 0 {
		t.Fatalf("refresh calls = %d with no device linked and no requests, want 0", n)
	}

	linkDevice(t, home, startLinkCore(t))
	linked := time.Now()
	select {
	case <-srv.RefreshStarted():
	case <-time.After(20 * time.Second):
		t.Fatal("the sign-in was not renewed after a device linked")
	}
	if d := time.Since(linked); d > 10*time.Second {
		t.Errorf("renewed %s after the device linked; its token was already inside the renewal window", d)
	}
	if all := logs.waitFor(t, "renewing the sign-in it shares with devices in the background"); !strings.Contains(all, `"work"`) {
		t.Errorf("the renewal's log line does not name the account:\n%s", all)
	}
	time.Sleep(3 * time.Second)
	if n := srv.RefreshCalls(); n != 1 {
		t.Errorf("refresh calls = %d, want 1: the renewed token lasts an hour", n)
	}
	if n := len(srv.ChatTokens()); n != 0 {
		t.Errorf("%d chat requests reached the upstream, want none", n)
	}
}
