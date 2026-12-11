package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
)

type extensionSaw struct {
	Model  string `json:"model"`
	Suffix string `json:"thinking_suffix"`
	Effort string `json:"reasoning_effort"`
	Body   struct {
		Model string `json:"model"`
	} `json:"body"`
}

func askEcho(t *testing.T, base, model string) (saw extensionSaw, header string) {
	t.Helper()
	resp := post(t, context.Background(), base, clientKey, `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var body struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || resp.StatusCode != http.StatusOK || len(body.Choices) != 1 {
		t.Fatalf("%s: status %d, %v: %s", model, resp.StatusCode, err, raw)
	}
	text := body.Choices[0].Message.Content
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&saw); err != nil {
		saw.Model = text
	}
	return saw, resp.Header.Get("X-Pluxy-Model")
}

func TestThinkingSuffixesInModelNames(t *testing.T) {
	base := startTestextCore(t, nil, map[string]any{"id": "a", "models": []any{
		map[string]any{"name": "request-echo(low)", "alias": "fast"},
		map[string]any{"name": "request-echo", "alias": "pro(high)"},
		map[string]any{"name": "fake-model", "alias": "pro"},
	}})
	echoed := func(suffix, effort string) extensionSaw {
		s := extensionSaw{Model: "request-echo", Suffix: suffix, Effort: effort}
		s.Body.Model = "request-echo"
		return s
	}
	for _, c := range []struct {
		model string
		want  extensionSaw
	}{
		{"fast", echoed("low", "low")},
		{"fast(high)", echoed("low", "low")},
		{"pro(high)", echoed("high", "high")},
		{"pro(HIGH)", echoed("high", "high")},
	} {
		saw, header := askEcho(t, base, c.model)
		if saw != c.want || header != "request-echo" {
			t.Errorf("%s: the extension got %+v and X-Pluxy-Model is %q, want %+v and request-echo", c.model, saw, header, c.want)
		}
	}
	for _, model := range []string{"pro", "pro(low)"} {
		if _, header := askEcho(t, base, model); header != "fake-model" {
			t.Errorf("%s was served by %q, want fake-model (the bare alias)", model, header)
		}
	}
	if got, want := listModels(t, base), []string{"fast", "pro", "pro(high)"}; !slices.Equal(got, want) {
		t.Errorf("GET /v1/models lists %v, want %v", got, want)
	}

	c := &mcore{base: base}
	events, _ := c.waitUsageEvents(t, 6)
	for _, e := range events {
		if e.Model == "fast" && e.UpstreamModel != "request-echo" {
			t.Errorf("usage records %q as the upstream model of fast, want request-echo", e.UpstreamModel)
		}
	}

	var test struct {
		Result struct {
			OK    bool   `json:"ok"`
			Reply string `json:"reply"`
		} `json:"result"`
	}
	raw := c.expect(t, http.StatusOK, http.MethodPost, "/accounts/a/test", map[string]any{"model": "request-echo(low)"})
	if err := json.Unmarshal(raw, &test); err != nil || !test.Result.OK {
		t.Fatalf("test reply %s: %v", raw, err)
	}
	var saw extensionSaw
	if err := json.NewDecoder(strings.NewReader(test.Result.Reply)).Decode(&saw); err != nil || saw.Model != "request-echo" || saw.Suffix != "low" {
		t.Errorf("an account test of request-echo(low) reached the extension as %s, %v", test.Result.Reply, err)
	}
}

func TestResponsesReplyEchoesTheModelAsAsked(t *testing.T) {
	base := startTestextCore(t, nil, map[string]any{"id": "a", "models": []any{
		map[string]any{"name": "request-echo", "alias": "pro"},
	}})
	for _, c := range []struct {
		asked  string
		stream bool
		want   string
	}{
		{"pro(high)", false, "pro(high)"},
		{"pro(HIGH)", false, "pro(high)"},
		{"pro", false, "pro"},
		{"pro(high)", true, "pro(high)"},
		{"pro", true, "pro"},
	} {
		body := `{"model":"` + c.asked + `","stream":` + strconv.FormatBool(c.stream) + `,"input":"hi"}`
		resp := postPath(t, context.Background(), base, "/v1/responses", clientKey, body)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d: %s", c.asked, resp.StatusCode, raw)
		}
		if !c.stream {
			var reply struct {
				Model string `json:"model"`
			}
			if err := json.Unmarshal(raw, &reply); err != nil || reply.Model != c.want {
				t.Errorf("%s: the reply names the model %q (%v), want %q", c.asked, reply.Model, err, c.want)
			}
			continue
		}
		var named []string
		for line := range strings.Lines(string(raw)) {
			data, ok := strings.CutPrefix(line, "data: ")
			if !ok {
				continue
			}
			var ev struct {
				Response struct {
					Model string `json:"model"`
				} `json:"response"`
			}
			if json.Unmarshal([]byte(data), &ev) == nil && ev.Response.Model != "" {
				named = append(named, ev.Response.Model)
			}
		}
		if len(named) == 0 || slices.ContainsFunc(named, func(m string) bool { return m != c.want }) {
			t.Errorf("%s streamed: the events name the models %q, want %q in each", c.asked, named, c.want)
		}
	}
}

func TestUpstreamSuffixOnResponsesWebSocket(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T, upstreamURL string, websockets bool) string {
		return runCore(t, map[string]any{
			"listen":         "127.0.0.1:0",
			"client_keys":    []string{clientKey},
			"management_key": managementKeyHash,
			"extension": map[string]any{
				"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
				"accounts": []any{map[string]any{
					"id":         "acct-suffix",
					"models":     []any{map[string]any{"name": "gpt-test(low)", "alias": "my-gpt"}},
					"settings":   map[string]any{"base_url": upstreamURL + "/v1", "websockets": websockets},
					"credential": map[string]any{"kind": "api_key", "api_key": "sk-suffix"},
				}},
			},
		})
	}
	check := func(t *testing.T, sent []map[string]any) {
		t.Helper()
		if len(sent) != 2 {
			t.Fatalf("upstream saw %d requests, want 2", len(sent))
		}
		for i, m := range sent {
			model, _ := at(m, "model")
			effort, _ := at(m, "reasoning.effort")
			if model != "gpt-test" || effort != "low" {
				t.Errorf("turn %d reached the upstream as model %v, reasoning.effort %v; want gpt-test and low", i+1, model, effort)
			}
		}
	}
	turns := func(t *testing.T, base string) {
		t.Helper()
		c := dialResponses(t, base)
		first := wsCreate("one", "")
		first["model"] = "my-gpt(high)"
		reply := wsTurn(t, c, first)
		if reply["type"] != "response.completed" {
			t.Fatalf("the first turn ended with %v", reply)
		}
		second := wsCreate("two", responseID(reply))
		second["model"] = "my-gpt"
		if m := wsTurn(t, c, second); m["type"] != "response.completed" {
			t.Fatalf("the second turn ended with %v", m)
		}
	}
	t.Run("turn sent as HTTP", func(t *testing.T) {
		u := newWSUpstream(t)
		turns(t, start(t, u.URL, false))
		u.mu.Lock()
		defer u.mu.Unlock()
		check(t, u.posts)
	})
	t.Run("turn on an upstream session", func(t *testing.T) {
		u := newPayloadWSUpstream(t)
		turns(t, start(t, u.URL, true))
		_, got := u.received(t)
		check(t, got)
	})
}

func TestServiceNamingRulesOnConfigAccounts(t *testing.T) {
	account := func(id, prefix string, credential map[string]any) map[string]any {
		a := map[string]any{"id": id, "prefix": prefix}
		if credential != nil {
			a["credential"] = credential
		}
		return a
	}
	signedIn := map[string]any{"login": 1}
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        map[string]any{"force_model_prefix": true},
		"extension": map[string]any{
			"manifest": filepath.Join(testPackageID(t, "test/config-naming", "1.0.0"), "pluxy-extension.json"),
			"accounts": []any{
				account("sub", "s", map[string]any{"kind": "oauth", "access_token": "made-up-token", "data": signedIn}),
				account("key", "k", map[string]any{"kind": "api_key", "api_key": "made-up-key", "data": signedIn}),
			},
			"model_alias":     []any{map[string]any{"name": "fake-model", "alias": "service-name", "display_name": "Service Name"}},
			"excluded_models": []string{"server-*", "account-*"},
		},
	})
	want := []string{"k/account-closed", "k/fake-model", "k/rate-limited", "k/server-error", "s/rate-limited", "s/service-name"}
	got := listModels(t, base)
	for deadline := time.Now().Add(10 * time.Second); !slices.Equal(got, want) && time.Now().Before(deadline); got = listModels(t, base) {
		time.Sleep(100 * time.Millisecond)
	}
	if !slices.Equal(got, want) {
		t.Errorf("models = %v, want %v: the service's rules apply to the sign-in account only", got, want)
	}
	if _, header := askEcho(t, base, "s/service-name"); header != "fake-model" {
		t.Errorf("s/service-name was served by %q, want fake-model", header)
	}
	c := &mcore{base: base}
	var reply struct {
		Models []struct {
			ID    string   `json:"id"`
			Names []string `json:"names"`
		} `json:"models"`
	}
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/accounts/sub/models", nil), &reply); err != nil {
		t.Fatal(err)
	}
	for _, m := range reply.Models {
		if m.ID == "fake-model" && !slices.Equal(m.Names, []string{"s/service-name"}) {
			t.Errorf("GET /accounts/sub/models names fake-model %v, want [s/service-name]", m.Names)
		}
	}
}

func TestModelsEntryDisplayName(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	var l loginReply
	if code := manage(t, base, "POST", "/accounts", map[string]any{
		"id": "sub", "method": "api_key", "input": map[string]string{"api_key": srv.IssueToken("text")},
		"settings": map[string]string{"base_url": srv.URL},
	}, &l); code != http.StatusAccepted {
		t.Fatalf("starting the API key login: status %d, %+v", code, l.Login)
	}
	waitLogin(t, base, l)
	set := runCLI(t, []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey},
		"account", "set", "sub", `models=[{"name":"m1","alias":"one","display_name":"The First"}]`)
	if set.code != 0 {
		t.Fatalf("pluxy account set: %s", set)
	}

	for _, list := range []struct {
		path    string
		headers []string
		want    string
	}{
		{"/v1/models", []string{"Anthropic-Version", "2023-06-01"}, `"display_name":"The First"`},
		{"/v1beta/models", nil, `"displayName":"The First"`},
		{"/v0/management/models", []string{"Authorization", "Bearer " + managementKey}, `"display_name":"The First"`},
	} {
		req, _ := http.NewRequest(http.MethodGet, base+list.path, nil)
		req.Header.Set("Authorization", "Bearer "+clientKey)
		for i := 0; i < len(list.headers); i += 2 {
			req.Header.Set(list.headers[i], list.headers[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(string(raw), list.want) {
			t.Errorf("GET %s: status %d, want %s in %s", list.path, resp.StatusCode, list.want, raw)
		}
	}
}
