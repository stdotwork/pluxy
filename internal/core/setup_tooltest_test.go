package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/management"
)

func TestToolTestClaudeCodeAfterConnect(t *testing.T) {
	home := connectHome(t)
	r := startEchoCore(t, func(doc map[string]any) {
		doc["listen"] = "127.0.0.1:8317"
		ext := doc["extension"].(map[string]any)
		accounts := ext["accounts"].([]any)
		accounts[0].(map[string]any)["models"] = []string{"claude-sonnet-5-5", "gpt-6.1-codex"}
	})
	h := r.core.Management()
	installClientTools(t, h)

	connected := manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/connect", `{"model": "claude-sonnet-5-5"}`)
	var conn management.ClientConnection
	if err := json.Unmarshal(connected.Body.Bytes(), &conn); connected.Code != http.StatusOK || err != nil || conn.Key == nil {
		t.Fatalf("connect claude-code = %d %s", connected.Code, connected.Body)
	}
	settingsBytes, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	rawKey := writtenToken(settingsBytes)
	if rawKey == "" {
		t.Fatalf("no key written to settings.json:\n%s", settingsBytes)
	}

	rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/test", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /setup/clients/claude-code/test = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), rawKey) {
		t.Fatalf("reply body contains raw client key:\n%s", rec.Body)
	}
	var reply management.ClientTestReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatalf("reply %s: %v", rec.Body, err)
	}
	res := reply.Result
	if !res.OK || res.Tool != "claude-code" || res.API != "messages" || res.Model != "claude-sonnet-5-5" ||
		res.ServedModel != "claude-sonnet-5-5" || res.Status != http.StatusOK || res.Account == "" || res.Provider != echoFakeID ||
		res.KeyID != conn.Key.ID || res.Key != conn.Key.Masked || res.Reply == "" || res.Error != "" {
		t.Errorf("unexpected result: %+v", res)
	}

	writeTestFile(t, filepath.Join(home, ".claude", "settings.json"), strings.ReplaceAll(string(settingsBytes), "claude-sonnet-5-5", "claude-gone"))
	rec = manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/test", "")
	if rec.Code != http.StatusUnprocessableEntity || errorCodeOf(t, rec) != "unserved" ||
		!strings.Contains(rec.Body.String(), "pluxy tool connect claude-code --model") || strings.Contains(rec.Body.String(), "your home") {
		t.Errorf("unavailable saved model = %d %s, want an explicit model choice on this computer", rec.Code, rec.Body)
	}
}

func TestToolTestWithKeyIDAndAPIFormats(t *testing.T) {
	connectHome(t)
	r := startEchoCore(t, func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		accounts := ext["accounts"].([]any)
		accounts[0].(map[string]any)["models"] = []string{"gpt-6.1-codex", "claude-sonnet-5-5"}
	})
	h := r.core.Management()
	keys := clientKeys(t, h)
	if len(keys) == 0 {
		t.Fatal("no client keys")
	}
	rawKey := r.core.Config().ClientKeys[0]

	for _, tc := range []struct {
		tool      string
		wantTool  string
		wantAPI   string
		wantModel string
	}{
		{"opencode", "opencode", "chat", "gpt-6.1-codex"},
		{"codex", "codex", "responses", "gpt-6.1-codex"},
		{"pi", "pi", "responses", "gpt-6.1-codex"},
		{"omp", "omp", "responses", "gpt-6.1-codex"},
		{"grok-build", "grok-build", "responses", "gpt-6.1-codex"},
		{"hermes", "hermes", "chat", "gpt-6.1-codex"},
		{"claude", "claude-code", "messages", "claude-sonnet-5-5"},
	} {
		reqBody, _ := json.Marshal(management.ClientTestRequest{KeyID: keys[0].ID})
		rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tc.tool+"/test", string(reqBody))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d %s", tc.tool, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), rawKey) {
			t.Fatalf("%s: reply body contains raw client key:\n%s", tc.tool, rec.Body)
		}
		var reply management.ClientTestReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("%s: decode: %v", tc.tool, err)
		}
		res := reply.Result
		if !res.OK || res.Tool != tc.wantTool || res.API != tc.wantAPI || res.Model != tc.wantModel ||
			res.KeyID != keys[0].ID || res.Key != keys[0].Masked || res.Status != http.StatusOK || res.Reply == "" {
			t.Errorf("%s: got %+v", tc.tool, res)
		}
	}
}

func TestToolTestErrors(t *testing.T) {
	home := connectHome(t)
	r := startEchoCore(t, nil)
	h := r.core.Management()
	keys := clientKeys(t, h)
	rawKey := r.core.Config().ClientKeys[0]

	rec := manageCall(t, h, http.MethodPost, "/setup/clients/not-a-tool/test", "")
	if rec.Code != http.StatusNotFound || errorCodeOf(t, rec) != "not_found" {
		t.Errorf("unknown tool = %d %s, want 404 not_found", rec.Code, rec.Body)
	}

	rec = manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/test", "")
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" {
		t.Errorf("claude-code without its add-on = %d %s, want 409 conflict", rec.Code, rec.Body)
	}
	installClientTools(t, h)
	rec = manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/test", "")
	if rec.Code != http.StatusUnprocessableEntity || errorCodeOf(t, rec) != "needs_connect" {
		t.Errorf("claude-code without settings = %d %s, want 422 needs_connect", rec.Code, rec.Body)
	}

	writeTestFile(t, filepath.Join(home, ".claude", "settings.json"), "{")
	rec = manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/test", "")
	if rec.Code != http.StatusUnprocessableEntity || errorCodeOf(t, rec) != "refused" {
		t.Errorf("claude-code with unreadable settings = %d %s, want 422 refused", rec.Code, rec.Body)
	}

	rec = manageCall(t, h, http.MethodPost, "/setup/clients/opencode/test", "")
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" {
		t.Errorf("opencode without key_id and without its add-on = %d %s, want 409 conflict", rec.Code, rec.Body)
	}

	rec = manageCall(t, h, http.MethodPost, "/setup/clients/opencode/test", `{"key_id":"no-such-key"}`)
	if rec.Code != http.StatusNotFound || errorCodeOf(t, rec) != "not_found" {
		t.Errorf("unknown key_id = %d %s, want 404 not_found", rec.Code, rec.Body)
	}

	rec = manageCall(t, h, http.MethodPost, "/setup/clients/opencode/test", `{"key_id":"`+keys[0].ID+`","model":"bad\nmodel"}`)
	if rec.Code != http.StatusBadRequest || errorCodeOf(t, rec) != "invalid_request" {
		t.Errorf("bad model = %d %s, want 400 invalid_request", rec.Code, rec.Body)
	}

	reqBody, _ := json.Marshal(management.ClientTestRequest{KeyID: keys[0].ID, Model: "no-account-serves-this"})
	rec = manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/test", string(reqBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("unserved model = %d %s, want 200", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), rawKey) {
		t.Fatalf("failure reply body contains raw client key:\n%s", rec.Body)
	}
	var reply management.ClientTestReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	res := reply.Result
	if res.OK || res.Status < 400 || res.Error == "" || res.Model != "no-account-serves-this" || res.KeyID != keys[0].ID || res.Key != keys[0].Masked {
		t.Errorf("unserved model result = %+v", res)
	}
}

func TestToolTestNamesTheAccountWithExplainOff(t *testing.T) {
	connectHome(t)
	r := startEchoCore(t, func(doc map[string]any) {
		doc["routing"] = map[string]any{"explain": false}
		ext := doc["extension"].(map[string]any)
		accounts := ext["accounts"].([]any)
		accounts[0].(map[string]any)["models"] = []string{"claude-sonnet-5-5"}
	})
	h := r.core.Management()
	keys := clientKeys(t, h)
	if len(keys) == 0 {
		t.Fatal("no client keys")
	}
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/test",
		`{"key_id":"`+keys[0].ID+`","model":"claude-sonnet-5-5"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("test = %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("X-Pluxy-Account") != "" {
		t.Fatalf("management reply carries routing headers: %v", rec.Header())
	}
	var reply management.ClientTestReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	res := reply.Result
	if !res.OK || res.Account == "" || res.AccountName == "" || res.Provider != echoFakeID || res.RequestID == "" {
		t.Errorf("account, provider or request id missing with explain off: %+v", res)
	}
}

func TestToolTestUsesTheModelClaudeCodeSends(t *testing.T) {
	for _, c := range []struct{ settings, want string }{
		{`{"startup_model": "opus", "opus": "alpha-model"}`, "alpha-model"},
		{`{"startup_model": "Opus", "opus": "alpha-model"}`, "alpha-model"},
		{`{"startup_model": "best", "opus": "alpha-model"}`, "alpha-model"},
		{`{"startup_model": "opusplan", "sonnet": "beta-model"}`, "beta-model"},
		{`{"startup_model": "fable", "fable": "gamma-model"}`, "gamma-model"},
		{`{"startup_model": "sonnet", "sonnet": "beta-model"}`, "beta-model"},
		{`{"startup_model": "opus[1m]", "opus": "alpha-model"}`, "alpha-model"},
		{`{"startup_model": "opus [1m]", "opus": "alpha-model"}`, "alpha-model"},
		{`{"startup_model": "gpt-6.1-sol[1m]"}`, "gpt-6.1-sol"},
		{`{"startup_model": "sonnet"}`, ""},
		{`{"startup_model": "haiku"}`, ""},
		{`{"startup_model": "gpt-6.1-sol"}`, "gpt-6.1-sol"},
		{`{}`, ""},
	} {
		var read toolSettings
		if err := json.Unmarshal([]byte(c.settings), &read); err != nil {
			t.Fatal(err)
		}
		if got := read.fileModel("claude-code"); got != c.want {
			t.Errorf("fileModel(%s) = %q, want %q", c.settings, got, c.want)
		}
	}
}

func TestToolTestWithManualLocalProxy(t *testing.T) {
	home := connectHome(t)
	r := startEchoCore(t, func(doc map[string]any) {
		doc["listen"] = "127.0.0.1:41999"
		doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)["models"] = []string{"fake-model"}
	})
	h := r.core.Management()
	installClientTools(t, h, "aider-setup")
	snippet, _ := ClientSnippetFor("aider", "http://127.0.0.1:42999", r.core.Config().ClientKeys[0], "fake-model")
	writeTestFile(t, filepath.Join(home, ".aider.conf.yml"), snippet.Files[0].Content)
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/aider/test", "")
	var reply management.ClientTestReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || !reply.Result.OK || reply.Result.Model != "fake-model" {
		t.Errorf("test with a custom local proxy = %d %s", rec.Code, rec.Body)
	}
}

func TestAToolSetUpByHandForThisPluxyIsNotSaidToPointElsewhere(t *testing.T) {
	home := connectHome(t)
	r := startEchoCore(t, func(doc map[string]any) {
		doc["listen"] = "127.0.0.1:41999"
		doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)["models"] = []string{"claude-sonnet-5-5"}
	})
	h := r.core.Management()
	installClientTools(t, h)
	writeTestFile(t, filepath.Join(home, ".claude", "settings.json"),
		`{"env": {"ANTHROPIC_BASE_URL": "http://127.0.0.1:41999", "ANTHROPIC_AUTH_TOKEN": "`+r.core.Config().ClientKeys[0]+`"}, "model": "claude-sonnet-5-5"}`)

	for path, body := range map[string]string{"test": "", "agent-tools": `{"on":true}`} {
		rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/"+path, body)
		msg := errorMessageOf(t, rec)
		if strings.Contains(msg, "do not") || !strings.Contains(msg, "settings are incomplete for this pluxy") || !strings.Contains(msg, "pluxy tool connect claude-code") {
			t.Errorf("%s = %d %q; want it to say the settings are incomplete and how to complete them", path, rec.Code, msg)
		}
	}
}

func TestToolTestChecksSavedConnectionForEveryTool(t *testing.T) {
	home := connectHome(t)
	r := startEchoCore(t, func(doc map[string]any) {
		doc["listen"] = "127.0.0.1:41999"
		ext := doc["extension"].(map[string]any)
		accounts := ext["accounts"].([]any)
		accounts[0].(map[string]any)["models"] = []string{"claude-sonnet-5-5", "gpt-6.1-codex"}
	})
	h := r.core.Management()
	var crates []string
	for _, tc := range connectCases {
		crates = append(crates, tc.crate)
	}
	installClientTools(t, h, crates...)
	for _, tool := range ClientSnippetTools {
		t.Run(tool, func(t *testing.T) {
			code, conn, body := connectCall(t, h, "connect", tool)
			if code != http.StatusOK || conn.Key == nil {
				t.Fatalf("connect %s = %d %s", tool, code, body)
			}
			path := "/setup/clients/" + tool + "/test"
			rec := manageCall(t, h, http.MethodPost, path, "")
			var reply management.ClientTestReply
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil {
				t.Fatalf("test %s = %d %s", tool, rec.Code, rec.Body)
			}
			if !reply.Result.OK || reply.Result.KeyID != conn.Key.ID || reply.Result.Model != conn.Model {
				t.Fatalf("test result = %+v, want the connected key %s and model %q", reply.Result, conn.Key.ID, conn.Model)
			}

			keys := r.core.Config().ClientKeys
			i := slices.IndexFunc(keys, func(k string) bool { return r.core.keyID(k) == conn.Key.ID })
			if i < 0 {
				t.Fatal("connect returned an unknown key ID")
			}
			key := keys[i]
			for _, tc := range []struct{ field, from, to string }{
				{"address", "127.0.0.1:41999", "127.0.0.1:42999"},
				{"key", key, key + "-changed"},
				{"model", conn.Model, "claude-sonnet-never-served"},
			} {
				t.Run(tc.field, func(t *testing.T) {
					changeToolSetting(t, home, conn.Files, tc.from, tc.to)
					before := len(r.upstreamRequests())
					rec := manageCall(t, h, http.MethodPost, path, "")
					if rec.Code != http.StatusUnprocessableEntity {
						t.Fatalf("changed %s: got %d, want 422", tc.field, rec.Code)
					}
					msg := errorMessageOf(t, rec)
					if !strings.Contains(msg, tc.field) || !strings.Contains(msg, "pluxy tool connect "+tool) || strings.Contains(msg, key) {
						t.Errorf("expected a %s error and reconnect command without the key value", tc.field)
					}
					if len(r.upstreamRequests()) != before {
						t.Error("sent a request with mismatched settings")
					}
				})
			}
		})
	}
}

func changeToolSetting(t *testing.T, home string, files []management.ClientConnectionFile, from, to string) {
	t.Helper()
	changed := false
	for _, file := range files {
		name := shownPathOnDisk(home, file.Path)
		if rel, err := filepath.Rel(home, name); err != nil || !filepath.IsLocal(rel) {
			t.Fatalf("file outside test home: %s", name)
		}
		b, err := os.ReadFile(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), from) {
			writeTestFile(t, name, strings.ReplaceAll(string(b), from, to))
			t.Cleanup(func() { writeTestFile(t, name, string(b)) })
			changed = true
		}
	}
	if !changed {
		t.Fatal("could not find the setting in the files connect wrote")
	}
}

func TestClaudeDesktopTestAndPasteUseTheModelItStartsWith(t *testing.T) {
	connectHome(t)
	r := startEchoCore(t, func(doc map[string]any) {
		doc["listen"] = "127.0.0.1:8317"
		ext := doc["extension"].(map[string]any)
		accounts := ext["accounts"].([]any)
		accounts[0].(map[string]any)["models"] = []string{"claude-sonnet-5-5", "gpt-6.1-codex", "claude-haiku-5-5"}
	})
	h := r.core.Management()
	installClientTools(t, h, "claude-desktop")
	connected := manageCall(t, h, http.MethodPost, "/setup/clients/claude-desktop/connect", `{"model":"claude-haiku-5-5"}`)
	var conn management.ClientConnection
	if err := json.Unmarshal(connected.Body.Bytes(), &conn); connected.Code != http.StatusOK || err != nil || conn.Model != "claude-haiku-5-5" {
		t.Fatalf("connect = %d %s", connected.Code, connected.Body)
	}
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-desktop/test", "")
	var reply management.ClientTestReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || reply.Result.Model != "claude-haiku-5-5" {
		t.Errorf("test = %d %s, want the model Claude Desktop starts with", rec.Code, rec.Body)
	}
	rec = manageCall(t, h, http.MethodGet, "/setup/clients/claude-desktop/paste", "")
	var paste management.ClientPaste
	if err := json.Unmarshal(rec.Body.Bytes(), &paste); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("paste = %d %s", rec.Code, rec.Body)
	}
	if paste.Model != "claude-haiku-5-5" || slices.Contains(paste.Models, "gpt-6.1-codex") || !slices.Contains(paste.Models, "claude-sonnet-5-5") {
		t.Errorf("paste model %q from %v, want the model Claude Desktop starts with, from the Claude models only", paste.Model, paste.Models)
	}
	for _, g := range paste.ModelGroups {
		if slices.Contains(g.Models, "gpt-6.1-codex") {
			t.Errorf("model groups offer a model Claude Desktop cannot take: %+v", paste.ModelGroups)
		}
	}
}

func TestToolTestErrorIsCutAtAWord(t *testing.T) {
	connectHome(t)
	r := startEchoCore(t, func(doc map[string]any) {
		var models []string
		for i := range 12 {
			models = append(models, fmt.Sprintf("served-model-with-a-long-name-%02d", i))
		}
		doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)["models"] = models
	})
	h := r.core.Management()
	keys := clientKeys(t, h)
	const asked = "a-model-no-account-serves-whose-name-is-long-enough-to-push-the-message-past-the-limit"
	body := `{"model":"` + asked + `","messages":[{"role":"user","content":"Hi"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer fake-client-key-1")
	req.Header.Set("Content-Type", "application/json")
	direct := httptest.NewRecorder()
	r.handler.ServeHTTP(direct, req)
	full := extractToolTestError(direct.Code, direct.Body.Bytes())
	if utf8.RuneCountInString(full) <= toolTestErrorLimit {
		t.Fatalf("the error is %d characters, too short to be cut: %q", utf8.RuneCountInString(full), full)
	}
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/opencode/test", `{"key_id":"`+keys[0].ID+`","model":"`+asked+`"}`)
	var reply management.ClientTestReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("test = %d %s", rec.Code, rec.Body)
	}
	got := reply.Result.Error
	kept, cut := strings.CutSuffix(got, "…")
	next, _ := utf8.DecodeRuneInString(full[len(kept):])
	if !cut || !strings.HasPrefix(full, kept) || utf8.RuneCountInString(kept) > toolTestErrorLimit || !(unicode.IsSpace(next) || unicode.IsPunct(next)) {
		t.Errorf("the error is cut as %q, want a whole-word start of %q and …", got, full)
	}
}

func TestToolTestTextIsCutAtAWord(t *testing.T) {
	long := strings.Repeat("word ", 70) + "add an account"
	for _, c := range []struct{ in, want string }{
		{"short and whole.", "short and whole."},
		{long, strings.TrimSpace(strings.Repeat("word ", 60)) + "…"},
		{strings.Repeat("x", 400), strings.Repeat("x", 300) + "…"},
		{strings.Repeat("ab, ", 100), strings.TrimSuffix(strings.Repeat("ab, ", 75), ", ") + "…"},
	} {
		if got := cutAtWord(c.in, toolTestErrorLimit); got != c.want {
			t.Errorf("cutAtWord(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
