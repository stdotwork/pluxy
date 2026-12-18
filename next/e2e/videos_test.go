package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func getPath(t *testing.T, base, path string, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clientKey)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, body
}

func postVideo(t *testing.T, base, path, body, pin string) (string, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+clientKey)
	if pin != "" {
		req.Header.Set("X-Pluxy-Account", pin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var created struct {
		RequestID string `json:"request_id"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &created) != nil || created.RequestID == "" {
		t.Fatalf("%s: %d %s", path, resp.StatusCode, raw)
	}
	return created.RequestID, resp.Header.Get("X-Pluxy-Account")
}

func TestXAIVideos(t *testing.T) {
	t.Parallel()
	fake := xaitest.New(t)
	fake.VideoPending = 2
	keys := map[string]string{"xai-one": fake.Key(), "xai-two": fake.Key()}
	var accounts []any
	for _, id := range []string{"xai-one", "xai-two"} {
		accounts = append(accounts, map[string]any{"id": id, "models": []string{"grok-imagine-video"}, "settings": json.RawMessage(fake.Settings()),
			"priority": map[string]int{"xai-one": 10, "xai-two": 0}[id], "credential": map[string]any{"kind": "api_key", "api_key": keys[id]}})
	}
	cfg := map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension":      map[string]any{"manifest": filepath.Join(binDir, "xai", "pluxy-extension.json"), "accounts": accounts},
	}
	base := runCore(t, cfg)
	tokenOf := func(r xaitest.Request) string { return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") }

	for _, tc := range []struct{ path, body, pin string }{
		{"/v1/videos/generations", `{"model":"grok-imagine-video","prompt":"a lake at dawn","duration":6}`, "xai-two"},
		{"/v1/videos/edits", `{"model":"grok-imagine-video","prompt":"add rain","video":{"url":"https://example.com/in.mp4"}}`, ""},
		{"/v1/videos/extensions", `{"prompt":"pan left","video":{"url":"https://example.com/in.mp4"}}`, "xai-two"},
	} {
		before := len(fake.Requests())
		id, maker := postVideo(t, base, tc.path, tc.body, tc.pin)
		created := struct{ RequestID string }{id}
		sent := fake.Requests()[before:]
		if len(sent) != 1 || sent[0].Path != tc.path || tc.pin != "" && sent[0].Header.Get("Authorization") != "Bearer "+keys[tc.pin] {
			t.Fatalf("%s: upstream got %+v", tc.path, sent)
		}
		makerToken := tokenOf(sent[0])

		var last []byte
		for poll := 0; poll < 3; poll++ {
			before = len(fake.Requests())
			status, header, body := getPath(t, base, "/v1/videos/"+created.RequestID, nil)
			if status != http.StatusOK || header.Get("X-Pluxy-Account") != maker {
				t.Fatalf("%s poll %d: %d from %q (maker %q): %s", tc.path, poll, status, header.Get("X-Pluxy-Account"), maker, body)
			}
			sent := fake.Requests()[before:]
			if len(sent) != 1 || tokenOf(sent[0]) != makerToken || sent[0].Method != http.MethodGet || sent[0].Path != "/v1/videos/"+created.RequestID {
				t.Fatalf("%s poll %d: upstream got %+v", tc.path, poll, sent)
			}
			last = body
		}
		var done struct {
			Status string `json:"status"`
			Video  struct {
				URL string `json:"url"`
			} `json:"video"`
		}
		if json.Unmarshal(last, &done) != nil || done.Status != "done" || done.Video.URL == "" {
			t.Fatalf("%s: last poll %s", tc.path, last)
		}
	}

	status, _, body := getPath(t, base, "/v1/videos/no-such-job", nil)
	var missing struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	if status != http.StatusNotFound || json.Unmarshal(body, &missing) != nil || missing.Code != "not-found" || !strings.Contains(missing.Error, "no-such-job") {
		t.Fatalf("unknown job: %d %s", status, body)
	}

	id, _ := postVideo(t, base, "/v1/videos/generations", `{"prompt":"made before a restart"}`, "xai-two")
	fresh := runCore(t, cfg)
	var list mgmt.AccountsReply
	if code := manage(t, fresh, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK || len(list.Accounts) != 2 {
		t.Fatalf("account list: %d %+v", code, list)
	}
	public := map[string]string{}
	for _, a := range list.Accounts {
		public[a.ID] = a.PublicID
	}
	before := len(fake.Requests())
	status, header, body := getPath(t, fresh, "/v1/videos/"+id, nil)
	if status != http.StatusOK || header.Get("X-Pluxy-Account") != public["xai-two"] {
		t.Fatalf("poll on a core that never saw the job: %d from %q: %s", status, header.Get("X-Pluxy-Account"), body)
	}
	sent := fake.Requests()[before:]
	if len(sent) != 2 || tokenOf(sent[0]) != keys["xai-one"] || tokenOf(sent[1]) != keys["xai-two"] {
		t.Fatalf("the fallback asked %d accounts: %+v", len(sent), sent)
	}
	if code := manage(t, fresh, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK {
		t.Fatalf("account list: %d", code)
	}
	for _, a := range list.Accounts {
		if a.Health.State != mgmt.HealthOK || a.CooldownUntil != nil {
			t.Errorf("after the fallback, account %s is %+v (cooldown until %v)", a.ID, a.Health, a.CooldownUntil)
		}
	}
	before = len(fake.Requests())
	if status, _, _ := getPath(t, fresh, "/v1/videos/"+id, nil); status != http.StatusOK || len(fake.Requests())-before != 1 || tokenOf(fake.Requests()[before]) != keys["xai-two"] {
		t.Fatalf("second poll on the fresh core: %d after %d upstream calls", status, len(fake.Requests())-before)
	}
}
