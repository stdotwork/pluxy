package server

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSharedKeysWorkBesideTheConfigsOwn(t *testing.T) {
	shared := &SharedKeys{}
	cfg := &Config{ClientKeys: []string{"own-client-key"}, QuotaKeys: []string{"own-quota-key"}, ClientKeyLabels: map[string]string{"own": "mine"}}
	cfg.prepareClientKeys()
	cfg.prepareQuotaKeys()
	cfg.UseSharedKeys(shared)
	client := func(token string) bool {
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		return refused(cfg, r, false) == nil
	}
	if client("home-client-key") || cfg.isQuotaKey("home-quota-key") {
		t.Fatal("a key no one shared is taken")
	}

	shared.Set([]SharedKey{{ID: "h1", SHA256: sha256.Sum256([]byte("home-client-key")), Label: "from home"}},
		[]SharedKey{{ID: "q1", SHA256: sha256.Sum256([]byte("home-quota-key"))}})
	for token, want := range map[string]bool{"home-client-key": true, "own-client-key": true, "home-quota-key": false, "home-client-ke": false} {
		if got := client(token); got != want {
			t.Errorf("client key %q taken = %v, want %v", token, got, want)
		}
	}
	if !cfg.isQuotaKey("home-quota-key") || !cfg.isQuotaKey("own-quota-key") || cfg.isQuotaKey("home-client-key") {
		t.Error("quota keys: want the home's and the config's own, and no client key")
	}
	g := &Generation{Config: cfg, KeyID: func(string) string { return "own" }}
	if id, home := g.usageKeys("home-client-key"); home != nil || id != "h1" || cfg.KeyLabel(id) != "from home" {
		t.Errorf("a request with the home's key is recorded as key %q labelled %q, want h1, from home", id, cfg.KeyLabel(id))
	}
	if id, home := g.usageKeys("own-client-key"); home != nil || id != "own" || cfg.KeyLabel(id) != "mine" {
		t.Errorf("a request with the config's own key is recorded as key %q labelled %q, want own, mine", id, cfg.KeyLabel(id))
	}

	shared.Set(nil, nil)
	if client("home-client-key") || !client("own-client-key") {
		t.Error("once the shared keys are gone, want only the config's own key taken")
	}
}
