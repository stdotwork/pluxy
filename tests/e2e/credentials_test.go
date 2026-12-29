package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
)

const (
	managementKey     = "management-key-e2e"
	managementKeyHash = "$2a$04$0fL3q29E/uMAmvAB/gSz6OnQ1AVndrpJHAzwzyJ.Y.g9cGmhEZ2gq"
)

func startOAuthCore(t *testing.T) (base, credDir string) {
	t.Helper()
	credDir = filepath.Join(t.TempDir(), "credentials")
	base = runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": credDir,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	return base, credDir
}

func manage(t *testing.T, base, method, path string, body any, out any) int {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, base+"/v0/management"+path, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+managementKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
	return resp.StatusCode
}

type loginReply struct {
	Login struct {
		ID     string `json:"id"`
		State  string `json:"state"`
		Prompt *struct {
			Kind     string `json:"kind"`
			URL      string `json:"url"`
			UserCode string `json:"user_code"`
		} `json:"prompt"`
		Error *struct{ Code, Message string } `json:"error"`
	} `json:"login"`
}

func waitLogin(t *testing.T, base string, l loginReply, interval time.Duration) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for l.Login.State == "pending" {
		if time.Now().After(deadline) {
			t.Fatal("the login did not finish")
		}
		time.Sleep(interval)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("login ended %s: %+v", l.Login.State, l.Login.Error)
	}
}

func deviceLogin(t *testing.T, base string, srv *oauthtest.Server, id string) {
	t.Helper()
	deviceLoginWith(t, base, srv, map[string]any{"id": id})
}

func deviceLoginWith(t *testing.T, base string, srv *oauthtest.Server, account map[string]any) {
	t.Helper()
	account["method"], account["settings"] = "device", map[string]string{"base_url": srv.URL}
	var l loginReply
	if code := manage(t, base, "POST", "/accounts", account, &l); code != http.StatusAccepted || l.Login.Prompt == nil || l.Login.Prompt.UserCode == "" {
		t.Fatalf("starting the login: status %d, %+v", code, l.Login)
	}
	srv.ApproveDevice(l.Login.Prompt.UserCode)
	waitLogin(t, base, l, 100*time.Millisecond)
}

type accountList struct {
	Accounts []struct {
		ID, Source, Kind, State string
		Version                 uint64
	} `json:"accounts"`
}

type arrivals struct {
	URL   string
	count atomic.Int64
}

func frontCore(t *testing.T, base string) *arrivals {
	t.Helper()
	target, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	a := &arrivals{}
	proxy := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		pr.Out = pr.Out.WithContext(httptrace.WithClientTrace(pr.Out.Context(), &httptrace.ClientTrace{
			WroteRequest: func(httptrace.WroteRequestInfo) { a.count.Add(1) },
		}))
	}}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	a.URL = srv.URL
	return a
}

func (a *arrivals) waitFor(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for a.count.Load() < int64(want) {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d requests reached core while the refresh was held", a.count.Load(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLoginAndConcurrentRefresh(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	srv.AccessTTL = func(n int) time.Duration {
		if n == 1 {
			return time.Second
		}
		return time.Hour
	}
	base, credDir := startOAuthCore(t)
	deviceLogin(t, base, srv, "work")

	var list accountList
	manage(t, base, "GET", "/accounts", nil, &list)
	if len(list.Accounts) != 1 || list.Accounts[0].ID != "work" || list.Accounts[0].Source != "login" ||
		list.Accounts[0].Kind != "oauth" || list.Accounts[0].State != "active" {
		t.Fatalf("accounts = %+v", list.Accounts)
	}
	st, err := os.Stat(filepath.Join(credDir, "work.json"))
	if err != nil || !ownerOnly(t, filepath.Join(credDir, "work.json")) {
		t.Fatalf("credential file: %v, mode %v; want 0600", err, st.Mode().Perm())
	}

	time.Sleep(1200 * time.Millisecond)
	release := srv.BlockRefresh()
	defer release()
	front := frontCore(t, base)
	const n = 20
	var wg sync.WaitGroup
	status := make([]int, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := post(t, context.Background(), front.URL, clientKey, plainBody)
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			status[i] = resp.StatusCode
		}()
	}
	select {
	case <-srv.RefreshStarted():
	case <-time.After(10 * time.Second):
		t.Fatal("no refresh reached the provider")
	}
	front.waitFor(t, n)
	release()
	wg.Wait()
	for i, s := range status {
		if s != http.StatusOK {
			t.Errorf("request %d: status %d", i, s)
		}
	}
	if c := srv.RefreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
	tokens := srv.ChatTokens()
	if len(tokens) != n {
		t.Fatalf("%d chat requests reached the provider, want %d", len(tokens), n)
	}
	for _, tok := range tokens {
		if tok != tokens[0] {
			t.Fatalf("requests used different tokens: %v", tokens)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(credDir, "work.json"))
	if !strings.Contains(string(raw), tokens[0]) {
		t.Error("the renewed token is not the one stored")
	}
	req, _ := http.NewRequest("GET", base+"/v0/management/accounts", nil)
	req.Header.Set("Authorization", "Bearer "+managementKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), tokens[0]) {
		t.Errorf("account list shows the access token: %s", body)
	}
}

func TestRefreshOfRemovedAccountIsRefused(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	base, credDir := startOAuthCore(t)
	deviceLogin(t, base, srv, "work")

	release := srv.BlockRefresh()
	type refreshed struct {
		code int
		out  struct {
			Error struct{ Code, Message string } `json:"error"`
		}
	}
	done := make(chan refreshed, 1)
	go func() {
		var r refreshed
		r.code = manage(t, base, "POST", "/accounts/work/refresh", nil, &r.out)
		done <- r
	}()
	select {
	case <-srv.RefreshStarted():
	case <-time.After(10 * time.Second):
		t.Fatal("no refresh reached the provider")
	}
	if code := manage(t, base, "DELETE", "/accounts/work", nil, nil); code != http.StatusNoContent {
		t.Fatalf("removing: status %d", code)
	}
	release()
	if r := <-done; r.code != http.StatusBadGateway || r.out.Error.Code != "unavailable" || r.out.Error.Message != "the account was removed" {
		t.Errorf("the refresh of a removed account: %d %+v, want 502 unavailable \"the account was removed\"", r.code, r.out.Error)
	}
	if _, err := os.Stat(filepath.Join(credDir, "work.json")); !os.IsNotExist(err) {
		t.Errorf("the removed account's file is back: %v", err)
	}
	var list accountList
	manage(t, base, "GET", "/accounts", nil, &list)
	if len(list.Accounts) != 0 {
		t.Errorf("accounts = %+v, want none", list.Accounts)
	}
}

func TestRefusedTokenIsRenewedAndRetried(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	base, _ := startOAuthCore(t)
	deviceLogin(t, base, srv, "work")
	postOK(t, base, plainBody)
	first := srv.ChatTokens()[0]
	srv.RevokeAccess(first)
	postOK(t, base, plainBody)
	tokens := srv.ChatTokens()
	if len(tokens) != 3 || tokens[1] != first || tokens[2] == first {
		t.Errorf("chat tokens = %v; want the first token twice (served, then refused), then a new one", tokens)
	}
	if c := srv.RefreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
}

func TestLoginAccountsSurviveReload(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	base, _ := startOAuthCore(t)
	deviceLogin(t, base, srv, "work")
	postOK(t, base, plainBody)
	if code := manage(t, base, "POST", "/reload", nil, nil); code != http.StatusOK {
		t.Fatalf("POST /reload: %d", code)
	}
	first := srv.ChatTokens()[0]
	srv.RevokeAccess(first)
	postOK(t, base, plainBody)
	tokens := srv.ChatTokens()
	if len(tokens) != 3 || tokens[1] != first || tokens[2] == first {
		t.Errorf("chat tokens = %v; want the first token twice (served, then refused), then a new one", tokens)
	}
	if c := srv.RefreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
}

type renewalView struct {
	Accounts []struct {
		ID           string `json:"id"`
		State        string `json:"state"`
		RenewalError *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"renewal_error"`
	} `json:"accounts"`
}

func TestLostRenewalReplyKeepsTheSignInAcrossARestart(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	srv.AccessTTL = func(n int) time.Duration {
		if n == 1 {
			return 5*time.Minute + 2*time.Second
		}
		return time.Hour
	}
	credDir := filepath.Join(t.TempDir(), "credentials")
	cfg := map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": credDir,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	}
	b, _ := json.Marshal(cfg)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	pluxy := filepath.Join(binDir, "pluxy")
	base, _, stop, err := startCoreStoppable(t, pluxy, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	deviceLogin(t, base, srv, "work")
	time.Sleep(2500 * time.Millisecond)

	srv.DropRefreshReplies(1)
	postOK(t, base, plainBody)
	deadline := time.Now().Add(15 * time.Second)
	for {
		var v renewalView
		manage(t, base, "GET", "/accounts", nil, &v)
		calls := srv.RefreshCalls()
		if calls > 1 {
			t.Fatalf("%d refresh calls reached the token server after one lost reply, want 1", calls)
		}
		if calls == 1 && len(v.Accounts) == 1 && v.Accounts[0].RenewalError != nil && strings.Contains(v.Accounts[0].RenewalError.Message, "no clear answer") {
			if v.Accounts[0].State != "active" {
				t.Fatalf("after the lost reply the account is %s", v.Accounts[0].State)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("within 15s the lost renewal reply was not reported after it reached the token server (%d refresh calls): %+v", calls, v)
		}
		time.Sleep(50 * time.Millisecond)
	}

	stop()
	base, _, _, err = startCoreStoppable(t, pluxy, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	postOK(t, base, plainBody)
	time.Sleep(time.Second)
	postOK(t, base, plainBody)
	var v renewalView
	manage(t, base, "GET", "/accounts", nil, &v)
	if len(v.Accounts) != 1 || v.Accounts[0].State != "active" {
		t.Errorf("after the restart the account is %+v, want active", v.Accounts)
	}
	if c := srv.RefreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d after the restart, want 1: the spent refresh token was sent again", c)
	}
	if tokens := srv.ChatTokens(); len(tokens) != 3 || tokens[1] != tokens[0] || tokens[2] != tokens[0] {
		t.Errorf("chat tokens = %v, want the signed-in access token each time", tokens)
	}
}

func TestStoppingDuringARenewalKeepsTheRotatedSignIn(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	srv.AccessTTL = func(n int) time.Duration {
		if n == 1 {
			return 5*time.Minute + 2*time.Second
		}
		return time.Hour
	}
	credDir := filepath.Join(t.TempDir(), "credentials")
	b, _ := json.Marshal(map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": credDir,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	pluxy := filepath.Join(binDir, "pluxy")
	base, logs, stop, err := startCoreStoppable(t, pluxy, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	deviceLogin(t, base, srv, "work")
	signedIn := storedSignIn(t, credDir)
	time.Sleep(2500 * time.Millisecond)

	srv.SlowRefreshReplies(2 * time.Second)
	postOK(t, base, plainBody)
	select {
	case <-srv.RefreshStarted():
	case <-time.After(10 * time.Second):
		t.Fatal("no renewal reached the token server")
	}
	stop()
	if !logs.contains("waiting up to") {
		t.Errorf("core did not say it waits for the renewal before stopping")
	}
	srv.SlowRefreshReplies(0)
	if saved := storedSignIn(t, credDir); saved.RefreshToken == "" || saved.RefreshToken == signedIn.RefreshToken || saved.Renewing {
		t.Errorf("after the stop the stored sign-in still has the spent refresh token or a renewal note: renewing %v, token changed %v", saved.Renewing, saved.RefreshToken != signedIn.RefreshToken)
	}

	base, _, _, err = startCoreStoppable(t, pluxy, "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	if code := manage(t, base, "POST", "/accounts/work/refresh", nil, nil); code != http.StatusOK {
		var v renewalView
		manage(t, base, "GET", "/accounts", nil, &v)
		t.Fatalf("renewing after the restart: status %d, accounts %+v; the rotated refresh token was lost", code, v)
	}
	postOK(t, base, plainBody)
	var v renewalView
	manage(t, base, "GET", "/accounts", nil, &v)
	if len(v.Accounts) != 1 || v.Accounts[0].State != "active" {
		t.Errorf("after the restart the account is %+v, want active", v.Accounts)
	}
	if c := srv.RefreshCalls(); c != 2 {
		t.Errorf("refresh calls = %d, want 2 (the one running at the stop, and the one after the restart)", c)
	}
}

type storedOAuth struct {
	RefreshToken string
	Renewing     bool
}

func storedSignIn(t *testing.T, credDir string) storedOAuth {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(credDir, "work.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Credential struct {
			RefreshToken string `json:"refresh_token"`
		} `json:"credential"`
		Renewing json.RawMessage `json:"renewing"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	return storedOAuth{RefreshToken: rec.Credential.RefreshToken, Renewing: len(rec.Renewing) > 0 && string(rec.Renewing) != "null"}
}

func TestSigningInToAnAccountPluxyHasAgainIsCaught(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	base, _ := startOAuthCore(t)
	deviceLogin(t, base, srv, "work")

	var l struct {
		Login struct {
			ID, State, SameAs string
			Prompt            *struct {
				UserCode string `json:"user_code"`
			}
			Error *struct{ Code, Message string }
		} `json:"login"`
	}
	if code := manage(t, base, "POST", "/accounts", map[string]any{
		"id": "again", "method": "device", "settings": map[string]string{"base_url": srv.URL},
	}, &l); code != http.StatusAccepted || l.Login.Prompt == nil {
		t.Fatalf("starting the second sign-in: status %d, %+v", code, l.Login)
	}
	srv.ApproveDevice(l.Login.Prompt.UserCode)
	deadline := time.Now().Add(15 * time.Second)
	for l.Login.State == "pending" {
		if time.Now().After(deadline) {
			t.Fatal("the second sign-in did not end")
		}
		time.Sleep(100 * time.Millisecond)
		var next struct {
			Login json.RawMessage `json:"login"`
		}
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &next)
		var v struct {
			State  string `json:"state"`
			SameAs string `json:"same_as"`
			Error  *struct{ Code, Message string }
		}
		_ = json.Unmarshal(next.Login, &v)
		l.Login.State, l.Login.SameAs, l.Login.Error = v.State, v.SameAs, v.Error
	}
	if l.Login.State != "failed" || l.Login.Error == nil || l.Login.Error.Code != "same_account" || l.Login.SameAs != "work" {
		t.Fatalf("a second sign-in to the same account ended %+v, want failed with same_account naming work", l.Login)
	}
	var list accountList
	manage(t, base, "GET", "/accounts", nil, &list)
	if len(list.Accounts) != 1 || list.Accounts[0].ID != "work" {
		t.Fatalf("accounts after the second sign-in = %+v, want only work", list.Accounts)
	}
	before := list.Accounts[0].Version

	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	r := runCLI(t, env, "account", "finish", l.Login.ID)
	if r.code != 6 || !strings.Contains(r.stderr, "account work") || !strings.Contains(r.stderr, "--update-existing") {
		t.Fatalf("pluxy account finish of the caught sign-in: %s", r)
	}
	r = runCLI(t, env, "account", "finish", l.Login.ID, "--update-existing")
	if r.code != 0 || !strings.Contains(r.stdout, "signed in again") {
		t.Fatalf("pluxy account finish --update-existing: %s", r)
	}
	manage(t, base, "GET", "/accounts", nil, &list)
	if len(list.Accounts) != 1 || list.Accounts[0].ID != "work" || list.Accounts[0].Version <= before || list.Accounts[0].State != "active" {
		t.Fatalf("accounts after the update = %+v, want work alone with a newer credential", list.Accounts)
	}
	postOK(t, base, plainBody)
	if code := manage(t, base, "POST", "/logins/"+l.Login.ID+"/update-account", nil, nil); code != http.StatusConflict {
		t.Errorf("putting the same sign-in on the account twice: status %d, want 409", code)
	}
}
