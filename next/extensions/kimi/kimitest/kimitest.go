package kimitest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/wirecase"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

type Request struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

type Server struct {
	*httptest.Server

	Generate              func(w http.ResponseWriter, r *http.Request, req Request)
	Usage, Me             string
	UsageStatus, MeStatus int
	Deny                  bool
	TokenDown             bool
	CodeLifetime          int
	SlowDown              bool

	mu       sync.Mutex
	n        int
	codes    map[string]*code
	access   map[string]bool
	refresh  map[string]bool
	requests []Request
}

type code struct {
	user     string
	approved bool
	deviceID string
	expires  time.Time
}

func New(t testing.TB) *Server {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	s := &Server{codes: map[string]*code{}, access: map[string]bool{}, refresh: map[string]bool{}}
	s.Server = httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(s.serve)))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) Settings() json.RawMessage {
	b, _ := json.Marshal(map[string]string{"base_url": s.URL + "/coding", "auth_base_url": s.URL})
	return b
}

func (s *Server) Grant() (access, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grant()
}

func (s *Server) grant() (string, string) {
	s.n++
	a, r := fmt.Sprintf("kimitest-access-%d", s.n), fmt.Sprintf("kimitest-refresh-%d", s.n)
	s.access[a], s.refresh[r] = true, true
	return a, r
}

func (s *Server) Revoke(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.access, token)
	delete(s.refresh, token)
}

func (s *Server) Approve(userCode string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.codes {
		if c.user == userCode {
			c.approved = true
			return true
		}
	}
	return false
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/oauth/device_authorization" && r.Method == http.MethodPost:
		_ = r.ParseForm()
		s.mu.Lock()
		s.n++
		dc, uc := fmt.Sprintf("kimitest-device-%d", s.n), fmt.Sprintf("KIMI-%04d", s.n)
		life := s.CodeLifetime
		if life == 0 {
			life = 600
		}
		s.codes[dc] = &code{user: uc, deviceID: r.Header.Get("X-Msh-Device-Id"), expires: time.Now().Add(time.Duration(life) * time.Second)}
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"device_code": dc, "user_code": uc, "verification_uri": s.URL + "/device",
			"verification_uri_complete": s.URL + "/device?user_code=" + uc, "expires_in": life, "interval": 1})
	case r.URL.Path == "/api/oauth/token" && r.Method == http.MethodPost:
		s.token(w, r)
	case r.URL.Path == "/coding/v1/models" && r.Method == http.MethodGet:
		tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
		s.mu.Lock()
		ok := s.access[tok]
		s.mu.Unlock()
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "Invalid Authentication: " + tok, "type": "invalid_authentication_error"}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": []map[string]string{{"id": "kimi-for-coding", "object": "model"}}})
	case (r.URL.Path == "/coding/v1/usages" || r.URL.Path == "/coding/v1/me") && r.Method == http.MethodGet:
		s.account(w, r)
	case strings.HasPrefix(r.URL.Path, "/coding/v1/") && r.Method == http.MethodPost:
		tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
		s.mu.Lock()
		ok := s.access[tok]
		s.mu.Unlock()
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "Invalid Authentication", "type": "invalid_authentication_error"}})
			return
		}
		req := Request{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone()}
		req.Body, _ = io.ReadAll(r.Body)
		s.mu.Lock()
		s.requests = append(s.requests, req)
		s.mu.Unlock()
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
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) account(w http.ResponseWriter, r *http.Request) {
	tok, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	s.mu.Lock()
	ok := s.access[tok]
	if ok {
		s.requests = append(s.requests, Request{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone()})
	}
	s.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "Invalid Authentication", "type": "invalid_authentication_error"}})
		return
	}
	body, status := s.Usage, s.UsageStatus
	if body == "" {
		body = DefaultUsage
	}
	if r.URL.Path == "/coding/v1/me" {
		body, status = s.Me, s.MeStatus
		if body == "" {
			body = DefaultMe
		}
	}
	if status != 0 {
		writeJSON(w, status, map[string]any{"error": map[string]string{"message": "the fake was told to fail", "type": "fake_error"}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, body)
}

const DefaultUsage = `{"user":{"userId":"u-fake"},
"usage":{"limit":"100","used":"40","remaining":"60","resetTime":"2026-11-14T00:00:00.123456789Z"},
"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"50","used":"10","remaining":"40","resetTime":"2026-11-09T15:00:00Z"}}],
"usages":{"limit_month_total":{"used_ratio":0.25,"reset_time":"2026-12-01T00:00:00Z"},"limit_month_code":{"used_ratio":0.5,"reset_time":"2026-12-01T00:00:00Z"}}}`

const DefaultMe = `{"user_id":"u-fake","user_level_name":"Andante"}`

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if s.TokenDown {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.PostForm.Get("grant_type") {
	case "urn:ietf:params:oauth:grant-type:device_code":
		c := s.codes[r.PostForm.Get("device_code")]
		switch {
		case c == nil:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		case time.Now().After(c.expires):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expired_token"})
		case s.Deny:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "access_denied"})
		case !c.approved && s.SlowDown:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "slow_down"})
		case !c.approved:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "authorization_pending"})
		default:
			delete(s.codes, r.PostForm.Get("device_code"))
			a, rt := s.grant()
			writeJSON(w, http.StatusOK, map[string]any{"access_token": a, "refresh_token": rt, "expires_in": 3600, "token_type": "Bearer"})
		}
	case "refresh_token":
		rt := r.PostForm.Get("refresh_token")
		if !s.refresh[rt] {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		delete(s.refresh, rt)
		a, nrt := s.grant()
		writeJSON(w, http.StatusOK, map[string]any{"access_token": a, "refresh_token": nrt, "expires_in": 3600, "token_type": "Bearer"})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

const Usage = `{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}`

func StreamText(w http.ResponseWriter, pieces ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for i, p := range pieces {
		t, _ := json.Marshal(p)
		role := ""
		if i == 0 {
			role = `"role":"assistant",`
		}
		fmt.Fprintf(w, "data: {\"id\":\"kimitest\",\"object\":\"chat.completion.chunk\",\"model\":\"k3\",\"choices\":[{\"index\":0,\"delta\":{%s\"content\":%s},\"finish_reason\":null}]}\n\n", role, t)
	}
	fmt.Fprintf(w, "data: {\"id\":\"kimitest\",\"object\":\"chat.completion.chunk\",\"model\":\"k3\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":%s}\n\n", Usage)
	io.WriteString(w, "data: [DONE]\n\n")
}

func JSONText(w http.ResponseWriter, text string) {
	t, _ := json.Marshal(text)
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"id":"kimitest","object":"chat.completion","model":"k3","choices":[{"index":0,"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":%s}`, t, Usage)
}
