package xaitest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/wirecase"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

type Request struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   []byte
}

type Server struct {
	*httptest.Server

	Generate         func(w http.ResponseWriter, r *http.Request, req Request)
	Media            func(w http.ResponseWriter, r *http.Request, req Request)
	Compact          func(w http.ResponseWriter, r *http.Request, req Request)
	DenyDevice       bool
	TokenDown        bool
	Billing          func(w http.ResponseWriter, r *http.Request)
	Answer           func(w http.ResponseWriter, r *http.Request) bool
	MinClientVersion string
	TeamBlocked      bool
	VideoPending     int

	ListModels   bool
	ModelsStatus int

	mu             sync.Mutex
	n              int
	keys           map[string]bool
	refresh        map[string]bool
	devices        map[string]*device
	requests       []Request
	models         int
	lists          []Request
	videos         map[string]*videoJob
	videoDownloads []Request
}

var VideoBytes = []byte("\x00\x00\x00\x18ftypmp42\x00xaitest-video")

type videoJob struct {
	key, model string
	polls      int
}

type device struct {
	user     string
	approved bool
}

const Email = "grok-user@example.com"

func New(t testing.TB) *Server {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	s := &Server{keys: map[string]bool{}, refresh: map[string]bool{}, devices: map[string]*device{}, videos: map[string]*videoJob{}}
	s.Server = httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(s.serve)))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) Settings() json.RawMessage {
	b, _ := json.Marshal(map[string]string{"base_url": s.URL + "/v1", "auth_issuer": s.URL})
	return b
}

func (s *Server) Key() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	k := fmt.Sprintf("xaitest-key-%d", s.n)
	s.keys[k] = true
	return k
}

func (s *Server) Grant() (access, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grant()
}

func (s *Server) grant() (string, string) {
	s.n++
	a, r := fmt.Sprintf("xaitest-access-%d", s.n), fmt.Sprintf("xaitest-refresh-%d", s.n)
	s.keys[a], s.refresh[r] = true, true
	return a, r
}

func (s *Server) Approve(userCode string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.devices {
		if d.user == userCode {
			d.approved = true
			return true
		}
	}
	return false
}

func (s *Server) Revoke(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.keys, key)
}

func (s *Server) ModelRequests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.models
}

func (s *Server) ListRequests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.lists...)
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) VideoDownloads() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.videoDownloads...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if s.Answer != nil && s.Answer(w, r) {
		return
	}
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/video-files/"):
		s.mu.Lock()
		s.videoDownloads = append(s.videoDownloads, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone()})
		s.mu.Unlock()
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(VideoBytes)
		return
	case r.URL.Path == "/.well-known/openid-configuration":
		writeJSON(w, http.StatusOK, map[string]string{"issuer": s.URL, "device_authorization_endpoint": s.URL + "/oauth2/device/code", "token_endpoint": s.URL + "/oauth2/token"})
		return
	case r.URL.Path == "/oauth2/device/code" && r.Method == http.MethodPost:
		_ = r.ParseForm()
		if r.PostForm.Get("client_id") == "" || !strings.Contains(r.PostForm.Get("scope"), "grok-cli:access") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
			return
		}
		s.mu.Lock()
		s.n++
		dc, uc := fmt.Sprintf("xaitest-device-%d", s.n), fmt.Sprintf("GROK-%04d", s.n)
		s.devices[dc] = &device{user: uc}
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"device_code": dc, "user_code": uc, "verification_uri": s.URL + "/device",
			"verification_uri_complete": s.URL + "/device?user_code=" + uc, "expires_in": 600, "interval": 1})
		return
	case r.URL.Path == "/oauth2/token" && r.Method == http.MethodPost:
		s.token(w, r)
		return
	}
	if r.Method == http.MethodGet && (r.URL.Path == "/v1/models" || s.ListModels && modelListPaths[r.URL.Path]) {
		key, _ := wirecase.Bearer(r.Header.Get("Authorization"))
		s.mu.Lock()
		if r.URL.Path == "/v1/models" {
			s.models++
		}
		s.lists = append(s.lists, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone()})
		ok := s.keys[key]
		s.mu.Unlock()
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"code": "Client specified an invalid argument", "error": "Incorrect API key provided."})
			return
		}
		if s.ModelsStatus != 0 {
			writeJSON(w, s.ModelsStatus, map[string]any{"code": "models-unavailable", "error": "the model list is not available"})
			return
		}
		if !s.ListModels {
			writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": []map[string]any{{"id": "grok-test", "object": "model"}, {"id": "grok-4.7", "object": "model"}}})
			return
		}
		writeRaw(w, modelListBody(r))
		return
	}
	billing := r.Method == http.MethodGet && (r.URL.Path == "/v1/billing" || r.URL.Path == "/v1/user" || r.URL.Path == "/v1/settings" || r.URL.Path == "/v1/me")
	video := strings.HasPrefix(r.URL.Path, "/v1/videos/")
	media := r.Method == http.MethodPost && mediaPaths[r.URL.Path]
	responses := r.Method == http.MethodPost && (r.URL.Path == "/v1/responses" || r.URL.Path == "/v1/responses/compact")
	if !billing && !video && !media && !responses {
		http.NotFound(w, r)
		return
	}
	key, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	s.mu.Lock()
	ok := s.keys[key]
	s.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"code": "Client specified an invalid argument", "error": "Incorrect API key provided."})
		return
	}
	req := Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone()}
	req.Body, _ = io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	if s.tooOld(r) {
		writeJSON(w, http.StatusUpgradeRequired, map[string]any{"code": "Upgrade required", "error": "Please update Grok to " + s.MinClientVersion + " or newer."})
		return
	}
	if video {
		s.video(w, r, key, req)
		return
	}
	if billing {
		if s.Billing != nil {
			s.Billing(w, r)
			return
		}
		switch {
		case r.URL.Path == "/v1/me":
			writeJSON(w, http.StatusOK, map[string]any{"user_id": "user-1", "team_id": "team-1", "zdr_status": "no_zdr", "team_blocked": s.TeamBlocked,
				"oauth": map[string]string{"client_id": "client-1"}})
		case r.URL.Path == "/v1/settings" && s.MinClientVersion != "":
			writeJSON(w, http.StatusOK, map[string]any{"subscription_tier_display": "SuperGrok", "force_update": true, "min_client_version": s.MinClientVersion})
		case r.URL.Path == "/v1/billing" && r.URL.Query().Get("format") == "credits":
			writeRaw(w, CreditsBody)
		case r.URL.Path == "/v1/billing":
			writeRaw(w, BillingBody)
		case r.URL.Path == "/v1/user":
			writeRaw(w, UserBody)
		default:
			writeRaw(w, SettingsBody)
		}
		return
	}
	if media {
		if s.Media != nil {
			s.Media(w, r, req)
			return
		}
		mediaReply(w, r, req)
		return
	}
	if r.URL.Path == "/v1/responses/compact" {
		s.compact(w, r, req)
		return
	}
	if bytes.Contains(req.Body, []byte(`"compaction_trigger"`)) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "Client specified an invalid argument", "error": "unsupported input item type: compaction_trigger"})
		return
	}
	if s.Generate != nil {
		s.Generate(w, r, req)
		return
	}
	var in struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(req.Body, &in)
	if in.Stream {
		StreamText(w, "Hel", "lo")
		return
	}
	JSONText(w, "Hello")
}

const CompactionContent = "xaitest-opaque-compaction"

func (s *Server) compact(w http.ResponseWriter, r *http.Request, req Request) {
	if s.Compact != nil {
		s.Compact(w, r, req)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": "cmp_xaitest", "object": "response.compaction", "created_at": 1700000000, "model": "grok-test",
		"output": []any{map[string]any{"id": "cmp_xaitest_1", "type": "compaction", "encrypted_content": CompactionContent}},
		"usage":  map[string]any{"input_tokens": 144, "output_tokens": 12, "total_tokens": 156}})
}

func (s *Server) video(w http.ResponseWriter, r *http.Request, key string, req Request) {
	kind := strings.TrimPrefix(r.URL.Path, "/v1/videos/")
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && (kind == "generations" || kind == "edits" || kind == "extensions"):
		var in struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(req.Body, &in)
		s.n++
		id := fmt.Sprintf("xaitest-video-%d", s.n)
		s.videos[id] = &videoJob{key: key, model: in.Model}
		writeJSON(w, http.StatusOK, map[string]string{"request_id": id})
	case r.Method == http.MethodGet:
		job := s.videos[kind]
		if job == nil || job.key != key {
			writeJSON(w, http.StatusNotFound, map[string]string{"code": "not-found", "error": "video request " + kind + " not found"})
			return
		}
		job.polls++
		if job.polls <= s.VideoPending {
			writeJSON(w, http.StatusOK, map[string]any{"status": "pending", "progress": 100 * job.polls / (s.VideoPending + 1), "model": job.model})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "done", "progress": 100, "model": job.model,
			"video": map[string]any{"url": s.URL + "/video-files/" + kind + ".mp4", "duration": 8, "respect_moderation": true}})
	default:
		http.NotFound(w, r)
	}
}

var mediaPaths = map[string]bool{"/v1/images/generations": true, "/v1/images/edits": true, "/v1/tts": true, "/v1/stt": true, "/v1/embeddings": true}

const ImageB64 = "aW1hZ2UtYnl0ZXM="

var AudioContentTypes = map[string]string{"mp3": "audio/mpeg", "wav": "audio/wav", "pcm": "audio/pcm", "mulaw": "audio/basic", "alaw": "audio/alaw"}

func AudioBytes(codec string) string { return "xaitest-audio:" + codec }

const TranscriptBody = `{"text":"hello from xaitest","language":"en","duration":1.5,"words":[{"text":"hello","start":0,"end":0.5},{"text":"from","start":0.5,"end":0.9},{"text":"xaitest","start":0.9,"end":1.5}]}`

func mediaReply(w http.ResponseWriter, r *http.Request, req Request) {
	switch r.URL.Path {
	case "/v1/embeddings":
		embeddingsReply(w, req)
		return
	case "/v1/tts":
		var in struct {
			OutputFormat struct {
				Codec string `json:"codec"`
			} `json:"output_format"`
		}
		_ = json.Unmarshal(req.Body, &in)
		codec := in.OutputFormat.Codec
		if codec == "" {
			codec = "mp3"
		}
		w.Header().Set("Content-Type", AudioContentTypes[codec])
		io.WriteString(w, AudioBytes(codec))
	case "/v1/stt":
		writeRaw(w, TranscriptBody)
	default:
		var in struct {
			ResponseFormat string `json:"response_format"`
		}
		_ = json.Unmarshal(req.Body, &in)
		item := map[string]any{"b64_json": ImageB64, "mime_type": "image/png"}
		if in.ResponseFormat == "url" {
			item = map[string]any{"url": "https://imgen.example/xaitest.png", "mime_type": "image/png"}
		}
		writeJSON(w, http.StatusOK, map[string]any{"created": 1700000000, "data": []any{item},
			"usage": map[string]any{"input_tokens": 12, "output_tokens": 1290, "total_tokens": 1302, "cost_in_usd_ticks": 200000000}})
	}
}

func (s *Server) tooOld(r *http.Request) bool {
	v := r.Header.Get("x-grok-client-version")
	if s.MinClientVersion == "" || v == "" || r.URL.Path == "/v1/settings" {
		return false
	}
	have, want := strings.Split(v, "."), strings.Split(s.MinClientVersion, ".")
	for i := range max(len(have), len(want)) {
		h, w := 0, 0
		if i < len(have) {
			h, _ = strconv.Atoi(have[i])
		}
		if i < len(want) {
			w, _ = strconv.Atoi(want[i])
		}
		if h != w {
			return h < w
		}
	}
	return false
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if s.TokenDown {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	f := r.PostForm
	s.mu.Lock()
	defer s.mu.Unlock()
	switch f.Get("grant_type") {
	case "urn:ietf:params:oauth:grant-type:device_code":
		d := s.devices[f.Get("device_code")]
		switch {
		case d == nil:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		case s.DenyDevice:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "access_denied"})
		case !d.approved:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "authorization_pending"})
		default:
			delete(s.devices, f.Get("device_code"))
			a, rt := s.grant()
			writeJSON(w, http.StatusOK, map[string]any{"access_token": a, "refresh_token": rt, "id_token": idToken(), "token_type": "Bearer", "expires_in": 3600})
		}
	case "refresh_token":
		if !s.refresh[f.Get("refresh_token")] || f.Get("client_id") == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant", "error_description": "refresh token is invalid"})
			return
		}
		delete(s.refresh, f.Get("refresh_token"))
		a, rt := s.grant()
		writeJSON(w, http.StatusOK, map[string]any{"access_token": a, "refresh_token": rt, "token_type": "Bearer", "expires_in": 3600})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
	}
}

func idToken() string {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return enc(map[string]string{"alg": "none"}) + "." + enc(map[string]string{"sub": "user-1", "email": Email}) + ".x"
}

const (
	CreditsBody = `{"config":{"currentPeriod":{"type":"BILLING_PERIOD_TYPE_WEEKLY","start":"2026-11-02T00:00:00Z","end":"2026-11-09T00:00:00Z"},` +
		`"creditUsagePercent":42.5,"productUsage":[{"product":"grok-build","usagePercent":30}]}}`
	BillingBody = `{"config":{"monthlyLimit":{"val":"15000"},"used":{"val":"16000"},"onDemandCap":{"val":"5000"},` +
		`"prepaidBalance":{"val":"2500"},"billingPeriodStart":"2026-11-01T00:00:00Z","billingPeriodEnd":"2026-12-01T00:00:00Z"}}`
	UserBody     = `{"subscriptionTier":"SuperGrokPro"}`
	SettingsBody = `{"subscription_tier_display":"SuperGrok"}`
)

var Usage = map[string]int{"input_tokens": 11, "output_tokens": 7, "total_tokens": 18}

func StreamText(w http.ResponseWriter, pieces ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	resp := map[string]any{"id": "resp_xaitest", "object": "response", "created_at": 1700000000, "status": "in_progress", "model": "grok-test", "output": []any{}, "usage": nil}
	event(w, "response.created", map[string]any{"type": "response.created", "sequence_number": 0, "response": resp})
	event(w, "response.output_item.added", map[string]any{"type": "response.output_item.added", "sequence_number": 1, "output_index": 0,
		"item": map[string]any{"id": "msg_xaitest", "type": "message", "status": "in_progress", "role": "assistant", "content": []any{}}})
	text := ""
	for i, p := range pieces {
		text += p
		event(w, "response.output_text.delta", map[string]any{"type": "response.output_text.delta", "sequence_number": 2 + i, "item_id": "msg_xaitest",
			"output_index": 0, "content_index": 0, "delta": p})
	}
	item := messageItem(text)
	event(w, "response.output_item.done", map[string]any{"type": "response.output_item.done", "sequence_number": 2 + len(pieces), "output_index": 0, "item": item})
	resp["status"], resp["output"], resp["usage"] = "completed", []any{item}, Usage
	event(w, "response.completed", map[string]any{"type": "response.completed", "sequence_number": 3 + len(pieces), "response": resp})
}

func JSONText(w http.ResponseWriter, text string) {
	writeJSON(w, http.StatusOK, map[string]any{"id": "resp_xaitest", "object": "response", "created_at": 1700000000, "status": "completed",
		"model": "grok-test", "output": []any{messageItem(text)}, "usage": Usage})
}

func messageItem(text string) map[string]any {
	return map[string]any{"id": "msg_xaitest", "type": "message", "status": "completed", "role": "assistant",
		"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}}
}

func event(w io.Writer, name string, data any) {
	b, _ := json.Marshal(data)
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
}

func writeRaw(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, body)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func embeddingsReply(w http.ResponseWriter, req Request) {
	var in struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input"`
	}
	_ = json.Unmarshal(req.Body, &in)
	var texts []string
	if json.Unmarshal(in.Input, &texts) != nil {
		var one string
		if json.Unmarshal(in.Input, &one) != nil || one == "" {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"code": "Client specified an invalid argument", "error": "input must be a non-empty string or a list of strings"})
			return
		}
		texts = []string{one}
	}
	data := []map[string]any{}
	tokens := 0
	for i, t := range texts {
		tokens += len(strings.Fields(t))
		data = append(data, map[string]any{"index": i, "object": "embedding", "embedding": []float64{float64(len(t)), 0.25, -0.5}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "model": in.Model, "data": data,
		"usage": map[string]int{"prompt_tokens": tokens, "total_tokens": tokens}})
}
