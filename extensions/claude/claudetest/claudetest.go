package claudetest

import (
	"cmp"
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

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/wirecase"
	"github.com/stdotwork/pluxy/sdk/wirecase/wirecasetest"
)

const ClientID = "claudetest-client"

const Email = "user@claudetest.example"

const (
	AccountUUID      = "11111111-1111-4111-8111-111111111111"
	OrganizationUUID = "22222222-2222-4222-8222-222222222222"
)

const (
	DefaultUsage = `{
  "five_hour": {"utilization": 37.0, "resets_at": "2026-11-09T15:00:00.123456+00:00"},
  "seven_day": {"utilization": 12.5, "resets_at": "2026-11-14T09:00:00+00:00"},
  "seven_day_oauth_apps": null,
  "seven_day_opus": null,
  "seven_day_sonnet": {"utilization": 0.0, "resets_at": "2026-11-14T09:00:00+00:00"},
  "extra_usage": {"is_enabled": true, "monthly_limit": 5000, "used_credits": 1250.0, "utilization": 25.0, "currency": "USD"}
}`
	DefaultProfile = `{
  "account": {"uuid": "` + AccountUUID + `", "email": "` + Email + `", "has_claude_max": true, "has_claude_pro": false},
  "organization": {"uuid": "` + OrganizationUUID + `", "organization_type": "claude_max", "rate_limit_tier": "default_claude_max_5x", "subscription_status": "active"}
}`
)

const TokenLifetime = 8 * 3600

type Request struct {
	Prefix string
	Query  string
	Header http.Header
	Body   []byte
}

type Server struct {
	*httptest.Server

	Messages       func(w http.ResponseWriter, r *http.Request, req Request)
	Usage, Profile string
	ModelList      string
	ProfileStatus  int
	InferenceOnly  bool
	ClaudeCodeOnly bool
	DenySignIn     bool
	TokenDown      bool
	HoldRefresh    bool
	ClaimResult    string
	ClaimStatus    int

	mu       sync.Mutex
	n        int
	codes    map[string]codeGrant
	refresh  map[string]bool
	access   map[string]bool
	apiKeys  map[string]bool
	requests []Request
	renewals int
	files    []*storedFile
	batches  []*storedBatch
	listings int
	oauth    []Request
	tokens   []http.Header
	cedar    map[string]any
	seenIDs  map[string]bool
	claims   []Claim
}

type Claim struct {
	Org    string
	Header http.Header
	Body   []byte
}

type codeGrant struct{ challenge, redirect, state string }

func New(t testing.TB) *Server {
	testenv.AllowTestLoginHosts(t)
	s := &Server{codes: map[string]codeGrant{}, refresh: map[string]bool{}, access: map[string]bool{}, apiKeys: map[string]bool{}, seenIDs: map[string]bool{}}
	s.Server = httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(s.serve)))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) Settings(prefix string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"base_url":        s.URL + prefix,
		"authorize_url":   s.URL + "/oauth/authorize",
		"token_url":       s.URL + "/v1/oauth/token",
		"client_id":       ClientID,
		"callback_listen": false,
	})
	return b
}

func (s *Server) IssueKey() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	k := fmt.Sprintf("sk-ant-api-claudetest-%d", s.n)
	s.apiKeys[k] = true
	return k
}

func (s *Server) SetupToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	t := fmt.Sprintf("sk-ant-oat01-claudetest-%d", s.n)
	s.access[t] = true
	return t
}

func (s *Server) Grant() (access, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grantLocked()
}

func (s *Server) grantLocked() (string, string) {
	s.n++
	a, r := fmt.Sprintf("claudetest-access-%d", s.n), fmt.Sprintf("claudetest-refresh-%d", s.n)
	s.access[a], s.refresh[r] = true, true
	return a, r
}

func (s *Server) Revoke(access string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.access, access)
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) ModelRequests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listings
}

func (s *Server) OAuthRequests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.oauth...)
}

func (s *Server) Renewals() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renewals
}

func SignIn(t testing.TB, authURL string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, authURL, nil)
	if err != nil {
		t.Fatalf("building the sign-in request: %v", err)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatalf("opening the sign-in URL: %v", err)
	}
	defer resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusFound || loc == "" {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("the sign-in URL answered %d without a redirect: %s", resp.StatusCode, body)
	}
	return loc
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	switch p := r.URL.Path; {
	case p == "/oauth/authorize" && r.Method == http.MethodGet:
		s.authorize(w, r)
	case p == "/v1/oauth/token" && r.Method == http.MethodPost:
		s.token(w, r)
	case (p == "/api/oauth/usage" || p == "/api/oauth/profile") && r.Method == http.MethodGet:
		s.account(w, r)
	case strings.HasPrefix(p, "/api/organizations/") && strings.HasSuffix(p, "/reset_rate_limits") && r.Method == http.MethodPost:
		s.claim(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/api/organizations/"), "/reset_rate_limits"))
	case strings.HasSuffix(p, "/v1/models") && r.Method == http.MethodGet:
		s.models(w, r)
	case strings.HasSuffix(p, "/v1/messages") && r.Method == http.MethodPost:
		s.messages(w, r, strings.TrimSuffix(p, "/v1/messages"))
	case p == "/v1/files" || strings.HasPrefix(p, "/v1/files/"):
		s.storedFiles(w, r, strings.TrimPrefix(p, "/v1/files"))
	case p == "/v1/messages/batches" || strings.HasPrefix(p, "/v1/messages/batches/"):
		s.messageBatches(w, r, strings.TrimPrefix(p, "/v1/messages/batches"))
	default:
		apiError(w, http.StatusNotFound, "not_found_error", "no such endpoint: "+p)
	}
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Host == "" || q.Get("client_id") != ClientID || q.Get("response_type") != "code" ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") == "" {
		http.Error(w, "bad authorization request", http.StatusBadRequest)
		return
	}
	back := url.Values{"state": {q.Get("state")}}
	if s.DenySignIn {
		back.Set("error", "access_denied")
	} else {
		s.mu.Lock()
		s.n++
		code := fmt.Sprintf("claudetest-code-%d", s.n)
		s.codes[code] = codeGrant{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), state: q.Get("state")}
		s.mu.Unlock()
		back.Set("code", code)
	}
	redirect.RawQuery = back.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (s *Server) TokenRequests() []http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]http.Header(nil), s.tokens...)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.tokens = append(s.tokens, r.Header.Clone())
	s.mu.Unlock()
	if s.TokenDown {
		http.Error(w, `{"error":"temporarily_unavailable"}`, http.StatusServiceUnavailable)
		return
	}
	var in map[string]string
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.Header.Get("Content-Type") != "application/json" {
		oauthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if in["client_id"] != ClientID {
		oauthError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch in["grant_type"] {
	case "authorization_code":
		g, ok := s.codes[in["code"]]
		delete(s.codes, in["code"])
		sum := sha256.Sum256([]byte(in["code_verifier"]))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge || in["redirect_uri"] != g.redirect || in["state"] != g.state {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
	case "refresh_token":
		if s.HoldRefresh {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"invalid_grant","error_description":"account_on_hold","error_uri":"https://claude.ai/restricted?ref=TS-claudetest"}`)
			return
		}
		if !s.refresh[in["refresh_token"]] {
			oauthError(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		delete(s.refresh, in["refresh_token"])
		s.renewals++
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	a, rt := s.grantLocked()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token_type": "Bearer", "access_token": a, "refresh_token": rt, "expires_in": TokenLifetime,
		"account":      map[string]any{"uuid": AccountUUID, "email_address": Email},
		"organization": map[string]any{"uuid": OrganizationUUID, "name": "claudetest"},
	})
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.listings++
	ok := s.apiKeys[r.Header.Get("X-Api-Key")]
	list := cmp.Or(s.ModelList, `{"data":[{"type":"model","id":"claude-test","display_name":"Claude Test"}],"has_more":false}`)
	s.mu.Unlock()
	if !ok {
		apiError(w, http.StatusUnauthorized, "authentication_error", "invalid x-api-key")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, list)
}

func (s *Server) messages(w http.ResponseWriter, r *http.Request, prefix string) {
	body, _ := io.ReadAll(r.Body)
	req := Request{Prefix: prefix, Header: r.Header.Clone(), Body: body}
	s.mu.Lock()
	s.requests = append(s.requests, req)
	ok := s.apiKeys[r.Header.Get("X-Api-Key")]
	subscription := false
	if bearer, found := wirecase.Bearer(r.Header.Get("Authorization")); found {
		subscription = s.access[bearer] && strings.Contains(r.Header.Get("Anthropic-Beta"), "oauth-2025-04-20")
		ok = ok || subscription
	}
	missing := s.missingFileLocked(r.Header.Get("X-Api-Key"), body)
	s.mu.Unlock()
	if !ok {
		apiError(w, http.StatusUnauthorized, "authentication_error", "invalid credential")
		return
	}
	if missing != "" {
		apiError(w, http.StatusNotFound, "not_found_error", "File `"+missing+"` not found.")
		return
	}
	if s.ClaudeCodeOnly && subscription && firstSystemText(body) != ClaudeCodeSystem {
		w.Header().Set("X-Should-Retry", "true")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"Error"},"request_id":"req_claudetest_refused"}`)
		return
	}
	if s.Messages != nil {
		s.Messages(w, r, req)
		return
	}
	var in struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &in)
	if in.Stream {
		StreamText(w, "Hel", "lo")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"msg_claudetest","type":"message","role":"assistant","model":"claude-test",`+
		`"content":[{"type":"text","text":"Hello"}],"stop_reason":"end_turn","stop_sequence":null,`+
		`"usage":{"input_tokens":11,"output_tokens":7}}`)
}

const ClaudeCodeSystem = "You are Claude Code, Anthropic's official CLI for Claude."

func firstSystemText(body []byte) string {
	var in struct {
		System json.RawMessage `json:"system"`
	}
	_ = json.Unmarshal(body, &in)
	var text string
	if json.Unmarshal(in.System, &text) == nil {
		return text
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(in.System, &blocks) == nil && len(blocks) > 0 {
		return blocks[0].Text
	}
	return ""
}

func (s *Server) account(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.oauth = append(s.oauth, Request{Prefix: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone()})
	bearer, found := wirecase.Bearer(r.Header.Get("Authorization"))
	ok := found && s.access[bearer] && strings.Contains(r.Header.Get("Anthropic-Beta"), "oauth-2025-04-20")
	usage, profile, status := s.Usage, s.Profile, s.ProfileStatus
	scopeless := s.InferenceOnly && strings.HasPrefix(bearer, "sk-ant-oat")
	if s.cedar != nil && r.URL.Path == "/api/oauth/usage" && r.URL.Query().Get("cedar_ember") == "1" {
		usage = s.withCedar(usage)
	}
	s.mu.Unlock()
	if !ok {
		apiError(w, http.StatusUnauthorized, "authentication_error", "invalid bearer token")
		return
	}
	if scopeless {
		apiError(w, http.StatusForbidden, "permission_error", "OAuth token does not meet scope requirement user:profile")
		return
	}
	body, fail := usage, 0
	if body == "" {
		body = DefaultUsage
	}
	if r.URL.Path == "/api/oauth/profile" {
		body, fail = profile, status
		if body == "" {
			body = DefaultProfile
		}
	}
	if fail != 0 {
		apiError(w, fail, "api_error", "profile unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, body)
}

func (s *Server) withCedar(usage string) string {
	if usage == "" {
		usage = DefaultUsage
	}
	var body map[string]any
	if json.Unmarshal([]byte(usage), &body) != nil {
		return usage
	}
	body["cedar_ember"] = s.cedar
	b, _ := json.Marshal(body)
	return string(b)
}

func (s *Server) SetCedarEmber(block string) {
	var v map[string]any
	if err := json.Unmarshal([]byte(block), &v); err != nil {
		panic("claudetest: bad cedar_ember block: " + err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cedar = v
}

func (s *Server) Claims() []Claim {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Claim(nil), s.claims...)
}

func (s *Server) claim(w http.ResponseWriter, r *http.Request, org string) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claims = append(s.claims, Claim{Org: org, Header: r.Header.Clone(), Body: body})
	bearer, found := wirecase.Bearer(r.Header.Get("Authorization"))
	if !found || !s.access[bearer] || !strings.Contains(r.Header.Get("Anthropic-Beta"), "oauth-2025-04-20") {
		apiError(w, http.StatusUnauthorized, "authentication_error", "invalid bearer token")
		return
	}
	if s.ClaimStatus != 0 {
		apiError(w, s.ClaimStatus, "api_error", "reset refused")
		return
	}
	var in struct {
		Program   string `json:"program"`
		GrantID   string `json:"grant_id"`
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(body, &in) != nil || in.Program != "cedar_ember" || in.GrantID == "" || in.RequestID == "" || r.Header.Get("Content-Type") != "application/json" {
		apiError(w, http.StatusBadRequest, "invalid_request_error", "bad reset request")
		return
	}
	reply := map[string]any{"result": cmp.Or(s.ClaimResult, "reset")}
	grants, _ := s.cedar["grants"].([]any)
	var grant map[string]any
	for _, g := range grants {
		if m, ok := g.(map[string]any); ok && m["id"] == in.GrantID {
			grant = m
		}
	}
	left, _ := grant["resets_left"].(float64)
	switch {
	case s.seenIDs[in.RequestID]:
		reply["result"] = "already_used"
	case grant == nil:
		reply["result"], reply["reason"] = "unavailable", "no such grant"
	case s.ClaimResult != "" && s.ClaimResult != "reset":
		reply["reason"] = "refused by the test server"
	case left < 1:
		reply["result"], reply["reason"] = "unavailable", "no resets left"
	default:
		s.seenIDs[in.RequestID] = true
		grant["resets_left"] = left - 1
		reply["resets_left"] = left - 1
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func StreamText(w http.ResponseWriter, pieces ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	f, _ := w.(http.Flusher)
	event := func(typ, data string) {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, data)
		if f != nil {
			f.Flush()
		}
	}
	event("message_start", `{"type":"message_start","message":{"id":"msg_claudetest","type":"message","role":"assistant","model":"claude-test","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":11,"output_tokens":1}}}`)
	event("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
	for _, p := range pieces {
		b, _ := json.Marshal(p)
		event("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%s}}`, b))
	}
	event("content_block_stop", `{"type":"content_block_stop","index":0}`)
	event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":7}}`)
	event("message_stop", `{"type":"message_stop"}`)
}

func apiError(w http.ResponseWriter, status int, typ, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	b, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": typ, "message": msg}})
	w.Write(b)
}

func oauthError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":%q}`, code)
}
