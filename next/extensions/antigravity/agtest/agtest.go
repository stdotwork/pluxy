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
)

const Email = "user@example.com"

const Project = "agtest-project"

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
	TotalTokens   int64

	mu       sync.Mutex
	n        int
	codes    map[string]code
	forms    []url.Values
	access   map[string]bool
	refresh  map[string]bool
	requests []Request
	onboards int
}

type code struct{ redirect, challenge string }

func New(t testing.TB) *Server {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	s := &Server{codes: map[string]code{}, access: map[string]bool{}, refresh: map[string]bool{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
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
	tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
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
		body := s.QuotaSummary
		if body == "" {
			body = DefaultQuota
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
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
