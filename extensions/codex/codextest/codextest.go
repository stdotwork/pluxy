package codextest

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/conformance"
	"github.com/stdotwork/pluxy/sdk/wirecase"
	"github.com/stdotwork/pluxy/sdk/wirecase/wirecasetest"
)

const ClientID = "app_EMoamEEZ73f0CkXaXp7hrann"

const (
	SIWCClientID       = "dynamic_agent_client"
	SIWCIssuedClientID = "siwc-client-codextest"
	SIWCResource       = "https://api.openai.com/v1"
	SIWCScope          = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
)

const (
	CompactionID      = "cmp_68f1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f7"
	CompactionContent = "gAAAAABpY29kZXh0ZXN0X2NvbXBhY3Rpb24tcGF5bG9hZA=="
)

const (
	AccountID = "acct-codextest"
	Email     = "codex@example.invalid"
	PlanType  = "plus"
)

type Server struct {
	*httptest.Server

	DenyBrowser     bool
	RefreshFailure  string
	Usage           string
	ReplyHeaders    http.Header
	Subscriptions   string
	ResetCredits    string
	ConsumeCode     string
	RefuseResponses bool
	PaymentRequired bool
	ReplyFrames     []string
	NoContentType   bool
	CompleteJSON    bool
	AccessTTL       func(n int) time.Duration
	SIWCGrantScope  string
	DeviceThrottles int
	RefreshDelay    time.Duration
	RefreshNoID     bool
	Catalog         []map[string]any
	Responses       func(w http.ResponseWriter, body map[string]any)

	mu          sync.Mutex
	logMu       sync.Mutex
	throttled   int
	codes       map[string]codeGrant
	devices     map[string]*device
	refresh     map[string]bool
	access      map[string]string
	issued      int
	latest      string
	ttl         time.Duration
	ttlSet      bool
	refreshes   int
	log         []Logged
	renewals    []map[string]string
	requests    []Request
	listings    int
	listHeaders []http.Header
	siwc        []url.Values
	siwcTokens  map[string]bool
	hangs       map[string]chan struct{}
	block       chan struct{}
	started     chan struct{}

	credits        []ResetCredit
	creditsSet     bool
	redeemed       map[string]string
	consumes       int
	consumeBlock   chan struct{}
	consumeStarted chan struct{}
}

const ConsumeWindowsReset = 2

type ResetCredit struct {
	ID        string
	Status    string
	Title     string
	ExpiresAt string
}

type Request struct {
	Method string
	Path   string
	Header http.Header
	Body   map[string]any
	Raw    []byte
}

type Logged struct {
	Time   time.Time `json:"time"`
	Path   string    `json:"path"`
	Token  string    `json:"token,omitempty"`
	Status int       `json:"status"`
}

type codeGrant struct{ challenge, redirect string }

type device struct {
	userCode, verifier, code string
	status                   string
}

func New(t testing.TB) *Server {
	testenv.AllowTestLoginHosts(t)
	s := Start()
	t.Cleanup(s.Close)
	return s
}

func Start() *Server {
	s := &Server{
		codes: map[string]codeGrant{}, devices: map[string]*device{}, refresh: map[string]bool{},
		access: map[string]string{}, redeemed: map[string]string{}, hangs: map[string]chan struct{}{}, started: make(chan struct{}),
		siwcTokens: map[string]bool{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("POST /api/accounts/deviceauth/usercode", s.userCode)
	mux.HandleFunc("POST /api/accounts/deviceauth/token", s.deviceToken)
	mux.HandleFunc("GET /api/accounts/authorize", s.siwcAuthorize)
	mux.HandleFunc("POST /api/accounts/oauth/token", s.siwcToken)
	mux.HandleFunc("POST /responses", s.responses)
	mux.HandleFunc("POST /backend-api/codex/responses", s.responses)
	mux.HandleFunc("POST /embeddings", s.openAIAPI)
	mux.HandleFunc("POST /audio/speech", s.openAIAPI)
	mux.HandleFunc("POST /audio/transcriptions", s.openAIAPI)
	mux.HandleFunc("POST /files", s.openAIAPI)
	mux.HandleFunc("GET /files/{id}/content", s.openAIAPI)
	mux.HandleFunc("GET /models", s.models)
	mux.HandleFunc("GET /backend-api/codex/models", s.models)
	mux.HandleFunc("GET /backend-api/wham/usage", s.usage)
	mux.HandleFunc("GET /backend-api/subscriptions", s.quotaExtra)
	mux.HandleFunc("GET /backend-api/wham/rate-limit-reset-credits", s.quotaExtra)
	mux.HandleFunc("POST /backend-api/wham/rate-limit-reset-credits/consume", s.consume)
	s.Server = httptest.NewServer(s.record(wirecasetest.Handler(mux)))
	return s
}

type recorder struct {
	http.ResponseWriter
	s     *Server
	index int
	wrote bool
}

func (r *recorder) note(status int) {
	if !r.wrote {
		r.wrote = true
		r.s.logMu.Lock()
		r.s.log[r.index].Status = status
		r.s.logMu.Unlock()
	}
}

func (r *recorder) WriteHeader(status int) {
	r.note(status)
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.note(http.StatusOK)
	return r.ResponseWriter.Write(b)
}

func (r *recorder) Flush() {
	r.note(http.StatusOK)
	http.NewResponseController(r.ResponseWriter).Flush()
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (s *Server) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
		entry := Logged{Time: time.Now(), Path: r.URL.Path}
		if tok != "" {
			entry.Token = Fingerprint(tok)
		}
		s.logMu.Lock()
		s.log = append(s.log, entry)
		index := len(s.log) - 1
		s.logMu.Unlock()
		next.ServeHTTP(&recorder{ResponseWriter: w, s: s, index: index}, r)
	})
}

func Fingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:6])
}

func (s *Server) Log() []Logged {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	return slices.Clone(s.log)
}

func (s *Server) SetAccessTTL(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ttl, s.ttlSet = d, true
}

func (s *Server) LatestAccessToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latest
}

func (s *Server) RefuseToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.access[token] = "refused"
}

const DefaultUsage = `{
  "plan_type": "plus",
  "rate_limit": {
    "allowed": true, "limit_reached": false,
    "primary_window": {"used_percent": 42, "limit_window_seconds": 18000, "reset_after_seconds": 3600, "reset_at": 1794268800},
    "secondary_window": {"used_percent": 7.5, "limit_window_seconds": 604800, "reset_after_seconds": 400000, "reset_at": 1794668800}
  },
  "code_review_rate_limit": {
    "allowed": true, "limit_reached": false,
    "primary_window": {"used_percent": 0, "limit_window_seconds": 604800, "reset_after_seconds": 500000, "reset_at": 1794768800},
    "secondary_window": null
  },
  "additional_rate_limits": [{
    "limit_name": "GPT-5.3-Codex-Spark", "metered_feature": "codex_bengalfox",
    "rate_limit": {
      "allowed": true, "limit_reached": false,
      "primary_window": {"used_percent": 10, "limit_window_seconds": 18000, "reset_after_seconds": 100, "reset_at": 1794260000},
      "secondary_window": {"used_percent": 3, "limit_window_seconds": 604800, "reset_after_seconds": 200, "reset_at": 1794270000}
    }
  }],
  "credits": {"has_credits": true, "unlimited": false, "balance": "12.50"}
}`

func (s *Server) IssueToken(behaviour string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok := jwt(map[string]any{"exp": time.Now().Add(time.Hour).Unix(), "sub": random()})
	s.access[tok] = behaviour
	return tok
}

func (s *Server) IssueHang() (string, <-chan struct{}) {
	tok := s.IssueToken("hang")
	ch := make(chan struct{})
	s.mu.Lock()
	s.hangs[tok] = ch
	s.mu.Unlock()
	return tok, ch
}

func (s *Server) Grant() (access, refresh, idToken string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.issueLocked()
	return t.AccessToken, t.RefreshToken, t.IDToken
}

func IDToken() string {
	return jwt(map[string]any{"email": Email, "https://api.openai.com/auth": map[string]any{
		"chatgpt_account_id": AccountID, "chatgpt_plan_type": PlanType}})
}

func (s *Server) ApproveDevice(userCode string) { s.setDevice(userCode, "approved") }
func (s *Server) DenyDevice(userCode string)    { s.setDevice(userCode, "denied") }

func (s *Server) setDevice(userCode, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.devices {
		if d.userCode == userCode {
			d.status = status
		}
	}
}

func (s *Server) RefreshCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refreshes
}

func (s *Server) RefreshStarted() <-chan struct{} { return s.started }

func (s *Server) BlockRefresh() (release func()) {
	ch := make(chan struct{})
	s.mu.Lock()
	s.block = ch
	s.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}

func (s *Server) ModelListRequests() (int, []http.Header) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listings, append([]http.Header(nil), s.listHeaders...)
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) SIWCCalls() []url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]url.Values(nil), s.siwc...)
}

func (s *Server) siwcAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.mu.Lock()
	s.siwc = append(s.siwc, q)
	s.mu.Unlock()
	if q.Get("client_id") != SIWCClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("state") == "" || q.Get("nonce") == "" || q.Get("agent_name_hint") == "" ||
		!strings.HasPrefix(q.Get("ext_agent_host_id"), "urn:uuid:") || q.Get("resource") != SIWCResource || q.Get("scope") != SIWCScope {
		http.Error(w, "bad authorize request", http.StatusBadRequest)
		return
	}
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	v := url.Values{"state": {q.Get("state")}}
	if s.DenyBrowser {
		v.Set("error", "access_denied")
	} else {
		code := random()
		s.mu.Lock()
		s.codes[code] = codeGrant{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri")}
		s.mu.Unlock()
		v.Set("code", code)
		v.Set("client_id", SIWCIssuedClientID)
	}
	back.RawQuery = v.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (s *Server) siwcToken(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	f := r.PostForm
	s.mu.Lock()
	s.siwc = append(s.siwc, f)
	s.mu.Unlock()
	if f.Get("client_id") != SIWCIssuedClientID {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
		return
	}
	if f.Get("resource") != SIWCResource {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_target"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch f.Get("grant_type") {
	case "authorization_code":
		g, ok := s.codes[f.Get("code")]
		delete(s.codes, f.Get("code"))
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if !ok || g.redirect != f.Get("redirect_uri") || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
			return
		}
	case "refresh_token":
		s.refreshes++
		if s.RefreshFailure == "unavailable" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "temporarily_unavailable"})
			return
		}
		valid, known := s.refresh[f.Get("refresh_token")]
		if !known || !valid {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
			return
		}
		s.refresh[f.Get("refresh_token")] = false
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
		return
	}
	t := s.issueLocked()
	s.siwcTokens[t.AccessToken] = true
	t.Scope = SIWCScope
	if s.SIWCGrantScope != "" {
		t.Scope = s.SIWCGrantScope
	}
	if f.Get("grant_type") == "refresh_token" {
		t.IDToken = ""
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) SIWCGrant() (access, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.issueLocked()
	s.siwcTokens[t.AccessToken] = true
	return t.AccessToken, t.RefreshToken
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != ClientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("state") == "" || !strings.Contains(q.Get("scope"), "offline_access") {
		http.Error(w, "bad authorize request", http.StatusBadRequest)
		return
	}
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	v := url.Values{"state": {q.Get("state")}}
	if s.DenyBrowser {
		v.Set("error", "access_denied")
	} else {
		code := random()
		s.mu.Lock()
		s.codes[code] = codeGrant{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri")}
		s.mu.Unlock()
		v.Set("code", code)
	}
	back.RawQuery = v.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (s *Server) userCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ClientID string `json:"client_id"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.ClientID != ClientID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "invalid_client"}})
		return
	}
	d := &device{userCode: strings.ToUpper(random()[:8]), verifier: random(), code: random(), status: "pending"}
	id := "dev-" + random()
	s.mu.Lock()
	s.devices[id] = d
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"device_auth_id": id, "user_code": d.userCode, "interval": "1"})
}

func (s *Server) deviceToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DeviceAuthID string `json:"device_auth_id"`
		UserCode     string `json:"user_code"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	s.mu.Lock()
	if s.throttled < s.DeviceThrottles {
		s.throttled++
		s.mu.Unlock()
		w.Header().Set("Retry-After", "1")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]string{"message": "Too many requests"}})
		return
	}
	d := s.devices[in.DeviceAuthID]
	if d == nil || d.userCode != in.UserCode {
		s.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "invalid_request"}})
		return
	}
	status := d.status
	if status == "approved" {
		sum := sha256.Sum256([]byte(d.verifier))
		s.codes[d.code] = codeGrant{challenge: base64.RawURLEncoding.EncodeToString(sum[:]), redirect: "http://" + r.Host + "/deviceauth/callback"}
	}
	s.mu.Unlock()
	switch status {
	case "pending":
		writeJSON(w, http.StatusForbidden, map[string]any{"error": map[string]string{"code": "deviceauth_authorization_pending"}})
	case "denied":
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "access_denied"}})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"authorization_code": d.code, "code_verifier": d.verifier, "code_challenge": "unused"})
	}
}

type tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope,omitempty"`
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") == "application/json" {
		s.renew(w, r)
		return
	}
	if r.ParseForm() != nil || r.PostForm.Get("client_id") != ClientID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_client"})
		return
	}
	f := r.PostForm
	switch f.Get("grant_type") {
	case "authorization_code":
		s.mu.Lock()
		g, ok := s.codes[f.Get("code")]
		delete(s.codes, f.Get("code"))
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if !ok || g.redirect != f.Get("redirect_uri") || base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			s.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
			return
		}
		t := s.issueLocked()
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, t)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
	}
}

func (s *Server) Renewals() []map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.renewals)
}

func (s *Server) renew(w http.ResponseWriter, r *http.Request) {
	var f map[string]string
	if json.NewDecoder(r.Body).Decode(&f) != nil || f["client_id"] != ClientID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_client"})
		return
	}
	if f["grant_type"] != "refresh_token" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
		return
	}
	if f["scope"] != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_scope"})
		return
	}
	s.mu.Lock()
	s.refreshes++
	s.renewals = append(s.renewals, f)
	if s.refreshes == 1 {
		close(s.started)
	}
	block := s.block
	s.mu.Unlock()
	if block != nil {
		<-block
	}
	if s.RefreshFailure == "unavailable" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "temporarily_unavailable"})
		return
	}
	s.mu.Lock()
	valid, known := s.refresh[f["refresh_token"]]
	if !known || !valid {
		s.mu.Unlock()
		code := "invalid_grant"
		if known {
			code = "refresh_token_reused"
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": code, "message": "refresh refused"}})
		return
	}
	s.refresh[f["refresh_token"]] = false
	t := s.issueLocked()
	if s.RefreshNoID {
		t.IDToken = ""
	}
	s.mu.Unlock()
	select {
	case <-time.After(s.RefreshDelay):
	case <-r.Context().Done():
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) Throttled() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.throttled
}

func (s *Server) issueLocked() tokens {
	s.issued++
	ttl := time.Hour
	switch {
	case s.ttlSet:
		ttl = s.ttl
	case s.AccessTTL != nil:
		ttl = s.AccessTTL(s.issued)
	}
	t := tokens{
		AccessToken:  jwt(map[string]any{"exp": time.Now().Add(ttl).Unix(), "sub": random()}),
		RefreshToken: "rt-" + random() + random(),
		IDToken:      IDToken(),
		TokenType:    "Bearer",
		ExpiresIn:    int64(ttl.Seconds()),
	}
	s.access[t.AccessToken] = "text"
	s.latest = t.AccessToken
	s.refresh[t.RefreshToken] = true
	return t
}

func (s *Server) responses(w http.ResponseWriter, r *http.Request) {
	tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	s.requests = append(s.requests, Request{Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
	behaviour := s.access[tok]
	if s.RefuseResponses {
		behaviour = "rate_limited"
	}
	hang := s.hangs[tok]
	for k, vs := range s.ReplyHeaders {
		w.Header()[k] = slices.Clone(vs)
	}
	paymentRequired, frames, noContentType, completeJSON := s.PaymentRequired, slices.Clone(s.ReplyFrames), s.NoContentType, s.CompleteJSON
	s.mu.Unlock()
	if paymentRequired {
		writeJSON(w, http.StatusPaymentRequired, map[string]any{"detail": map[string]string{"code": "deactivated_workspace"}})
		return
	}
	switch behaviour {
	case "text", "hang":
	case "usage_limit":
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]string{"type": "usage_limit_reached", "message": "The usage limit has been reached"}})
		return
	case "rate_limited":
		w.Header().Set("Retry-After", "20")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]string{"type": "rate_limit_error", "code": "rate_limit_exceeded", "message": "Rate limit reached"}})
		return
	case "refused":
		refusedToken(w)
		return
	case "account_closed":
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"type": "invalid_request_error", "code": "account_deactivated", "message": "Your account has been deactivated. Please contact support."}})
		return
	default:
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"type": "invalid_request_error", "code": "token_expired", "message": "token expired"}})
		return
	}
	if s.Responses != nil {
		s.Responses(w, body)
		return
	}
	contentType := "text/event-stream"
	if completeJSON {
		contentType = "application/json"
	}
	w.Header().Set("Content-Type", contentType)
	if noContentType {
		w.Header()["Content-Type"] = nil
	}
	flush := func() {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	model, _ := body["model"].(string)
	resp := map[string]any{"id": "resp_codextest", "object": "response", "created_at": 1700000000, "status": "in_progress", "model": model, "output": []any{}}
	if completeJSON {
		item := map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": conformance.ReplyText, "annotations": []any{}}}}
		resp["status"], resp["output"] = "completed", []any{item}
		resp["usage"] = map[string]any{"input_tokens": conformance.InputTokens, "output_tokens": conformance.OutputTokens, "total_tokens": conformance.InputTokens + conformance.OutputTokens}
		_ = json.NewEncoder(w).Encode(resp)
		return
	}
	ev := func(typ string, fields map[string]any) {
		fields["type"] = typ
		b, _ := json.Marshal(fields)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, b)
		flush()
	}
	ev("response.created", map[string]any{"response": resp})
	for _, frame := range frames {
		var kind struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(frame), &kind)
		var line bytes.Buffer
		if json.Compact(&line, []byte(frame)) == nil {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind.Type, line.Bytes())
			flush()
		}
	}
	if compactionAsked(body) {
		ev("response.output_item.done", map[string]any{"output_index": 0,
			"item": map[string]any{"id": CompactionID, "type": "compaction", "encrypted_content": CompactionContent}})
		resp["status"] = "completed"
		resp["usage"] = map[string]any{"input_tokens": conformance.InputTokens, "output_tokens": conformance.OutputTokens, "total_tokens": conformance.InputTokens + conformance.OutputTokens}
		ev("response.completed", map[string]any{"response": resp})
		return
	}
	ev("response.output_item.added", map[string]any{"output_index": 0, "item": map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}})
	pieces := []string{"Hello", " from the conformance kit."}
	ev("response.output_text.delta", map[string]any{"output_index": 0, "content_index": 0, "item_id": "msg_1", "delta": pieces[0]})
	if hang != nil {
		<-r.Context().Done()
		close(hang)
		return
	}
	ev("response.output_text.delta", map[string]any{"output_index": 0, "content_index": 0, "item_id": "msg_1", "delta": pieces[1]})
	item := map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "status": "completed",
		"content": []any{map[string]any{"type": "output_text", "text": conformance.ReplyText, "annotations": []any{}}}}
	ev("response.output_item.done", map[string]any{"output_index": 0, "item": item})
	resp["status"], resp["output"] = "completed", []any{item}
	resp["usage"] = map[string]any{"input_tokens": conformance.InputTokens, "output_tokens": conformance.OutputTokens, "total_tokens": conformance.InputTokens + conformance.OutputTokens}
	ev("response.completed", map[string]any{"response": resp})
}

func compactionAsked(body map[string]any) bool {
	input, _ := body["input"].([]any)
	if len(input) == 0 {
		return false
	}
	last, _ := input[len(input)-1].(map[string]any)
	return last["type"] == "compaction_trigger"
}

var (
	SpeechAudio = []byte("ID3\x00\xff\xfecodextest-speech\x00")
	FileContent = []byte("\x00\x01codextest-file\xff\xfe")
)

const (
	FileID        = "file-codextest"
	TranscribedAs = "hello from codextest"
)

func (s *Server) openAIAPI(w http.ResponseWriter, r *http.Request) {
	tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	s.requests = append(s.requests, Request{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: body, Raw: raw})
	_, known := s.access[tok]
	s.mu.Unlock()
	if !known {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "Incorrect API key provided", "type": "invalid_request_error", "code": "invalid_api_key"}})
		return
	}
	switch r.URL.Path {
	case "/embeddings":
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "model": body["model"],
			"data":  []any{map[string]any{"object": "embedding", "index": 0, "embedding": []float64{0.25, -0.5, 0.75}}},
			"usage": map[string]any{"prompt_tokens": 4, "total_tokens": 4}})
	case "/audio/speech":
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(SpeechAudio)
	case "/audio/transcriptions":
		writeJSON(w, http.StatusOK, map[string]any{"text": TranscribedAs, "usage": map[string]any{"type": "tokens", "input_tokens": 6, "output_tokens": 3, "total_tokens": 9}})
	case "/files":
		writeJSON(w, http.StatusOK, map[string]any{"id": FileID, "object": "file", "bytes": len(raw), "purpose": "assistants"})
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(FileContent)
	}
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	s.mu.Lock()
	s.listings++
	s.listHeaders = append(s.listHeaders, r.Header.Clone())
	behaviour, known := s.access[tok]
	siwc := s.siwcTokens[tok]
	s.mu.Unlock()
	if behaviour == "refused" {
		refusedToken(w)
		return
	}
	if !known {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "Incorrect API key provided", "type": "invalid_request_error", "code": "invalid_api_key"}})
		return
	}
	if r.URL.Path == "/models" && siwc {
		catalog := s.Catalog
		if catalog == nil {
			catalog = []map[string]any{CatalogEntry("gpt-codextest", 0)}
		}
		writeJSON(w, http.StatusOK, map[string]any{"models": catalog})
		return
	}
	if r.URL.Path == "/backend-api/codex/models" && s.Catalog != nil {
		writeJSON(w, http.StatusOK, map[string]any{"models": s.Catalog})
		return
	}
	data := []any{}
	for _, id := range []string{"gpt-codextest", EmbeddingModel, SpeechModel} {
		data = append(data, map[string]any{"id": id, "object": "model", "owned_by": "codextest"})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

const (
	EmbeddingModel = "text-embedding-codextest"
	SpeechModel    = "gpt-codextest-tts"
)

func CatalogEntry(slug string, priority int) map[string]any {
	levels := []any{}
	for _, effort := range []string{"low", "medium", "high", "xhigh"} {
		levels = append(levels, map[string]any{"effort": effort, "description": effort + " reasoning"})
	}
	return map[string]any{
		"slug": slug, "display_name": slug, "description": "A fake " + slug,
		"default_reasoning_level": "medium", "supported_reasoning_levels": levels,
		"shell_type": "shell_command", "visibility": "list", "supported_in_api": true, "priority": priority,
		"availability_nux": nil, "upgrade": nil, "support_verbosity": true, "default_verbosity": "low",
		"apply_patch_tool_type": "freeform", "web_search_tool_type": "text",
		"truncation_policy": map[string]any{"mode": "tokens", "limit": 10000},
		"context_window":    272000, "input_modalities": []any{"text", "image"}, "experimental_supported_tools": []any{},
		"base_instructions": "You are the fake " + slug + ", a coding agent.", "available_in_plans": []any{PlanType},
		"minimal_client_version": "0.100.0",
	}
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	s.mu.Lock()
	s.requests = append(s.requests, Request{Path: r.URL.Path, Header: r.Header.Clone()})
	behaviour := s.access[tok]
	body := s.Usage
	s.mu.Unlock()
	switch behaviour {
	case "text", "hang":
	case "rate_limited":
		w.Header().Set("Retry-After", "20")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": map[string]string{"type": "rate_limit_error", "message": "Rate limit reached"}})
		return
	default:
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "token expired"}})
		return
	}
	if body == "" {
		body = DefaultUsage
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func (s *Server) quotaExtra(w http.ResponseWriter, r *http.Request) {
	tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	s.mu.Lock()
	s.requests = append(s.requests, Request{Path: r.URL.RequestURI(), Header: r.Header.Clone()})
	behaviour := s.access[tok]
	body := s.ResetCredits
	if r.URL.Path == "/backend-api/subscriptions" {
		body = s.Subscriptions
	} else if s.creditsSet && body == "" {
		body = s.creditsJSONLocked()
	}
	s.mu.Unlock()
	if behaviour != "text" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if body == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func (s *Server) SetResetCredits(credits ...ResetCredit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.credits, s.creditsSet = append([]ResetCredit(nil), credits...), true
}

func (s *Server) ConsumeCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.consumes
}

func (s *Server) BlockConsume() (started <-chan struct{}, release func()) {
	block, begun := make(chan struct{}), make(chan struct{}, 8)
	s.mu.Lock()
	s.consumeBlock, s.consumeStarted = block, begun
	s.mu.Unlock()
	var once sync.Once
	return begun, func() { once.Do(func() { close(block) }) }
}

func (s *Server) creditsJSONLocked() string {
	list := []map[string]any{}
	for _, c := range s.credits {
		if c.Status == "redeemed" {
			continue
		}
		entry := map[string]any{"id": c.ID, "reset_type": "codex_rate_limits", "status": c.Status, "granted_at": "2026-12-01T00:00:00Z",
			"expires_at": nil, "title": nil, "description": nil}
		if c.ExpiresAt != "" {
			entry["expires_at"] = c.ExpiresAt
		}
		if c.Title != "" {
			entry["title"] = c.Title
		}
		list = append(list, entry)
	}
	available := 0
	for _, c := range list {
		if c["status"] == "available" {
			available++
		}
	}
	b, _ := json.Marshal(map[string]any{"available_count": available, "credits": list})
	return string(b)
}

func (s *Server) consume(w http.ResponseWriter, r *http.Request) {
	tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	s.requests = append(s.requests, Request{Path: r.URL.RequestURI(), Header: r.Header.Clone(), Body: body})
	s.consumes++
	behaviour := s.access[tok]
	block, begun := s.consumeBlock, s.consumeStarted
	s.mu.Unlock()
	if begun != nil {
		begun <- struct{}{}
	}
	if block != nil {
		select {
		case <-block:
		case <-r.Context().Done():
			return
		}
	}
	if behaviour != "text" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "token expired"}})
		return
	}
	requestID, _ := body["redeem_request_id"].(string)
	creditID, _ := body["credit_id"].(string)
	s.mu.Lock()
	code, windows := "no_credit", 0
	switch {
	case s.ConsumeCode != "":
		code = s.ConsumeCode
	case s.redeemed[requestID] != "":
		code = "already_redeemed"
	default:
		for i := range s.credits {
			if s.credits[i].ID == creditID && s.credits[i].Status == "available" {
				s.credits[i].Status = "redeemed"
				s.redeemed[requestID] = creditID
				code, windows = "reset", ConsumeWindowsReset
			}
		}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "windows_reset": windows})
}

func refusedToken(w http.ResponseWriter) {
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "token_expired", "message": "Provided authentication token is expired."}})
}

func jwt(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`)) + "." +
		base64.RawURLEncoding.EncodeToString(b) + ".codextest"
}

func random() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
