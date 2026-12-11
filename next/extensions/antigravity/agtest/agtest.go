package agtest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/wirecase"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

const Email = "user@example.com"

const Project = "agtest-project"

const ImageData = "/9j/2Q=="

type Request struct {
	Path   string
	Header http.Header
	Body   []byte
}

type Server struct {
	*httptest.Server

	Generate      func(w http.ResponseWriter, r *http.Request, req Request)
	DenyBrowser   bool
	TokenDown     bool
	NoProject     bool
	OnboardPolls  int
	QuotaSummary  string
	QuotaStatus   int
	PaidTier      string
	ProfileStatus int
	Answer        func(w http.ResponseWriter, r *http.Request) bool
	Models        map[string]map[string]any
	ModelsReply   string
	TotalTokens   int64
	ClaimStatus   int
	ClaimReply    string

	mu       sync.Mutex
	n        int
	codes    map[string]code
	forms    []url.Values
	access   map[string]bool
	refresh  map[string]bool
	requests []Request
	onboards int
	resets   []BankedReset
	claims   []Claim
	claimed  map[string]bool
}

type BankedReset struct {
	ID               string   `json:"resetId"`
	Label            string   `json:"displayLabel,omitempty"`
	ExpireTime       string   `json:"expireTime,omitempty"`
	Claimable        bool     `json:"claimable"`
	IneligibleReason string   `json:"ineligibleReason,omitempty"`
	RemainingCount   int      `json:"remainingCount"`
	BucketIDs        []string `json:"bucketIds,omitempty"`
}

type Claim struct {
	Project   string `json:"project"`
	ResetID   string `json:"resetId"`
	RequestID string `json:"requestId"`
}

func (s *Server) SetBankedResets(resets ...BankedReset) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resets = append([]BankedReset(nil), resets...)
}

func (s *Server) BankedResets() []BankedReset {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]BankedReset(nil), s.resets...)
}

func (s *Server) Claims() []Claim {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Claim(nil), s.claims...)
}

func (s *Server) quotaBody() string {
	body := s.QuotaSummary
	if body == "" {
		body = DefaultQuota
	}
	s.mu.Lock()
	resets := append([]BankedReset(nil), s.resets...)
	s.mu.Unlock()
	if len(resets) == 0 {
		return body
	}
	var summary map[string]json.RawMessage
	if json.Unmarshal([]byte(body), &summary) != nil {
		return body
	}
	summary["bankedResets"], _ = json.Marshal(resets)
	out, _ := json.Marshal(summary)
	return string(out)
}

func (s *Server) claim(w http.ResponseWriter, req Request) {
	var c Claim
	_ = json.Unmarshal(req.Body, &c)
	s.mu.Lock()
	s.claims = append(s.claims, c)
	s.mu.Unlock()
	if s.ClaimStatus != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.ClaimStatus)
		io.WriteString(w, s.ClaimReply)
		return
	}
	s.mu.Lock()
	known := s.claimed[c.RequestID]
	status, status2 := 0, ""
	if !known {
		i := -1
		for j, r := range s.resets {
			if r.ID == c.ResetID {
				i = j
			}
		}
		switch {
		case i < 0:
			status, status2 = http.StatusNotFound, "NOT_FOUND"
		case s.resets[i].RemainingCount < 1 || !s.resets[i].Claimable:
			status, status2 = http.StatusBadRequest, "FAILED_PRECONDITION"
		default:
			s.resets[i].RemainingCount--
			if s.claimed == nil {
				s.claimed = map[string]bool{}
			}
			s.claimed[c.RequestID] = true
		}
	}
	s.mu.Unlock()
	if status != 0 {
		writeJSON(w, status, googleError(status, "the banked reset cannot be claimed", status2))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"quotaSummary":`+s.quotaBody()+`}`)
}

type code struct{ redirect, challenge string }

func New(t testing.TB) *Server {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	s := &Server{codes: map[string]code{}, access: map[string]bool{}, refresh: map[string]bool{}}
	s.Server = httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(s.serve)))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) Settings() json.RawMessage {
	b, _ := json.Marshal(map[string]any{"base_url": s.URL, "auth_base_url": s.URL, "callback_listen": false})
	return b
}

func (s *Server) Grant() (access, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grant()
}

func (s *Server) grant() (string, string) {
	s.n++
	a, r := fmt.Sprintf("agtest-access-%d", s.n), fmt.Sprintf("agtest-refresh-%d", s.n)
	s.access[a], s.refresh[r] = true, true
	return a, r
}

func (s *Server) Revoke(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.access, token)
	delete(s.refresh, token)
}

func (s *Server) TokenForms() []url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]url.Values(nil), s.forms...)
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if s.Answer != nil && s.Answer(w, r) {
		return
	}
	switch {
	case r.URL.Path == "/o/oauth2/v2/auth" && r.Method == http.MethodGet:
		s.authorize(w, r)
	case r.URL.Path == "/token" && r.Method == http.MethodPost:
		s.token(w, r)
	case r.URL.Path == "/oauth2/v2/userinfo" && r.Method == http.MethodGet:
		if !s.valid(r) {
			writeJSON(w, http.StatusUnauthorized, googleError(401, "Invalid Credentials", "UNAUTHENTICATED"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"email": Email, "verified_email": true})
	case strings.HasPrefix(r.URL.Path, "/v1internal:") && r.Method == http.MethodPost:
		s.cloudCode(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || back.Host == "" || q.Get("response_type") != "code" || q.Get("client_id") == "" {
		http.Error(w, "bad sign-in request", http.StatusBadRequest)
		return
	}
	v := url.Values{"state": {q.Get("state")}}
	if s.DenyBrowser {
		v.Set("error", "access_denied")
	} else {
		s.mu.Lock()
		s.n++
		c := fmt.Sprintf("agtest-code-%d", s.n)
		s.codes[c] = code{redirect: q.Get("redirect_uri"), challenge: q.Get("code_challenge")}
		s.mu.Unlock()
		v.Set("code", c)
	}
	back.RawQuery = v.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if s.TokenDown {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	f := r.PostForm
	if f.Get("client_secret") == "" || f.Get("client_id") == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client", "error_description": "The OAuth client was not found."})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forms = append(s.forms, f)
	switch f.Get("grant_type") {
	case "authorization_code":
		c, ok := s.codes[f.Get("code")]
		delete(s.codes, f.Get("code"))
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if !ok || c.redirect != f.Get("redirect_uri") || (c.challenge != "" && c.challenge != base64.RawURLEncoding.EncodeToString(sum[:])) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant", "error_description": "Bad Request"})
			return
		}
		a, rt := s.grant()
		writeJSON(w, http.StatusOK, map[string]any{"access_token": a, "refresh_token": rt, "expires_in": 3599, "token_type": "Bearer"})
	case "refresh_token":
		if !s.refresh[f.Get("refresh_token")] {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant", "error_description": "Token has been expired or revoked."})
			return
		}
		a, _ := s.grant()
		writeJSON(w, http.StatusOK, map[string]any{"access_token": a, "expires_in": 3599, "token_type": "Bearer"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
	}
}

func (s *Server) valid(r *http.Request) bool {
	tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.access[tok]
}

func (s *Server) cloudCode(w http.ResponseWriter, r *http.Request) {
	if !s.valid(r) {
		writeJSON(w, http.StatusUnauthorized, googleError(401, "Request had invalid authentication credentials.", "UNAUTHENTICATED"))
		return
	}
	req := Request{Path: r.URL.RequestURI(), Header: r.Header.Clone()}
	req.Body, _ = io.ReadAll(r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	switch r.URL.Path {
	case "/v1internal:loadCodeAssist":
		if s.ProfileStatus != 0 {
			writeJSON(w, s.ProfileStatus, googleError(s.ProfileStatus, "the fake was told to fail", "INTERNAL"))
			return
		}
		if s.NoProject {
			writeJSON(w, http.StatusOK, map[string]any{"allowedTiers": []any{map[string]any{"id": "standard-tier", "isDefault": true}}})
			return
		}
		reply := map[string]any{"cloudaicompanionProject": Project, "currentTier": map[string]string{"id": "free-tier"}}
		if s.PaidTier != "" {
			reply["paidTier"] = map[string]string{"id": s.PaidTier}
		}
		writeJSON(w, http.StatusOK, reply)
	case "/v1internal:retrieveUserQuotaSummary":
		if s.QuotaStatus != 0 {
			writeJSON(w, s.QuotaStatus, googleError(s.QuotaStatus, "the fake was told to fail", "INTERNAL"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, s.quotaBody())
	case "/v1internal:claimBankedQuotaReset":
		s.claim(w, req)
	case "/v1internal:onboardUser":
		s.mu.Lock()
		s.onboards++
		done := s.onboards > s.OnboardPolls
		s.mu.Unlock()
		if !done {
			writeJSON(w, http.StatusOK, map[string]any{"name": "operations/onboard", "done": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": "operations/onboard", "done": true,
			"response": map[string]any{"cloudaicompanionProject": map[string]string{"id": Project}}})
	case "/v1internal:fetchAvailableModels":
		if s.ModelsReply != "" {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, s.ModelsReply)
			return
		}
		models := s.Models
		if models == nil {
			models = map[string]map[string]any{"gemini-3.8-flash-high": {}, "claude-sonnet-5-5-high": {}}
		}
		writeJSON(w, http.StatusOK, map[string]any{"models": models})
	case "/v1internal:countTokens":
		writeJSON(w, http.StatusOK, map[string]any{"totalTokens": s.TotalTokens})
	case "/v1internal:generateContent", "/v1internal:streamGenerateContent":
		if s.Generate != nil {
			s.Generate(w, r, req)
			return
		}
		if r.URL.Path == "/v1internal:streamGenerateContent" {
			StreamText(w, "Hel", "lo")
			return
		}
		if requestType(req.Body) == "image_gen" {
			JSONImage(w, ImageData)
			return
		}
		JSONText(w, "Hello")
	default:
		http.NotFound(w, r)
	}
}

const DefaultQuota = `{"groups":[
{"displayName":"Gemini models","description":"Models within this group: Gemini 3 Pro, Gemini 3 Flash","buckets":[
 {"bucketId":"gemini-weekly","displayName":"Weekly Limit","window":"weekly","remainingFraction":0.75,"resetTime":"2026-11-14T00:00:00Z"},
 {"bucketId":"gemini-5h","displayName":"Five Hour Limit Remaining","window":"5h","remainingFraction":"40%","resetTime":"2026-11-09T15:00:00.123456789Z"}]},
{"displayName":"Claude and GPT models","description":"Models within this group: Claude Sonnet 4.6, GPT-OSS 120B","buckets":[
 {"bucketId":"claude-weekly","window":"weekly","remainingFraction":1,"resetTime":"2026-11-14T00:00:00Z"}]}]}`

func googleError(code int, msg, status string) map[string]any {
	return map[string]any{"error": map[string]any{"code": code, "message": msg, "status": status}}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

const Usage = `{"promptTokenCount":11,"candidatesTokenCount":7,"totalTokenCount":18}`

func StreamText(w http.ResponseWriter, pieces ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for i, p := range pieces {
		t, _ := json.Marshal(p)
		end := ""
		if i == len(pieces)-1 {
			end = `,"finishReason":"STOP"`
		}
		usage := ""
		if end != "" {
			usage = `,"usageMetadata":` + Usage
		}
		fmt.Fprintf(w, "data: {\"response\":{\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":%s}]},\"index\":0%s}]%s,\"modelVersion\":\"agtest\",\"responseId\":\"agtest\"},\"traceId\":\"agtest-trace\"}\n\n", t, end, usage)
	}
}

func JSONText(w http.ResponseWriter, text string) {
	t, _ := json.Marshal(text)
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":%s}]},"finishReason":"STOP","index":0}],"usageMetadata":%s,"modelVersion":"agtest","responseId":"agtest"},"traceId":"agtest-trace"}`, t, Usage)
}

// RecordedModels is a fetchAvailableModels reply assembled from published captures of Antigravity
// clients' traffic: model keys that may carry "models/", per-model limits and thinking budgets, and
// the role lists beside models.
const RecordedModels = `{
 "models": {
  "gemini-3.8-flash-high": {"displayName": "Gemini 3.8 Flash (High)", "model": "MODEL_PLACEHOLDER_M318", "apiProvider": "API_PROVIDER_GOOGLE_GEMINI", "modelProvider": "MODEL_PROVIDER_GOOGLE",
   "maxTokens": 1048576, "maxOutputTokens": 65536, "supportsThinking": true, "thinkingBudget": -1, "minThinkingBudget": 32, "thinkingLevel": 3, "supportsImages": true, "supportsVideo": true, "recommended": true,
   "quotaInfo": {"remainingFraction": 0.82, "resetTime": "2026-12-03T15:00:00Z"}},
  "gemini-3.8-flash-low": {"displayName": "Gemini 3.8 Flash (Low)", "model": "MODEL_PLACEHOLDER_M316", "apiProvider": "API_PROVIDER_GOOGLE_GEMINI",
   "maxTokens": 1048576, "maxOutputTokens": 65536, "supportsThinking": true, "thinkingBudget": 1000, "minThinkingBudget": 32, "thinkingLevel": 1, "supportsImages": true, "supportsVideo": true},
  "models/gemini-4-argon-high": {"displayName": "Gemini 4 Argon (High)", "model": "MODEL_PLACEHOLDER_M418", "apiProvider": "API_PROVIDER_GOOGLE_GEMINI",
   "maxTokens": 1048576, "maxOutputTokens": 65536, "supportsThinking": true, "thinkingBudget": -1, "thinkingLevel": 3, "supportsImages": true, "supportsVideo": true, "tagTitle": "New"},
  "claude-opus-5-5-high": {"displayName": "Claude Opus 5.5 (High)", "model": "MODEL_PLACEHOLDER_M501", "apiProvider": "API_PROVIDER_ANTHROPIC_VERTEX", "modelProvider": "MODEL_PROVIDER_ANTHROPIC",
   "vertexModelId": "claude-opus-5-5@default", "maxTokens": 1000000, "maxOutputTokens": 128000, "supportsThinking": true, "supportsAdaptiveThinking": true, "thinkingLevel": 3, "supportsImages": true},
  "claude-opus-4-6-thinking": {"displayName": "Claude Opus 4.6 (Thinking)", "model": "MODEL_PLACEHOLDER_M26", "apiProvider": "API_PROVIDER_ANTHROPIC_VERTEX",
   "maxTokens": 200000, "maxOutputTokens": 64000, "supportsThinking": true, "supportsImages": true,
   "quotaInfo": {"remainingFraction": 0.9999013, "resetTime": "2026-12-04T11:19:05.594771Z"}},
  "gpt-oss-120b-medium": {"displayName": "GPT-OSS 120B (Medium)", "model": "MODEL_PLACEHOLDER_M201", "apiProvider": "API_PROVIDER_OPENAI_VERTEX",
   "vertexModelId": "openai/gpt-oss-120b-maas", "maxTokens": 131072, "maxOutputTokens": 32768, "supportsThinking": true},
  "gemini-3.1-flash-image": {"displayName": "Gemini 3.1 Flash Image", "model": "MODEL_PLACEHOLDER_M330", "apiProvider": "API_PROVIDER_GOOGLE_GEMINI", "tokenizerType": "LLAMA_WITH_SPECIAL"},
  "gemini-3.1-flash-lite": {"displayName": "Gemini 3.1 Flash Lite", "model": "MODEL_PLACEHOLDER_M331", "apiProvider": "API_PROVIDER_GOOGLE_GEMINI", "maxTokens": 1048576, "maxOutputTokens": 65536},
  "gemini-3.5-flash": {"displayName": "Gemini 3.5 Flash", "model": "MODEL_PLACEHOLDER_M350", "apiProvider": "API_PROVIDER_GOOGLE_GEMINI", "maxTokens": 1048576, "maxOutputTokens": 65536},
  "chat_20706": {"maxTokens": 16384, "tokenizerType": "LLAMA_WITH_SPECIAL", "quotaInfo": {"remainingFraction": 1}, "model": "MODEL_CHAT_20706", "apiProvider": "API_PROVIDER_INTERNAL", "isInternal": true}
 },
 "defaultAgentModelId": "gemini-4-argon-high",
 "agentModelSorts": [{"displayName": "Recommended", "groups": [{"modelIds": ["gemini-4-argon-high", "gemini-3.8-flash-high", "gemini-3.8-flash-low", "claude-opus-5-5-high", "gpt-oss-120b-medium"]}]}],
 "commandModelIds": ["gemini-3-flash"],
 "tabModelIds": ["chat_20706"],
 "imageGenerationModelIds": ["gemini-3.1-flash-image"],
 "mqueryModelIds": ["gemini-3.1-flash-lite"],
 "webSearchModelIds": ["gemini-3.1-flash-lite"],
 "commitMessageModelIds": ["gemini-3.1-flash-lite"],
 "tieredModelIds": {"flashLite": ["gemini-3.1-flash-lite"], "flash": ["gemini-3.8-flash-high"], "pro": ["gemini-4-argon-high"]},
 "deprecatedModelIds": {"gemini-3.5-flash": {"newModelId": "gemini-3.8-flash-high", "oldModelEnum": "MODEL_PLACEHOLDER_M350", "newModelEnum": "MODEL_PLACEHOLDER_M318"}}
}`

func JSONImage(w http.ResponseWriter, data string) {
	d, _ := json.Marshal(data)
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"response":{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"image/jpeg","data":%s},"thoughtSignature":"agtest-image-sig"}]},"finishReason":"STOP","index":0}],"usageMetadata":%s,"modelVersion":"agtest","responseId":"agtest"},"traceId":"agtest-trace"}`, d, Usage)
}

func requestType(body []byte) string {
	var env struct {
		RequestType string `json:"requestType"`
	}
	_ = json.Unmarshal(body, &env)
	return env.RequestType
}
