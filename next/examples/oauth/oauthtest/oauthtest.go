package oauthtest

import (
	"cmp"
	"crypto/rand"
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
	"time"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/wirecase"
)

const (
	deviceInterval   = time.Second
	deviceLifetime   = 10 * time.Minute
	abandonAfter     = 3 * time.Second
	defaultAccessTTL = time.Hour
	refreshBuffer    = 100
	deviceGrant      = "urn:ietf:params:oauth:grant-type:device_code"
)

const (
	statusPending  = "pending"
	statusApproved = "approved"
	statusDenied   = "denied"
)

const (
	behaviourText        = "text"
	behaviourHang        = "hang"
	behaviourRateLimited = "rate_limited"
	behaviourAuthFailed  = "auth_failed"
)

type Server struct {
	URL            string
	DenyBrowser    bool
	RefreshDelay   time.Duration
	RefreshFailure string
	DevicePolls    []int
	AccessTTL      func(n int) time.Duration
	Email, UserID  string

	quit chan struct{}

	mu             sync.Mutex
	devices        map[string]*device
	byUser         map[string]*device
	codes          map[string]*authCode
	tokens         map[string]*accessToken
	refresh        map[string]*refreshToken
	issued         int
	refreshCalls   int
	refreshStarted chan struct{}
	gate           chan struct{}
	dropReplies    int
	replyDelay     time.Duration
	chatTokens     []string
	checkTokens    []string
	lastDevice     time.Time
	watching       bool
	abandoned      chan struct{}
	abandonOnce    sync.Once
}

type device struct {
	userCode string
	expires  time.Time
	status   string
	lastPoll time.Time
	used     bool
}

type authCode struct {
	challenge   string
	redirectURI string
	used        bool
}

type family struct{ revoked bool }

type accessToken struct {
	family     *family
	expires    time.Time
	behaviour  string
	cancelled  chan struct{}
	cancelOnce sync.Once
}

type refreshToken struct {
	family *family
	used   bool
}

func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{
		quit:           make(chan struct{}),
		devices:        map[string]*device{},
		byUser:         map[string]*device{},
		codes:          map[string]*authCode{},
		tokens:         map[string]*accessToken{},
		refresh:        map[string]*refreshToken{},
		refreshStarted: make(chan struct{}, refreshBuffer),
		abandoned:      make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/device/code", s.deviceCode)
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("POST /v1/chat", s.chat)
	mux.HandleFunc("GET /v1/me", s.me)
	mux.HandleFunc("GET /v1/quota", s.quota)
	srv := httptest.NewServer(mux)
	s.URL = srv.URL
	t.Cleanup(func() {
		close(s.quit)
		srv.Close()
	})
	return s
}

func (s *Server) ApproveDevice(userCode string) { s.setDevice(userCode, statusApproved) }

func (s *Server) DenyDevice(userCode string) { s.setDevice(userCode, statusDenied) }

func (s *Server) setDevice(userCode, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.byUser[userCode]
	if !ok {
		panic(fmt.Sprintf("oauthtest: no device login shows user code %q", userCode))
	}
	d.status = status
}

func (s *Server) DeviceAbandoned() <-chan struct{} { return s.abandoned }

func (s *Server) checkAbandoned() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if left := abandonAfter - time.Since(s.lastDevice); left > 0 {
		time.AfterFunc(left, s.checkAbandoned)
		return
	}
	s.watching = false
	s.abandonOnce.Do(func() { close(s.abandoned) })
}

func (s *Server) IssueToken(behaviour string) string {
	switch behaviour {
	case behaviourText, behaviourHang, behaviourRateLimited, behaviourAuthFailed:
	default:
		panic(fmt.Sprintf("oauthtest: unknown token behaviour %q", behaviour))
	}
	tok := randomToken()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[tok] = &accessToken{behaviour: behaviour}
	return tok
}

func (s *Server) IssueHang() (token string, cancelled <-chan struct{}) {
	ch := make(chan struct{})
	tok := randomToken()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[tok] = &accessToken{behaviour: behaviourHang, cancelled: ch}
	return tok, ch
}

func (s *Server) ChatTokens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.chatTokens...)
}

func (s *Server) CheckTokens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.checkTokens...)
}

func (s *Server) Grant() (access, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.issueLocked(nil, time.Now())
	return t.AccessToken, t.RefreshToken
}

func (s *Server) RevokeAccess(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tokens, token)
}

func (s *Server) RefreshCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refreshCalls
}

func (s *Server) RefreshStarted() <-chan struct{} { return s.refreshStarted }

// DropRefreshReplies makes the next n refreshes spend their refresh token and issue a new pair, as a
// rotating provider does, then close the connection without answering: the reply is lost.
func (s *Server) DropRefreshReplies(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropReplies = n
}

// SlowRefreshReplies makes each refresh spend its refresh token and issue a new pair at once, as a
// rotating provider does, then wait d before it answers, whether or not the caller still waits.
func (s *Server) SlowRefreshReplies(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replyDelay = d
}

func (s *Server) BlockRefresh() (release func()) {
	gate := make(chan struct{})
	s.mu.Lock()
	s.gate = gate
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			if s.gate == gate {
				s.gate = nil
			}
			s.mu.Unlock()
			close(gate)
		})
	}
}

func (s *Server) deviceCode(w http.ResponseWriter, _ *http.Request) {
	now := time.Now()
	dc, uc := randomToken(), userCode()
	d := &device{userCode: uc, expires: now.Add(deviceLifetime), status: statusPending}
	s.mu.Lock()
	s.devices[dc] = d
	s.byUser[uc] = d
	s.lastDevice = now
	if !s.watching {
		s.watching = true
		time.AfterFunc(abandonAfter, s.checkAbandoned)
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"device_code":               dc,
		"user_code":                 uc,
		"verification_uri":          s.URL + "/device",
		"verification_uri_complete": s.URL + "/device?user_code=" + url.QueryEscape(uc),
		"expires_in":                int64(deviceLifetime / time.Second),
		"interval":                  int64(deviceInterval / time.Second),
	})
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("response_type") != "code" {
		writeError(w, "unsupported_response_type")
		return
	}
	if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" {
		writeError(w, "invalid_request")
		return
	}
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Scheme == "" {
		writeError(w, "invalid_request")
		return
	}
	out := redirect.Query()
	s.mu.Lock()
	if s.DenyBrowser {
		out.Set("error", "access_denied")
	} else {
		code := randomToken()
		s.codes[code] = &authCode{challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri")}
		out.Set("code", code)
	}
	out.Set("state", q.Get("state"))
	s.mu.Unlock()
	redirect.RawQuery = out.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeError(w, "invalid_request")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case deviceGrant:
		s.deviceToken(w, r)
	case "authorization_code":
		s.codeToken(w, r)
	case "refresh_token":
		s.refreshToken(w, r)
	default:
		writeError(w, "unsupported_grant_type")
	}
}

func (s *Server) deviceToken(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.DevicePolls) > 0 {
		status := s.DevicePolls[0]
		s.DevicePolls = s.DevicePolls[1:]
		s.lastDevice = now
		http.Error(w, "try again later", status)
		return
	}
	d, ok := s.devices[r.PostForm.Get("device_code")]
	if !ok || d.used {
		writeError(w, "invalid_grant")
		return
	}
	s.lastDevice = now
	if now.After(d.expires) {
		writeError(w, "expired_token")
		return
	}
	tooSoon := !d.lastPoll.IsZero() && now.Sub(d.lastPoll) < deviceInterval
	d.lastPoll = now
	switch {
	case tooSoon:
		writeError(w, "slow_down")
	case d.status == statusPending:
		writeError(w, "authorization_pending")
	case d.status == statusDenied:
		writeError(w, "access_denied")
	default:
		d.used = true
		writeJSON(w, http.StatusOK, s.issueLocked(nil, now))
	}
}

func (s *Server) codeToken(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.codes[r.PostForm.Get("code")]
	if !ok || c.used {
		writeError(w, "invalid_grant")
		return
	}
	c.used = true
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if r.PostForm.Get("redirect_uri") != c.redirectURI || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge {
		writeError(w, "invalid_grant")
		return
	}
	writeJSON(w, http.StatusOK, s.issueLocked(nil, time.Now()))
}

func (s *Server) refreshToken(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.refreshCalls++
	select {
	case s.refreshStarted <- struct{}{}:
	default:
	}
	gate := s.gate
	s.mu.Unlock()

	if gate != nil {
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		case <-s.quit:
			return
		}
	}
	if s.RefreshDelay > 0 {
		select {
		case <-time.After(s.RefreshDelay):
		case <-r.Context().Done():
			return
		case <-s.quit:
			return
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.RefreshFailure {
	case "unavailable":
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "temporarily_unavailable"})
		return
	case "invalid_grant":
		writeError(w, "invalid_grant")
		return
	}
	rt, ok := s.refresh[r.PostForm.Get("refresh_token")]
	if !ok {
		writeError(w, "invalid_grant")
		return
	}
	if rt.used || rt.family.revoked {
		rt.family.revoked = true
		writeError(w, "invalid_grant")
		return
	}
	rt.used = true
	set := s.issueLocked(rt.family, time.Now())
	if s.dropReplies > 0 {
		s.dropReplies--
		hangUp(w)
		return
	}
	if d := s.replyDelay; d > 0 {
		s.mu.Unlock()
		select {
		case <-time.After(d):
		case <-s.quit:
		}
		s.mu.Lock()
	}
	writeJSON(w, http.StatusOK, set)
}

func hangUp(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		panic(err)
	}
	conn.Close()
}

func (s *Server) issueLocked(fam *family, now time.Time) tokenSet {
	if fam == nil {
		fam = &family{}
	}
	s.issued++
	ttl := defaultAccessTTL
	if s.AccessTTL != nil {
		ttl = s.AccessTTL(s.issued)
	}
	access, refresh := randomToken(), randomToken()
	s.tokens[access] = &accessToken{family: fam, expires: now.Add(ttl), behaviour: behaviourText}
	s.refresh[refresh] = &refreshToken{family: fam}
	return tokenSet{
		AccessToken:  access,
		RefreshToken: refresh,
		TokenType:    "Bearer",
		ExpiresIn:    int64(ttl / time.Second),
		Email:        cmp.Or(s.Email, "user@example.test"),
		UserID:       cmp.Or(s.UserID, "user-1"),
	}
}

const QuotaResetsAt = 1_900_000_000

func (s *Server) quota(w http.ResponseWriter, r *http.Request) {
	bearer, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	s.mu.Lock()
	tok, ok := s.tokens[bearer]
	valid := ok && (tok.family == nil || !tok.family.revoked) && (tok.expires.IsZero() || time.Now().Before(tok.expires))
	s.mu.Unlock()
	if !valid {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return
	}
	used := 25
	if tok.behaviour == behaviourRateLimited {
		used = 100
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan": "test", "window": map[string]any{"used_percent": used, "resets_at": QuotaResetsAt, "seconds": 18000}})
}

type tokenSet struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Email        string `json:"email"`
	UserID       string `json:"user_id"`
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	bearer, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	s.mu.Lock()
	s.checkTokens = append(s.checkTokens, bearer)
	tok, ok := s.tokens[bearer]
	valid := ok && (tok.family == nil || !tok.family.revoked) && (tok.expires.IsZero() || time.Now().Before(tok.expires)) &&
		tok.behaviour != behaviourAuthFailed
	s.mu.Unlock()
	if !valid {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"account": "example"})
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	var bearer string
	if b, ok := wirecase.Bearer(r.Header.Get("Authorization")); ok {
		bearer = b
	}
	s.mu.Lock()
	s.chatTokens = append(s.chatTokens, bearer)
	tok, ok := s.tokens[bearer]
	valid := ok && (tok.family == nil || !tok.family.revoked) && (tok.expires.IsZero() || time.Now().Before(tok.expires))
	s.mu.Unlock()
	if !valid {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
		return
	}
	_, _ = io.Copy(io.Discard, r.Body)

	switch tok.behaviour {
	case behaviourRateLimited:
		w.Header().Set("Retry-After", "20")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited"})
	case behaviourAuthFailed:
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "auth_failed"})
	case behaviourHang:
		send := newLines(w)
		send(map[string]any{"delta": "Hold on"})
		select {
		case <-r.Context().Done():
			tok.cancelOnce.Do(func() {
				if tok.cancelled != nil {
					close(tok.cancelled)
				}
			})
		case <-s.quit:
		}
	default:
		before, after, _ := strings.Cut(conformance.ReplyText, " the")
		send := newLines(w)
		send(map[string]any{"delta": before})
		send(map[string]any{"delta": " the" + after})
		send(map[string]any{"done": true, "input_tokens": conformance.InputTokens, "output_tokens": conformance.OutputTokens})
	}
}

func newLines(w http.ResponseWriter) func(v any) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	rc := http.NewResponseController(w)
	return func(v any) {
		_ = json.NewEncoder(w).Encode(v)
		_ = rc.Flush()
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": code})
}

func userCode() string {
	s := strings.ToUpper(rand.Text())
	return s[:4] + "-" + s[4:8]
}

func randomToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
