package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

type fakeOpenAIVideos struct {
	mu    sync.Mutex
	n     int
	owner map[string]string
	polls map[string]int
	seen  []string
}

func (f *fakeOpenAIVideos) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.seen
	f.seen = nil
	return out
}

var openAIVideoContent = []byte("\x00\x00\x00\x18ftypmp42\x00\xff\xfe")

func (f *fakeOpenAIVideos) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"sora-test","object":"model"}]}`)
		return
	}
	f.seen = append(f.seen, key+" "+r.Method+" "+r.URL.RequestURI())
	notFound := func(id string) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, `{"error":{"message":"Video %s not found","code":404}}`, id)
	}
	create := func() {
		f.n++
		id := fmt.Sprintf("job-%d", f.n)
		f.owner[id] = key
		w.WriteHeader(http.StatusAccepted)
		_, _ = fmt.Fprintf(w, `{"id":%q,"status":"pending","polling_url":"https://host.example/api/v1/videos/%s"}`, id, id)
	}
	segments := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
	switch {
	case r.Method == http.MethodPost && (r.URL.Path == "/v1/videos"):
		create()
	case r.Method == http.MethodPost && (r.URL.Path == "/v1/videos/edits" || r.URL.Path == "/v1/videos/extensions"):
		var in struct {
			Video struct {
				ID string `json:"id"`
			} `json:"video"`
		}
		if _ = json.Unmarshal(body, &in); f.owner[in.Video.ID] != key {
			notFound(in.Video.ID)
			return
		}
		create()
	case len(segments) < 2 || segments[0] != "videos":
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"detail":"Not Found"}`)
	case f.owner[segments[1]] != key:
		notFound(segments[1])
	case r.Method == http.MethodGet && len(segments) == 3 && segments[2] == "content":
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(openAIVideoContent)
	case r.Method == http.MethodGet && len(segments) == 2:
		f.polls[segments[1]]++
		status := "completed"
		if f.polls[segments[1]] < 3 {
			status = "in_progress"
		}
		if status == "completed" {
			_, _ = fmt.Fprintf(w, `{"id":%q,"status":%q,"unsigned_urls":["https://host.example/api/v1/videos/%s/content?index=0"]}`, segments[1], status, segments[1])
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"status":%q}`, segments[1], status)
	default:
		notFound(segments[1])
	}
}

func TestOpenAIVideoStaysOnItsAccount(t *testing.T) {
	t.Parallel()
	fake := &fakeOpenAIVideos{owner: map[string]string{}, polls: map[string]int{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	keys := map[string]string{"one": "made-up-sora-one", "two": "made-up-sora-two"}
	var accounts []any
	for _, id := range []string{"one", "two"} {
		accounts = append(accounts, map[string]any{"id": id, "models": []string{"sora-test"}, "priority": map[string]int{"one": 10, "two": 0}[id],
			"settings":   map[string]any{"base_url": srv.URL + "/v1", "wire_api": "chat"},
			"credential": map[string]any{"kind": "api_key", "api_key": keys[id]}})
	}
	cfg := map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension":      map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"), "accounts": accounts},
	}
	base := runCore(t, cfg)
	onTwo := func(what, request string) {
		t.Helper()
		if got := fake.take(); !slices.Equal(got, []string{keys["two"] + " " + request}) {
			t.Fatalf("%s: upstream got %v, want %q on account two's key", what, got, request)
		}
	}
	var job struct {
		ID           string   `json:"id"`
		Status       string   `json:"status"`
		PollingURL   string   `json:"polling_url"`
		UnsignedURLs []string `json:"unsigned_urls"`
	}

	status, header, body := resourceCall(t, base, http.MethodPost, "/v1/videos", "application/json", []byte(`{"model":"sora-test","prompt":"a lake"}`), "two")
	if status != http.StatusAccepted || json.Unmarshal(body, &job) != nil || job.ID == "" || job.PollingURL != base+"/v1/videos/"+job.ID {
		t.Fatalf("create: %d %s", status, body)
	}
	maker := header.Get("X-Pluxy-Account")
	pollingURL := job.PollingURL
	onTwo("create", "POST /v1/videos")
	for polls := 0; job.Status != "completed"; polls++ {
		status, header, body = resourceCall(t, base, http.MethodGet, strings.TrimPrefix(pollingURL, base), "", nil, "")
		if status != http.StatusOK || header.Get("X-Pluxy-Account") != maker || json.Unmarshal(body, &job) != nil || polls > 5 {
			t.Fatalf("poll: %d from %q: %s", status, header.Get("X-Pluxy-Account"), body)
		}
		onTwo("poll", "GET /v1/videos/"+job.ID)
	}
	if len(job.UnsignedURLs) != 1 || job.UnsignedURLs[0] != base+"/v1/videos/"+job.ID+"/content?index=0" {
		t.Fatalf("the completed job's unsigned_urls = %v, want its content through core", job.UnsignedURLs)
	}
	status, header, body = resourceCall(t, base, http.MethodGet, strings.TrimPrefix(job.UnsignedURLs[0], base), "", nil, "")
	if status != http.StatusOK || header.Get("Content-Type") != "video/mp4" || !bytes.Equal(body, openAIVideoContent) {
		t.Fatalf("content: %d %q %q", status, header.Get("Content-Type"), body)
	}
	onTwo("content", "GET /v1/videos/"+job.ID+"/content?index=0")
	for _, path := range []string{"/v1/videos/edits", "/v1/videos/extensions"} {
		status, _, body = resourceCall(t, base, http.MethodPost, path, "application/json", []byte(`{"prompt":"rain","video":{"id":"`+job.ID+`"}}`), "")
		if status != http.StatusAccepted {
			t.Fatalf("%s: %d %s", path, status, body)
		}
		onTwo(path, "POST "+path)
	}

	status, _, body = resourceCall(t, base, http.MethodGet, "/v1/videos/job-nowhere", "", nil, "")
	var missing struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if status != http.StatusNotFound || json.Unmarshal(body, &missing) != nil || missing.Error.Message != "Video job-nowhere not found" || missing.Error.Type != "invalid_request_error" {
		t.Fatalf("unknown video: %d %s", status, body)
	}
	if got := fake.take(); len(got) != 2 {
		t.Fatalf("unknown video asked %v, want both accounts", got)
	}
	var list mgmt.AccountsReply
	if code := manage(t, base, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK || len(list.Accounts) != 2 {
		t.Fatalf("account list: %d %+v", code, list)
	}
	for _, a := range list.Accounts {
		if a.Health.State != mgmt.HealthOK || a.CooldownUntil != nil {
			t.Errorf("after an unknown id, account %s is %+v (cooldown until %v)", a.ID, a.Health, a.CooldownUntil)
		}
	}
}
