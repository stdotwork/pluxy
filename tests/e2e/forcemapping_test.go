package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const reportedModel = "reported-by-upstream"

type clientReply struct {
	name, path, body string
}

func replyClients(model string) []clientReply {
	chat := `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]`
	completions := `{"model":"` + model + `","prompt":"hi"`
	responses := `{"model":"` + model + `","input":"hi"`
	messages := `{"model":"` + model + `","max_tokens":64,"messages":[{"role":"user","content":"hi"}]`
	gemini := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	return []clientReply{
		{"chat", "/v1/chat/completions", chat + `}`},
		{"chat stream", "/v1/chat/completions", chat + `,"stream":true}`},
		{"completions", "/v1/completions", completions + `}`},
		{"completions stream", "/v1/completions", completions + `,"stream":true}`},
		{"responses", "/v1/responses", responses + `}`},
		{"responses stream", "/v1/responses", responses + `,"stream":true}`},
		{"messages", "/v1/messages", messages + `}`},
		{"messages stream", "/v1/messages", messages + `,"stream":true}`},
		{"gemini", "/v1beta/models/" + model + ":generateContent", gemini},
		{"gemini stream", "/v1beta/models/" + model + ":streamGenerateContent?alt=sse", gemini},
	}
}

func (c clientReply) models(t *testing.T, base string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp := postPath(t, ctx, base, c.path, clientKey, c.body)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: status %d, %v: %s", c.name, resp.StatusCode, err, raw)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		return modelFields(t, raw)
	}
	var out []string
	lines := bufio.NewScanner(strings.NewReader(string(raw)))
	for lines.Scan() {
		if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok && strings.HasPrefix(data, "{") {
			out = append(out, modelFields(t, []byte(data))...)
		}
	}
	return out
}

func modelFields(t *testing.T, raw []byte) []string {
	t.Helper()
	type named struct {
		Model        *string `json:"model"`
		ModelVersion *string `json:"modelVersion"`
	}
	var body struct {
		named
		Response *named `json:"response"`
		Message  any    `json:"message"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("reply %s: %v", raw, err)
	}
	all := []*string{body.Model, body.ModelVersion}
	if r := body.Response; r != nil {
		all = append(all, r.Model, r.ModelVersion)
	}
	var out []string
	for _, m := range all {
		if m != nil {
			out = append(out, *m)
		}
	}
	if m, ok := body.Message.(map[string]any); ok {
		if model, ok := m["model"].(string); ok {
			out = append(out, model)
		}
	}
	return out
}

func wantModels(t *testing.T, what string, got []string, want string) {
	t.Helper()
	if len(got) == 0 || slices.ContainsFunc(got, func(m string) bool { return m != want }) {
		t.Errorf("%s: reply models %q, want every one %q", what, got, want)
	}
}

func aliasPair(upstream, name string) []any {
	return []any{
		map[string]any{"name": upstream, "alias": name + "-forced", "force_mapping": true},
		map[string]any{"name": upstream, "alias": name + "-plain"},
	}
}

func TestForceMappingTranslatedReplies(t *testing.T) {
	t.Parallel()
	base := startTestextCore(t, nil, map[string]any{"id": "a", "prefix": "team", "models": aliasPair("fake-model", "fake")})

	conn := dialResponses(t, base)
	for _, tc := range []struct{ model, want, wantResponses string }{
		{"team/fake-forced", "fake-forced", "fake-forced"},
		{"team/fake-forced(high)", "fake-forced", "fake-forced"},
		{"team/fake-plain", "fake-model", "team/fake-plain"},
		{"team/fake-plain(HIGH)", "fake-model", "team/fake-plain(high)"},
	} {
		for _, c := range replyClients(tc.model) {
			want := tc.want
			if strings.HasPrefix(c.name, "responses") {
				want = tc.wantResponses
			}
			wantModels(t, c.name+" "+tc.model, c.models(t, base), want)
		}
		turn := wsCreate("hi", "")
		turn["model"] = tc.model
		wantModels(t, "websocket "+tc.model, wsModels(t, conn, turn), tc.wantResponses)
	}

	var served []string
	c := &mcore{base: base}
	page, _ := c.usageEvents(t, "")
	for _, e := range page.Events {
		served = append(served, e.ServedModel)
	}
	wantModels(t, "usage served_model", served, "fake-model")
}

func TestForceMappingNativeReplies(t *testing.T) {
	t.Parallel()
	u := httptest.NewServer(http.HandlerFunc(reportingUpstream))
	t.Cleanup(u.Close)
	var accounts []any
	for _, wire := range []string{"chat", "responses", "messages"} {
		accounts = append(accounts, map[string]any{
			"id":         wire,
			"models":     aliasPair(wire+"-up", wire),
			"settings":   map[string]any{"base_url": u.URL + "/v1", "wire_api": wire},
			"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
		})
	}
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension":      map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"), "accounts": accounts},
	})
	gemini := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{"manifest": geminiManifest(t), "accounts": []any{map[string]any{
			"id":         "g",
			"models":     aliasPair("gemini-up", "gemini"),
			"settings":   map[string]any{"base_url": u.URL},
			"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
		}}},
	})

	for _, native := range []struct{ base, name, client string }{
		{base, "chat", "chat"}, {base, "responses", "responses"}, {base, "messages", "messages"}, {gemini, "gemini", "gemini"},
	} {
		for _, flag := range []struct{ model, want string }{
			{native.name + "-forced", native.name + "-forced"},
			{native.name + "-plain", reportedModel},
		} {
			for _, c := range replyClients(flag.model) {
				if c.name == native.client || c.name == native.client+" stream" {
					wantModels(t, c.name+" from its own format, "+flag.model, c.models(t, native.base), flag.want)
				}
			}
		}
	}

	for model, want := range map[string]string{"chat-forced": "chat-forced", "chat-plain": reportedModel} {
		c := clientReply{"embeddings", "/v1/embeddings", `{"model":"` + model + `","input":"hi"}`}
		wantModels(t, "embeddings "+model, c.models(t, base), want)
	}
}

func TestForceMappingNativeResponsesWebSocket(t *testing.T) {
	t.Parallel()
	for _, websockets := range []bool{true, false} {
		u := newWSUpstream(t)
		base := startWSCoreAccounts(t, u, websockets, func(_ int, acct map[string]any) {
			acct["models"] = aliasPair("gpt-test", "gpt")
		}, "k")
		conn := dialResponses(t, base)
		for _, flag := range []struct{ model, want string }{
			{"gpt-forced", "gpt-forced"}, {"gpt-plain", "gpt-test"},
			{"gpt-forced(high)", "gpt-forced"}, {"gpt-plain(high)", "gpt-test"},
		} {
			turn := wsCreate("hi", "")
			turn["model"] = flag.model
			wantModels(t, "websocket "+flag.model, wsModels(t, conn, turn), flag.want)
			for _, c := range replyClients(flag.model) {
				if strings.HasPrefix(c.name, "responses") {
					wantModels(t, c.name+" "+flag.model, c.models(t, base), flag.want)
				}
			}
		}
	}
}

func TestForceMappingSetWhileRunning(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/forced", "1.0.0")
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest":    filepath.Join(pkg, "pluxy-extension.json"),
			"accounts":    []any{map[string]any{"id": "a", "models": []string{"fake-model"}}},
			"model_alias": []any{map[string]any{"name": "fake-model", "alias": "for-sign-ins", "force_mapping": true}},
		},
	})
	asked := func(model string) {
		t.Helper()
		c := clientReply{model, "/v1/chat/completions", `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`}
		wantModels(t, model, c.models(t, base), model)
	}

	rules := map[string]any{"extensions": map[string]any{"test/other": map[string]any{
		"model_alias": []any{map[string]any{"name": "fake-model", "alias": "listed", "force_mapping": true}}}}}
	if code := manage(t, base, http.MethodPatch, "/settings", rules, nil); code != http.StatusOK {
		t.Fatalf("PATCH /settings with force_mapping: status %d", code)
	}
	var settings struct {
		ModelNames map[string]struct {
			ModelAlias []struct {
				ForceMapping bool `json:"force_mapping"`
			} `json:"model_alias"`
		} `json:"extensions"`
	}
	manage(t, base, http.MethodGet, "/settings", nil, &settings)
	if rules := settings.ModelNames["test/other"].ModelAlias; len(rules) != 1 || !rules[0].ForceMapping {
		t.Errorf("GET /settings extensions: %+v", settings.ModelNames)
	}
	var login struct {
		Login struct{ ID, State string } `json:"login"`
	}
	manage(t, base, http.MethodPost, "/accounts", map[string]any{"id": "signed-in", "method": "browser"}, &login)
	manage(t, base, http.MethodPost, "/logins/"+login.Login.ID+"/input", map[string]any{
		"input": map[string]string{"redirect_url": "https://login.example.test/done?code=ok"}}, nil)
	for deadline := time.Now().Add(15 * time.Second); login.Login.State != "done"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the sign-in ended %q", login.Login.State)
		}
		manage(t, base, http.MethodGet, "/logins/"+login.Login.ID, nil, &login)
	}
	asked("for-sign-ins")

	if code := manage(t, base, http.MethodPatch, "/accounts/signed-in", map[string]any{
		"model_alias": []any{map[string]any{"name": "fake-model", "alias": "patched", "force_mapping": true}}}, nil); code != http.StatusOK {
		t.Fatalf("PATCH /accounts/signed-in with force_mapping: status %d", code)
	}
	asked("patched")

	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	if r := runCLI(t, env, "account", "set", "signed-in", `models=[{"name":"fake-model","alias":"by-cli","force_mapping":true}]`, "model_alias=null"); r.code != 0 {
		t.Fatalf("account set with force_mapping: %s", r)
	}
	asked("by-cli")
}

func wsModels(t *testing.T, c *websocket.Conn, msg map[string]any) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b, _ := json.Marshal(msg)
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	var out []string
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("reading the turn: %v", err)
		}
		out = append(out, modelFields(t, data)...)
		var m struct{ Type string }
		_ = json.Unmarshal(data, &m)
		switch m.Type {
		case "response.completed":
			return out
		case "response.incomplete", "response.failed", "error":
			t.Fatalf("turn ended with %s", data)
		}
	}
}

func reportingUpstream(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct{ Stream bool }
	_ = json.Unmarshal(body, &req)
	stream := req.Stream || strings.HasSuffix(r.URL.Path, ":streamGenerateContent")
	const model = `"model":"` + reportedModel + `"`
	const response = `"id":"resp_1","object":"response","created_at":1700000000,` + model
	const output = `[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hi","annotations":[]}]}]`
	const message = `"id":"msg_1","type":"message","role":"assistant",` + model
	var reply string
	var events []string
	switch {
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		const chunk = `{"id":"c1","object":"chat.completion.chunk","created":1700000000,` + model
		reply = `{"id":"c1","object":"chat.completion","created":1700000000,` + model + `,"choices":[{"index":0,"message":{"role":"assistant","content":"Hi"},"finish_reason":"stop"}]}`
		events = []string{
			chunk + `,"choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"},"finish_reason":null}]}`,
			chunk + `,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`[DONE]`,
		}
	case strings.HasSuffix(r.URL.Path, "/responses"):
		reply = `{` + response + `,"status":"completed","output":` + output + `}`
		events = []string{
			`{"type":"response.created","sequence_number":0,"response":{` + response + `,"status":"in_progress","output":[]}}`,
			`{"type":"response.output_text.delta","sequence_number":1,"output_index":0,"item_id":"msg_1","content_index":0,"delta":"Hi"}`,
			`{"type":"response.completed","sequence_number":2,"response":` + reply + `}`,
		}
	case strings.HasSuffix(r.URL.Path, "/messages"):
		reply = `{` + message + `,"content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`
		events = []string{
			`{"type":"message_start","message":{` + message + `,"content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		}
	case strings.HasSuffix(r.URL.Path, "/embeddings"):
		reply, stream = `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5]}],`+model+`}`, false
	case strings.Contains(r.URL.Path, "GenerateContent") || strings.Contains(r.URL.Path, ":generateContent"):
		reply = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Hi"}]},"finishReason":"STOP","index":0}],"modelVersion":"` + reportedModel + `","responseId":"r1"}`
		events = []string{reply}
	default:
		http.NotFound(w, r)
		return
	}
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, ev := range events {
		var typed struct{ Type string }
		if _ = json.Unmarshal([]byte(ev), &typed); typed.Type != "" {
			_, _ = io.WriteString(w, "event: "+typed.Type+"\n")
		}
		_, _ = io.WriteString(w, "data: "+ev+"\n\n")
	}
}
