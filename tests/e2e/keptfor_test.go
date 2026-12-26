package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/management"
)

func (c linkCore) newKey(t *testing.T, flags ...string) (id, value string) {
	t.Helper()
	r := c.cli(t, append([]string{"key", "add", "--json"}, flags...)...)
	var made mgmt.NewClientKeyReply
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &made) != nil {
		t.Fatalf("pluxy key add %q: %+v", flags, r)
	}
	return made.Key.ID, made.Value
}

func (c linkCore) must(t *testing.T, args ...string) string {
	t.Helper()
	r := c.cli(t, args...)
	if r.code != 0 {
		t.Fatalf("pluxy %q: %+v", args, r)
	}
	return r.stdout
}

func chatAs(t *testing.T, c linkCore, key, pin string) (status int, account, reply string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, c.base+"/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	if pin != "" {
		req.Header.Set("X-Pluxy-Account", pin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("X-Pluxy-Account"), string(b)
}

func TestAKeyWithAnEndAndAccountsUsesOnlyThoseUntilItEnds(t *testing.T) {
	t.Parallel()
	c := oauthLinkCore(t)
	deviceLogin(t, c.base, user(t, 1), "work")
	deviceLogin(t, c.base, user(t, 2), "play")
	id, friend := c.newKey(t, "--label", "sam", "--ends", "1d", "--accounts", "play")

	for range 4 {
		if status, account, _ := chatAs(t, c, friend, ""); status != http.StatusOK || account != c.publicID(t, "play") {
			t.Fatalf("the friend's request: status %d by %q, want play", status, account)
		}
	}
	if status, account, _ := chatAs(t, c, friend, "work"); status == http.StatusOK {
		t.Errorf("naming the other account opened it: %q", account)
	}
	c.must(t, "account", "set", "play", "disabled=true")
	if status, account, _ := chatAs(t, c, friend, ""); status == http.StatusOK {
		t.Errorf("with its account off the friend got %q", account)
	}
	c.must(t, "account", "set", "play", "disabled=false")

	c.must(t, "key", "set", id, "ends=2020-01-01")
	status, _, reply := chatAs(t, c, friend, "")
	if status != http.StatusUnauthorized || !strings.Contains(reply, "key_ended") || !strings.Contains(reply, "ended on") {
		t.Errorf("an ended key: status %d, %s", status, reply)
	}
	if out := c.must(t, "key", "list"); !strings.Contains(out, "ended 20") {
		t.Errorf("pluxy key list does not say it ended:\n%s", out)
	}
	c.must(t, "key", "set", id, "ends=1w")
	if status, _, reply := chatAs(t, c, friend, ""); status != http.StatusOK {
		t.Errorf("an extended key: status %d, %s", status, reply)
	}
}

func TestAnAccountKeptForAKeyIsNeverUsedForOthersOnAnyLinkedComputer(t *testing.T) {
	t.Parallel()
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, home.base, user(t, 1), "work")
	deviceLogin(t, home.base, user(t, 2), "play")
	id, mine := home.newKey(t, "--label", "mine")
	_, friend := home.newKey(t, "--label", "sam", "--accounts", "play")
	linkDevice(t, home, dev)
	within(t, 30*time.Second, "the device gets both accounts and the keys", func() bool {
		s := dev.sources(t)
		status, _, _ := chatAs(t, dev, mine, "")
		return s["work"] == "home" && s["play"] == "home" && status == http.StatusOK
	})

	home.must(t, "account", "set", "work", "only_for="+id)
	home.must(t, "account", "set", "play", "disabled=true")
	within(t, 30*time.Second, "the device follows both changes", func() bool {
		return slices.Equal(dev.account(t, "work").OnlyFor, []string{id}) && dev.sources(t)["play"] == ""
	})
	for name, c := range map[string]linkCore{"your home": home, "the device": dev} {
		if status, _, reply := chatAs(t, c, mine, ""); status != http.StatusOK {
			t.Errorf("on %s the key it is kept for gets status %d, %s", name, status, reply)
		}
		for who, key := range map[string]string{"another key": clientKey, "a key limited to play": friend} {
			if status, account, _ := chatAs(t, c, key, ""); status == http.StatusOK {
				t.Errorf("on %s %s used %q", name, who, account)
			}
		}
	}
	if out := home.must(t, "route", "gpt-test", "--for", "codex"); !strings.Contains(out, "kept for others") {
		t.Errorf("pluxy route --for codex:\n%s", out)
	}
}
