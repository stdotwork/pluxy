package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

var publicID = regexp.MustCompile("^acc_[0-9a-f]{8}$")

type explainAccount struct {
	id, key  string
	priority int
}

func startExplainCore(t *testing.T, u *upstream, routing map[string]any, accounts ...explainAccount) string {
	t.Helper()
	var list []any
	for _, a := range accounts {
		list = append(list, map[string]any{
			"id":         a.id,
			"priority":   a.priority,
			"settings":   map[string]any{"base_url": u.URL + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": a.key},
		})
	}
	return runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        routing,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": list,
		},
	})
}

func publicIDs(t *testing.T, base string) (ids map[string]string, extension string) {
	t.Helper()
	code, b := mcall(t, base, managementKey, http.MethodGet, "/accounts", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /accounts: %d %s", code, b)
	}
	var raw struct {
		Accounts []map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	ids = map[string]string{}
	for _, a := range raw.Accounts {
		pid, _ := a["public_id"].(string)
		ids[a["id"].(string)] = pid
		extension, _ = a["extension"].(string)
	}
	return ids, extension
}

func rateLimited(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", "600")
	w.WriteHeader(http.StatusTooManyRequests)
	io.WriteString(w, `{"error":{"message":"UPSTREAM-SECRET-TEXT rate limit","type":"requests","code":"rate_limit_exceeded"}}`)
}

func TestRepliesNameTheAccount(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) == "sk-a" {
			rateLimited(w)
			return
		}
		okReply(w)
	}
	base := startExplainCore(t, u, map[string]any{"strategy": "fill-first"},
		explainAccount{id: "jane@example.com", key: "sk-a", priority: 1}, explainAccount{id: "work laptop", key: "sk-b"})
	ids, ext := publicIDs(t, base)
	for id, pid := range ids {
		if !publicID.MatchString(pid) || strings.Contains(pid, id) {
			t.Errorf("account %q has public ID %q, want acc_ and 8 hex digits", id, pid)
		}
	}
	if ids["jane@example.com"] == ids["work laptop"] {
		t.Fatalf("two accounts share the public ID %q", ids["work laptop"])
	}
	resp := post(t, context.Background(), base, clientKey, plainBody)
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	want := map[string]string{
		"X-Pluxy-Account":  ids["work laptop"],
		"X-Pluxy-Provider": ext,
		"X-Pluxy-Model":    "gpt-test",
		"X-Pluxy-Attempts": "2",
	}
	for h, v := range want {
		if got := resp.Header.Get(h); got != v || v == "" {
			t.Errorf("%s = %q, want %q", h, got, v)
		}
	}
	if resp.Header.Get("X-CPA-TRACE-ID") == "" {
		t.Error("the reply has no X-CPA-TRACE-ID")
	}
	for name, vs := range resp.Header {
		for _, v := range vs {
			if strings.Contains(v, "@") || strings.Contains(v, "jane") || strings.Contains(v, "laptop") {
				t.Errorf("header %s = %q holds an account's ID", name, v)
			}
		}
	}
}

func TestPublicAccountIDsSurviveRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	u := newUpstream(t)
	writeConfig(t, path, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{"id": "acct-one", "settings": map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": "sk-one"}}},
		},
	})
	bin := filepath.Join(binDir, "pluxy")
	var first string
	for i := range 2 {
		base, _, stop, err := startCoreStoppable(t, bin, "-config", path)
		if err != nil {
			t.Fatal(err)
		}
		ids, _ := publicIDs(t, base)
		stop()
		if i == 0 {
			first = ids["acct-one"]
			if !publicID.MatchString(first) {
				t.Fatalf("public ID %q", first)
			}
		} else if ids["acct-one"] != first {
			t.Errorf("public ID after a restart = %q, before %q", ids["acct-one"], first)
		}
	}
}

var explainFormats = []struct{ name, path, body string }{
	{"chat", "/v1/chat/completions", plainBody},
	{"messages", "/v1/messages", `{"model":"gpt-test","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`},
	{"gemini", "/v1beta/models/gpt-test:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
}

type explainBody struct {
	Error struct {
		Message string `json:"message"`
		Pluxy   *struct {
			Trace string `json:"trace"`
			Tried []struct {
				Account, Provider, Model, Result string
			} `json:"tried"`
			LeftOut []struct {
				Account, State, Until string
			} `json:"left_out"`
		} `json:"pluxy"`
	} `json:"error"`
}

func TestErrorSaysWhatWasTried(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) { rateLimited(w) }
	base := startExplainCore(t, u, nil, explainAccount{id: "acct-a", key: "sk-a"}, explainAccount{id: "acct-b", key: "sk-b"})
	ids, ext := publicIDs(t, base)
	for i, f := range explainFormats {
		resp := postPath(t, context.Background(), base, f.path, clientKey, f.body)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var b explainBody
		if err := json.Unmarshal(raw, &b); err != nil || b.Error.Pluxy == nil {
			t.Fatalf("%s: status %d, no error.pluxy in %s (%v)", f.name, resp.StatusCode, raw, err)
		}
		p := b.Error.Pluxy
		if strings.Contains(mustJSON(p), "UPSTREAM-SECRET-TEXT") {
			t.Errorf("%s: pluxy holds the upstream's words: %s", f.name, mustJSON(p))
		}
		if p.Trace == "" || p.Trace != resp.Header.Get("X-CPA-TRACE-ID") {
			t.Errorf("%s: pluxy.trace = %q, header %q", f.name, p.Trace, resp.Header.Get("X-CPA-TRACE-ID"))
		}
		var tried, left []string
		if i == 0 {
			for _, x := range p.Tried {
				if x.Provider != ext || x.Model != "gpt-test" || x.Result != "rate_limit" {
					t.Errorf("%s: tried %+v", f.name, x)
				}
				tried = append(tried, x.Account)
			}
			if len(p.LeftOut) != 0 {
				t.Errorf("%s: left_out = %+v, want none", f.name, p.LeftOut)
			}
			want := []string{ids["acct-a"], ids["acct-b"]}
			slices.Sort(tried)
			slices.Sort(want)
			if !slices.Equal(tried, want) {
				t.Errorf("%s: tried %v, want %v", f.name, tried, want)
			}
			continue
		}
		if len(p.Tried) != 0 {
			t.Errorf("%s: tried = %+v, want none", f.name, p.Tried)
		}
		for _, x := range p.LeftOut {
			until, err := time.Parse(time.RFC3339, x.Until)
			if x.State != "cooling" || err != nil || !until.After(time.Now()) {
				t.Errorf("%s: left_out %+v, want cooling with a time ahead", f.name, x)
			}
			left = append(left, x.Account)
		}
		slices.Sort(left)
		want := []string{ids["acct-a"], ids["acct-b"]}
		slices.Sort(want)
		if !slices.Equal(left, want) {
			t.Errorf("%s: left_out %v, want %v", f.name, left, want)
		}
	}
}

func TestBannedAccountIsNamedInTheError(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/messages" && r.Method == http.MethodPost {
			calls.Add(1)
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"type":"error","error":{"type":"permission_error","message":"Your account has been suspended."}}`)
			return
		}
		io.WriteString(w, `{"data":[{"type":"model","id":"claude-sonnet-4-5-20250929"}],"has_more":false}`)
	}))
	t.Cleanup(up.Close)
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
			"accounts": []any{map[string]any{"id": "me@example.com", "settings": map[string]any{"base_url": up.URL},
				"credential": map[string]any{"kind": "api_key", "api_key": "sk-ant-api-a"}}},
		},
	})
	ids, _ := publicIDs(t, base)
	const body = `{"model":"claude-sonnet-4-5-20250929","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`
	var last explainBody
	var raw []byte
	var status int
	for range 4 {
		resp := postPath(t, context.Background(), base, "/v1/messages", clientKey, body)
		raw, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		status = resp.StatusCode
		last = explainBody{}
		_ = json.Unmarshal(raw, &last)
		if last.Error.Pluxy == nil {
			t.Fatalf("status %d, no error.pluxy in %s", status, raw)
		}
	}
	if status != http.StatusForbidden || !strings.Contains(last.Error.Message, "pluxy took out every account that serves it") ||
		!strings.Contains(last.Error.Message, "pluxy checks again in ") || !strings.HasSuffix(last.Error.Message, "The provider said: Your account has been suspended.") {
		t.Errorf("after the ban: status %d, body %s, want the ban's 403, that pluxy took the account out, its next check and the provider's words", status, raw)
	}
	msg := wsCreate("hi", "")
	msg["model"] = "claude-sonnet-4-5-20250929"
	turn := wsTurn(t, dialResponses(t, base), msg)
	e, _ := turn["error"].(map[string]any)
	if text, _ := e["message"].(string); turn["type"] != "error" || turn["status"] != float64(status) || !strings.Contains(text, "pluxy took out every account that serves it") ||
		!strings.HasSuffix(text, "The provider said: Your account has been suspended.") {
		t.Errorf("after the ban, over a WebSocket: %v, want the status and text of the HTTP reply", turn)
	}
	p := last.Error.Pluxy
	if calls.Load() != 3 || len(p.Tried) != 0 || len(p.LeftOut) != 1 || p.LeftOut[0].State != "banned" || p.LeftOut[0].Account != ids["me@example.com"] {
		t.Errorf("after the ban: upstream calls %d, status %d, pluxy %s", calls.Load(), status, mustJSON(p))
	}
}

func TestExplainFalseLeavesOutHeadersAndMember(t *testing.T) {
	t.Parallel()
	for _, explain := range []bool{true, false} {
		for _, f := range explainFormats {
			for _, failing := range []bool{false, true} {
				u := newUpstream(t)
				u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
					if failing {
						rateLimited(w)
						return
					}
					okReply(w)
				}
				base := startExplainCore(t, u, map[string]any{"explain": explain}, explainAccount{id: "acct-a", key: "sk-a"})
				resp := postPath(t, context.Background(), base, f.path, clientKey, f.body)
				raw, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.Header.Get("X-CPA-TRACE-ID") == "" {
					t.Errorf("explain %v, %s, failing %v: no trace ID", explain, f.name, failing)
				}
				for _, h := range []string{"X-Pluxy-Account", "X-Pluxy-Provider", "X-Pluxy-Model", "X-Pluxy-Attempts"} {
					if (resp.Header.Get(h) != "") != explain {
						t.Errorf("explain %v, %s, failing %v: %s = %q", explain, f.name, failing, h, resp.Header.Get(h))
					}
				}
				if failing && strings.Contains(string(raw), "pluxy") != explain {
					t.Errorf("explain %v, %s: error body %s", explain, f.name, raw)
				}
			}
		}
	}
}

type routeReply struct {
	Model string `json:"model"`
	Order []struct {
		Account, Provider, Model string
	} `json:"order"`
	LeftOut []struct {
		Account, State, Until string
	} `json:"left_out"`
}

func TestRouteSaysWhatARequestWouldDo(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) == "sk-z" {
			rateLimited(w)
			return
		}
		okReply(w)
	}
	base := startExplainCore(t, u, map[string]any{"strategy": "fill-first"},
		explainAccount{id: "acct-x", key: "sk-x"}, explainAccount{id: "acct-y", key: "sk-y", priority: 5}, explainAccount{id: "acct-z", key: "sk-z", priority: 9})
	ids, ext := publicIDs(t, base)
	get := func() routeReply {
		t.Helper()
		code, b := mcall(t, base, managementKey, http.MethodGet, "/route?model=gpt-test", nil)
		var r routeReply
		if code != http.StatusOK || json.Unmarshal(b, &r) != nil {
			t.Fatalf("GET /route: %d %s", code, b)
		}
		return r
	}
	order := func(r routeReply) []string {
		var out []string
		for _, o := range r.Order {
			if o.Provider != ext || o.Model != "gpt-test" {
				t.Errorf("order entry %+v", o)
			}
			out = append(out, o.Account)
		}
		return out
	}
	if got, want := order(get()), []string{ids["acct-z"], ids["acct-y"], ids["acct-x"]}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if n, _ := u.received(); len(n) != 0 {
		t.Fatalf("GET /route sent %d requests upstream", len(n))
	}
	postOK(t, base, plainBody)
	before, _ := u.received()
	r := get()
	if got, want := order(r), []string{ids["acct-y"], ids["acct-x"]}; !slices.Equal(got, want) {
		t.Errorf("order after a block = %v, want %v", got, want)
	}
	if len(r.LeftOut) != 1 || r.LeftOut[0].Account != ids["acct-z"] || r.LeftOut[0].State != "cooling" || r.LeftOut[0].Until == "" {
		t.Errorf("left_out = %+v", r.LeftOut)
	}
	if after, _ := u.received(); len(after) != len(before) {
		t.Errorf("GET /route sent a request upstream")
	}
	res := runCLI(t, nil, "route", "gpt-test", "--url", base, "--key", managementKey)
	if res.code != 0 || !strings.Contains(res.stdout, "acct-y") || !strings.Contains(res.stdout, "acct-z") || !strings.Contains(res.stdout, "cooling down") {
		t.Errorf("pluxy route gpt-test: %s", res)
	}
}

func TestRouteNamesThePinAndARealRequestGoesFirstWhereItSays(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) { okReply(w) }
	base := startExplainCore(t, u, nil,
		explainAccount{id: "acct-a", key: "sk-a"}, explainAccount{id: "acct-b", key: "sk-b"}, explainAccount{id: "acct-c", key: "sk-c"})
	ids, _ := publicIDs(t, base)
	keys := map[string]string{ids["acct-a"]: "sk-a", ids["acct-b"]: "sk-b", ids["acct-c"]: "sk-c"}
	for range 4 {
		code, b := mcall(t, base, managementKey, http.MethodGet, "/route?model=gpt-test", nil)
		var r struct {
			Order []struct{ Account, Pick string } `json:"order"`
		}
		if code != http.StatusOK || json.Unmarshal(b, &r) != nil || len(r.Order) != 3 {
			t.Fatalf("GET /route: %d %s", code, b)
		}
		before := len(usedKeys(u))
		postOK(t, base, plainBody)
		if used := usedKeys(u); len(used) != before+1 || used[before] != keys[r.Order[0].Account] {
			t.Fatalf("the request went to %v, the route said %s first", used[before:], r.Order[0].Account)
		}
	}

	code, b := mcall(t, base, managementKey, http.MethodGet, "/route?model=gpt-test&account="+ids["acct-b"], nil)
	var r struct {
		Account string `json:"account"`
		Order   []struct{ Account, Pick string }
		LeftOut []struct{ Account, Reason, Rule string } `json:"left_out"`
	}
	if code != http.StatusOK || json.Unmarshal(b, &r) != nil {
		t.Fatalf("GET /route with a pin: %d %s", code, b)
	}
	if r.Account != ids["acct-b"] || len(r.Order) != 1 || r.Order[0].Account != ids["acct-b"] || r.Order[0].Pick != "pinned" || len(r.LeftOut) != 2 {
		t.Errorf("pinned route = %s", b)
	}
	for _, l := range r.LeftOut {
		if l.Reason != "not_pinned" || l.Rule != ids["acct-b"] {
			t.Errorf("left out %+v, want not_pinned", l)
		}
	}
	if code, b := mcall(t, base, managementKey, http.MethodGet, "/route?model=gpt-test&account=acc_00000000", nil); code != http.StatusNotFound {
		t.Errorf("an unknown account: %d %s, want 404", code, b)
	}
}

func TestPinAcceptsPublicID(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) { okReply(w) }
	base := startExplainCore(t, u, map[string]any{"strategy": "fill-first"},
		explainAccount{id: "acct-a", key: "sk-a"}, explainAccount{id: "acct-b", key: "sk-b"})
	ids, _ := publicIDs(t, base)
	req, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", strings.NewReader(plainBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+clientKey)
	req.Header.Set("X-Pluxy-Account", ids["acct-b"])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if keys := usedKeys(u); resp.StatusCode != http.StatusOK || !slices.Equal(keys, []string{"sk-b"}) {
		t.Errorf("status %d, upstream keys %v, want 200 and sk-b", resp.StatusCode, keys)
	}
}

func TestResponsesWebSocketHandshakeCarriesTraceID(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	base := startWSCore(t, u, true, "sk-a")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/v1/responses",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + clientKey}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if id := resp.Header.Get("X-CPA-TRACE-ID"); !regexp.MustCompile(`^\d{14}-[0-9a-f]{16}$`).MatchString(id) {
		t.Errorf("handshake trace ID = %q", id)
	}
}
