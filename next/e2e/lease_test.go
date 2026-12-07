package e2e

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
)

func TestLeasedSignInRenewsWithoutRequests(t *testing.T) {
	t.Setenv("PLUXY_TEST_LEASED_ACCOUNTS", "leased")
	const life = 5*time.Minute + 4*time.Second
	shortFirst := func(n int) time.Duration {
		if n == 1 {
			return life
		}
		return time.Hour
	}
	leasedSrv, idleSrv := oauthtest.New(t), oauthtest.New(t)
	leasedSrv.AccessTTL, idleSrv.AccessTTL = shortFirst, shortFirst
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
	loginStarted := time.Now()
	deviceLogin(t, base, leasedSrv, "leased")
	signedIn := time.Now()
	deviceLogin(t, base, idleSrv, "idle")

	select {
	case <-leasedSrv.RefreshStarted():
	case <-time.After(20 * time.Second):
		t.Fatal("the leased sign-in was not renewed")
	}
	renewed := time.Now()
	if renewed.Sub(loginStarted) < 2*time.Second || renewed.Sub(signedIn) > 10*time.Second {
		t.Errorf("renewed %s after the login started and %s after it finished; its token lasts %s and is due 5 minutes before it expires, so about 4s after it was issued",
			renewed.Sub(loginStarted), renewed.Sub(signedIn), life)
	}
	if all := logs.waitFor(t, "renewing its leased credential in the background"); !strings.Contains(all, `"leased"`) {
		t.Errorf("the renewal's log line does not name the account:\n%s", all)
	}
	if n := idleSrv.RefreshCalls(); n != 0 {
		t.Errorf("account not leased: refresh calls = %d, want 0 with no requests", n)
	}
	time.Sleep(3 * time.Second)
	if n := leasedSrv.RefreshCalls(); n != 1 {
		t.Errorf("leased account: refresh calls = %d, want 1", n)
	}
	if n := len(leasedSrv.ChatTokens()) + len(idleSrv.ChatTokens()); n != 0 {
		t.Errorf("%d chat requests reached the upstreams, want none", n)
	}
}
