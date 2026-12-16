package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
)

func oauthLinkCore(t *testing.T) linkCore {
	t.Helper()
	base, path, _ := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	return linkCore{base: base, state: filepath.Join(filepath.Dir(path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
}

func (c linkCore) sources(t *testing.T) map[string]string {
	t.Helper()
	var list accountList
	if code := manage(t, c.base, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK {
		t.Fatalf("GET /accounts: %d", code)
	}
	sources := map[string]string{}
	for _, a := range list.Accounts {
		sources[a.ID] = a.Source
	}
	return sources
}

func TestADeviceUsesItsHomesSignIn(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	refreshed := srv.RefreshCalls()

	linkDevice(t, home, dev)
	within(t, 10*time.Second, "the device lists the home's account", func() bool {
		return dev.sources(t)["work"] == "home"
	})
	within(t, 5*time.Second, "the home reports the account as lent", func() bool {
		accounts := home.devices(t).Accounts
		return len(accounts) == 1 && accounts[0].ID == "work" && accounts[0].Lent
	})

	if status := plainChat(t, home); status != http.StatusOK {
		t.Fatalf("a chat request to the home: status %d", status)
	}
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat request to the device: status %d", status)
	}
	tokens := srv.ChatTokens()
	if len(tokens) != 2 || tokens[0] == "" || tokens[0] != tokens[1] {
		t.Errorf("the upstream saw tokens %q, want the device to send the one the home used", tokens)
	}
	if n := srv.RefreshCalls(); n != refreshed {
		t.Errorf("refresh calls = %d, want %d: the device must not refresh a lent sign-in", n, refreshed)
	}

	name := home.devices(t).Devices[0].Name
	if r := home.cli(t, "devices", "remove", name); r.code != 0 {
		t.Fatalf("pluxy devices remove: %+v", r)
	}
	within(t, 10*time.Second, "the device drops the home's account", func() bool {
		_, listed := dev.sources(t)["work"]
		return !listed
	})
	if status := plainChat(t, dev); status == http.StatusOK {
		t.Error("the device still answers a chat request after it was removed from its home")
	}
}

func plainChat(t *testing.T, c linkCore) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp := post(t, ctx, c.base, clientKey, plainBody)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

type stoppableHome struct {
	linkCore
	path string
	stop func()
}

func startStoppableHome(t *testing.T) *stoppableHome {
	t.Helper()
	dir := t.TempDir()
	cfg, err := json.Marshal(map[string]any{
		"listen":          fmt.Sprintf("127.0.0.1:%d", freePort(t)),
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &stoppableHome{path: filepath.Join(dir, "config.json")}
	if err := os.WriteFile(h.path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	h.start(t)
	return h
}

func (h *stoppableHome) start(t *testing.T) {
	t.Helper()
	base, _, stop, err := startCoreStoppable(t, filepath.Join(binDir, "pluxy"), "-config", h.path)
	if err != nil {
		t.Fatal(err)
	}
	h.linkCore = linkCore{base: base, state: filepath.Join(filepath.Dir(h.path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	h.stop = stop
}

func lastChatToken(t *testing.T, srv *oauthtest.Server) string {
	t.Helper()
	tokens := srv.ChatTokens()
	if len(tokens) == 0 {
		t.Fatal("the upstream saw no chat request")
	}
	return tokens[len(tokens)-1]
}

func TestADeviceAsksItsHomeOnA401AndWaitsWhileItIsAway(t *testing.T) {
	t.Parallel()
	const shortLife = 150 * time.Second
	srv := oauthtest.New(t)
	var life atomic.Int64
	life.Store(int64(time.Hour))
	srv.AccessTTL = func(int) time.Duration { return time.Duration(life.Load()) }
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	linkDevice(t, home.linkCore, dev)
	within(t, 10*time.Second, "the device lists the home's account", func() bool {
		return dev.sources(t)["work"] == "home"
	})

	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat request to the device: status %d", status)
	}
	lent := lastChatToken(t, srv)
	srv.RevokeAccess(lent)
	refreshed, requests := srv.RefreshCalls(), len(srv.ChatTokens())
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat request to the device after the provider revoked the lent token: status %d, want the device to ask its home and retry", status)
	}
	tokens := srv.ChatTokens()
	if len(tokens) != requests+2 || tokens[requests] != lent || tokens[requests+1] == lent || tokens[requests+1] == "" {
		t.Errorf("the upstream saw tokens %q after the revoke, want the revoked one refused and then a new one", tokens[requests:])
	}
	if n := srv.RefreshCalls(); n <= refreshed {
		t.Errorf("refresh calls = %d, want more than %d: the home must renew the sign-in the device was refused", n, refreshed)
	}
	if h := accountHealth(t, dev.base, "work"); h.State != "ok" || h.Until != nil || h.Failures != nil {
		t.Errorf("the device's account after the refused token = %+v, want ok with no failures", h)
	}

	life.Store(int64(shortLife))
	before := lastChatToken(t, srv)
	if code := manage(t, home.base, http.MethodPost, "/accounts/work/refresh", nil, nil); code != http.StatusOK {
		t.Fatalf("POST /accounts/work/refresh on the home: %d", code)
	}
	within(t, 20*time.Second, "the device serves a chat request on the short lease", func() bool {
		return plainChat(t, dev) == http.StatusOK && lastChatToken(t, srv) != before
	})
	release := srv.BlockRefresh()
	t.Cleanup(release)
	home.stop()

	within(t, 90*time.Second, "the device holds the account as waiting_for_home once its lease runs out", func() bool {
		h := accountHealth(t, dev.base, "work")
		if h.State == "cooling" || h.State == "needs_login" || h.State == "banned" {
			t.Fatalf("the device's account while its home is away = %+v, want it waiting for the home", h)
		}
		return h.State == "waiting_for_home"
	})
	if h := accountHealth(t, dev.base, "work"); h.Action != "check_home" || h.Until != nil {
		t.Errorf("the waiting account = %+v, want the fix check_home and no cooldown", h)
	}
	requests = len(srv.ChatTokens())
	within(t, 15*time.Second, "the router leaves the account out as waiting_for_home", func() bool {
		status, refusal := plainChatExplained(t, dev)
		if status == http.StatusOK {
			t.Fatal("the device answered a chat request on a lease that ran out while its home is away")
		}
		p := refusal.Error.Pluxy
		return p != nil && len(p.LeftOut) == 1 && p.LeftOut[0].State == "waiting_for_home"
	})
	if n := len(srv.ChatTokens()); n != requests {
		t.Errorf("the upstream saw %d more chat requests while the device waited for its home, want none", n-requests)
	}
	wantWaitingForHomeReply(t, dev)

	life.Store(int64(time.Hour))
	release()
	home.start(t)
	within(t, 75*time.Second, "the device's account is back in service once the home is back", func() bool {
		return accountHealth(t, dev.base, "work").State == "ok"
	})
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat request to the device after its home came back: status %d", status)
	}
}

func plainChatExplained(t *testing.T, c linkCore) (int, explainBody) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp := post(t, ctx, c.base, clientKey, plainBody)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var b explainBody
	_ = json.Unmarshal(raw, &b)
	return resp.StatusCode, b
}

type leaseChatReply struct {
	status int
	retry  string
	body   struct {
		Error struct {
			Code, Type, Message string
		} `json:"error"`
	}
}

func leaseChatReplyOf(t *testing.T, c linkCore) leaseChatReply {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp := post(t, ctx, c.base, clientKey, plainBody)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	r := leaseChatReply{status: resp.StatusCode, retry: resp.Header.Get("Retry-After")}
	_ = json.Unmarshal(raw, &r.body)
	return r
}

func wantWaitingForHomeReply(t *testing.T, c linkCore) {
	t.Helper()
	r := leaseChatReplyOf(t, c)
	if r.status != http.StatusServiceUnavailable || r.retry == "" || r.body.Error.Code != "waiting_for_home" ||
		!strings.Contains(r.body.Error.Message, "waiting for your home") {
		t.Fatalf("a request while the account waits for its home: status %d, Retry-After %q, error %+v; want 503 waiting_for_home with a Retry-After", r.status, r.retry, r.body.Error)
	}
}

func TestADeviceWhoseLentTokenIsRefusedWhileItsHomeIsAwayAnswers503Not401(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	linkDevice(t, home.linkCore, dev)
	within(t, 10*time.Second, "the device lists the home's account", func() bool {
		return dev.sources(t)["work"] == "home"
	})
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat request to the device: status %d", status)
	}
	srv.RevokeAccess(lastChatToken(t, srv))
	home.stop()

	wantWaitingForHomeReply(t, dev)
	if h := accountHealth(t, dev.base, "work"); h.State != "waiting_for_home" {
		t.Errorf("the device's account after the provider refused the lent token = %+v, want waiting_for_home", h)
	}
	wantWaitingForHomeReply(t, dev)
}
