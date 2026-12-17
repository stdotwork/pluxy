package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func panelCall(t *testing.T, base, path, key, origin string, body any) (int, map[string]any) {
	t.Helper()
	var payload io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/v0/management"+path, payload)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&reply)
	return resp.StatusCode, reply
}

func TestThePanelSignsInWithACodeFromTheApp(t *testing.T) {
	u := answeringUpstream(t)
	base, path, logs := runCoreArgs(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"logs":           map[string]any{"to_file": true, "request_log": true},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-1",
				"settings":   map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	local := localKey(t, path)

	newCode := func() string {
		t.Helper()
		status, reply := panelCall(t, base, "/panel/codes", local, "", nil)
		code, _ := reply["code"].(string)
		if status != http.StatusOK || code == "" || reply["expires_at"] == nil {
			t.Fatalf("POST /panel/codes with the local key: %d %v", status, reply)
		}
		return code
	}
	if status, reply := panelCall(t, base, "/panel/codes", managementKey, "", nil); status != http.StatusForbidden || reply["error"].(map[string]any)["code"] != "local_key_only" {
		t.Errorf("POST /panel/codes with the management key: %d %v, want 403 local_key_only", status, reply)
	}
	code := newCode()
	if status, reply := panelCall(t, base, "/panel/sign-in", "", "http://evil.example", map[string]string{"code": code}); status != http.StatusForbidden {
		t.Errorf("the code from another origin: %d %v, want 403", status, reply)
	}
	status, reply := panelCall(t, base, "/panel/sign-in", "", base, map[string]string{"code": code})
	if status != http.StatusOK || reply["key"] != local {
		t.Fatalf("the code from the panel's origin: %d, key given is the local key: %v; want 200 and the local key", status, reply["key"] == local)
	}
	if got, _ := managed(t, base, reply["key"].(string), "GET", "/status"); got != http.StatusOK {
		t.Errorf("GET /status with the key the panel got: %d", got)
	}
	if status, reply := panelCall(t, base, "/panel/sign-in", "", base, map[string]string{"code": code}); status != http.StatusUnauthorized {
		t.Errorf("the same code again: %d %v, want 401", status, reply)
	}

	right := newCode()
	for range 5 {
		panelCall(t, base, "/panel/sign-in", "", base, map[string]string{"code": "not-a-code"})
	}
	if status, reply := panelCall(t, base, "/panel/sign-in", "", base, map[string]string{"code": right}); status != http.StatusForbidden || reply["error"].(map[string]any)["code"] != "blocked" {
		t.Errorf("after 5 wrong codes, a right one: %d %v, want 403 blocked", status, reply)
	}
	logs.waitFor(t, "failed sign-in codes in a row from 127.0.0.1")
	if got, _ := managed(t, base, managementKey, "GET", "/status"); got != http.StatusOK {
		t.Errorf("GET /status with the management key after 5 wrong codes: %d, want 200", got)
	}
	if got := chatWith(t, base, clientKey); got != http.StatusOK {
		t.Fatalf("a chat request for the request log: %d", got)
	}
	logs.settle(t, base)
	deadline := time.Now().Add(10 * time.Second)
	for {
		entries, _ := os.ReadDir(filepath.Join(filepath.Dir(path), "logs"))
		if len(entries) > 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	scanned := map[string]bool{}
	for _, secret := range []string{code, right} {
		if logs.contains(secret) {
			t.Errorf("core's log holds a sign-in code")
		}
	}
	if logs.contains(local) {
		t.Errorf("core's log holds the local key")
	}
	err := filepath.WalkDir(filepath.Dir(path), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(p) == "local-management-key" {
			return err
		}
		b, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		scanned[filepath.Base(filepath.Dir(p))+"/"+filepath.Base(p)] = true
		for _, secret := range []string{code, right, local} {
			if strings.Contains(string(b), secret) {
				t.Errorf("%s holds a sign-in code or the local key", p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	requestLogs := 0
	for name := range scanned {
		if strings.HasPrefix(name, "logs/") && name != "logs/main.log" {
			requestLogs++
		}
	}
	if !scanned["logs/main.log"] || requestLogs == 0 {
		t.Errorf("scanned %v, want core's log file and a request log among them", scanned)
	}
}
