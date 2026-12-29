package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	mgmt "github.com/stdotwork/pluxy/management"
)

type fakeStoredResponses struct {
	mu    sync.Mutex
	n     int
	owner map[string]string
	polls map[string]int
	seen  []string
}

func (f *fakeStoredResponses) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.seen
	f.seen = nil
	return out
}

func (f *fakeStoredResponses) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"gpt-test","object":"model"}]}`)
		return
	}
	f.seen = append(f.seen, key+" "+r.Method+" "+r.URL.Path)
	segments := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/responses":
		var req struct {
			Stream             bool   `json:"stream"`
			Background         bool   `json:"background"`
			Store              *bool  `json:"store"`
			PreviousResponseID string `json:"previous_response_id"`
		}
		_ = json.Unmarshal(body, &req)
		if req.PreviousResponseID != "" && f.owner[req.PreviousResponseID] != key {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":{"message":"Previous response with id '%s' not found.","type":"invalid_request_error","param":"previous_response_id","code":"previous_response_not_found"}}`, req.PreviousResponseID)
			return
		}
		f.n++
		id := fmt.Sprintf("resp_upstream%d", f.n)
		if req.Background || req.Store == nil || *req.Store {
			f.owner[id] = key
		}
		if req.Background {
			_, _ = fmt.Fprintf(w, `{"id":%q,"object":"response","created_at":1700000000,"status":"queued","background":true,"model":"gpt-test","output":[]}`, id)
			return
		}
		reply := fmt.Sprintf(`{"id":%q,"object":"response","created_at":1700000000,"status":"completed","model":"gpt-test",`+
			`"output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"done","annotations":[]}]}],`+
			`"usage":{"input_tokens":1,"input_tokens_details":{"cached_tokens":0},"output_tokens":1,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":2}}`, id)
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: response.created\ndata: "+`{"type":"response.created","sequence_number":0,"response":{"id":%q,"object":"response","created_at":1700000000,"status":"in_progress","model":"gpt-test","output":[]}}`+"\n\n", id)
			fmt.Fprintf(w, "event: response.completed\ndata: "+`{"type":"response.completed","sequence_number":1,"response":%s}`+"\n\n", reply)
			return
		}
		_, _ = io.WriteString(w, reply)
	case r.Method == http.MethodGet && len(segments) == 2 && segments[0] == "responses":
		id := segments[1]
		if f.owner[id] != key {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"error":{"message":"Response with id '%s' not found.","type":"invalid_request_error","param":null,"code":null}}`, id)
			return
		}
		f.polls[id]++
		status := "in_progress"
		if f.polls[id] > 1 {
			status = "completed"
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"object":"response","status":%q,"background":true,"model":"gpt-test","output":[]}`, id, status)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"detail":"Not Found"}`)
	}
}

func TestOpenAIStoredResponsesStayOnTheirAccount(t *testing.T) {
	t.Parallel()
	fake := &fakeStoredResponses{owner: map[string]string{}, polls: map[string]int{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	keys := map[string]string{"one": "made-up-responses-one", "two": "made-up-responses-two"}
	var accounts []any
	for _, id := range []string{"one", "two"} {
		accounts = append(accounts, map[string]any{"id": id, "models": []string{"gpt-test"}, "priority": map[string]int{"one": 10, "two": 0}[id],
			"settings":   map[string]any{"base_url": srv.URL + "/v1", "wire_api": "responses"},
			"credential": map[string]any{"kind": "api_key", "api_key": keys[id]}})
	}
	cfg := map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension":      map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"), "accounts": accounts},
	}
	base := runCore(t, cfg)
	onlyTwo := func(what string, want ...string) {
		t.Helper()
		got := fake.take()
		if len(got) != len(want) {
			t.Fatalf("%s: upstream got %v, want %v", what, got, want)
		}
		for i := range want {
			if got[i] != keys["two"]+" "+want[i] {
				t.Fatalf("%s: upstream got %v, want %v on account two's key", what, got, want)
			}
		}
	}
	readID := func(what string, status int, body []byte) string {
		t.Helper()
		var reply struct {
			ID string `json:"id"`
		}
		if status != http.StatusOK || json.Unmarshal(body, &reply) != nil || !strings.HasPrefix(reply.ID, "resp_upstream") {
			t.Fatalf("%s: %d %s, want the upstream's response id", what, status, body)
		}
		return reply.ID
	}

	status, _, body := resourceCall(t, base, http.MethodPost, "/v1/responses", "application/json", []byte(`{"model":"gpt-test","input":"hi"}`), "two")
	stored := readID("the first turn", status, body)
	onlyTwo("the first turn", "POST /v1/responses")
	next := `{"model":"gpt-test","previous_response_id":"` + stored + `","input":"more"}`
	status, _, body = resourceCall(t, base, http.MethodPost, "/v1/responses", "application/json", []byte(next), "")
	readID("the continuation", status, body)
	onlyTwo("the continuation", "POST /v1/responses")

	for _, stream := range []bool{false, true} {
		previous := ""
		for turn, pin := range []string{"two", ""} {
			input := map[string]any{"model": "gpt-test(high)", "stream": stream, "input": "hi"}
			if turn > 0 {
				input["previous_response_id"] = previous
			}
			raw, _ := json.Marshal(input)
			status, _, reply := resourceCall(t, base, http.MethodPost, "/v1/responses", "application/json", raw, pin)
			what := fmt.Sprintf("suffixed turn %d, stream %t", turn+1, stream)
			if stream {
				events := sseData(t, string(reply))
				if status != http.StatusOK || len(events) == 0 || events[len(events)-1]["type"] != "response.completed" {
					t.Fatalf("%s: %d %s", what, status, reply)
				}
				reply, _ = json.Marshal(events[len(events)-1]["response"])
			}
			previous = readID(what, status, reply)
			wantModels(t, what, modelFields(t, reply), "gpt-test")
			onlyTwo(what, "POST /v1/responses")
		}
	}

	status, _, body = resourceCall(t, base, http.MethodPost, "/v1/responses", "application/json", []byte(`{"model":"gpt-test","background":true,"input":"hi"}`), "two")
	queued := readID("the background create", status, body)
	if !strings.Contains(string(body), `"status":"queued"`) {
		t.Fatalf("the background create answered %s, want the upstream's queued response", body)
	}
	onlyTwo("the background create", "POST /v1/responses")
	for poll := 1; ; poll++ {
		status, _, body = resourceCall(t, base, http.MethodGet, "/v1/responses/"+queued, "", nil, "")
		if status != http.StatusOK {
			t.Fatalf("poll %d: %d %s", poll, status, body)
		}
		onlyTwo(fmt.Sprintf("poll %d", poll), "GET /v1/responses/"+queued)
		if strings.Contains(string(body), `"status":"completed"`) {
			break
		}
		if poll == 3 {
			t.Fatalf("the background response never completed: %s", body)
		}
	}

	fresh := runCore(t, cfg)
	status, _, body = resourceCall(t, fresh, http.MethodPost, "/v1/responses", "application/json", []byte(next), "")
	readID("a continuation a fresh core does not know", status, body)
	if got := fake.take(); len(got) != 2 || got[0] != keys["one"]+" POST /v1/responses" || got[1] != keys["two"]+" POST /v1/responses" {
		t.Fatalf("a continuation a fresh core does not know went to %v, want one, then two", got)
	}
	var list mgmt.AccountsReply
	if code := manage(t, fresh, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK || len(list.Accounts) != 2 {
		t.Fatalf("account list: %d %+v", code, list)
	}
	for _, a := range list.Accounts {
		if a.Health.State != mgmt.HealthOK || a.CooldownUntil != nil {
			t.Errorf("after the fallback, account %s is %+v (cooldown until %v)", a.ID, a.Health, a.CooldownUntil)
		}
	}
}
