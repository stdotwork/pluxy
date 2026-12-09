package quotareaderstest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

const OllamaBalance = `{
  "included": {
    "balance_usd": 72.5,
    "allowance_usd": 100,
    "period": {"from": "2026-09-15T09:30:00Z", "until": "2026-10-15T09:30:00Z"}
  },
  "purchased": {"balance_usd": 25}
}`

const OllamaLegacyBalance = `{
  "included": {
    "session": {"remaining_percent": 75, "resets_at": "2026-10-01T07:00:00Z"},
    "weekly": {"remaining_percent": 40, "resets_at": "2026-10-05T00:00:00Z"}
  },
  "purchased": {"balance_usd": 25}
}`

const ZaiLimits = `{
  "data": {
    "limits": [
      {"type": "TOKENS_LIMIT", "percentage": 42},
      {"type": "TIME_LIMIT", "percentage": 10, "currentValue": 100, "usage": 1000}
    ]
  }
}`

type Request struct {
	Method string
	Path   string
	Header http.Header
}

type Reply struct {
	Status int
	Header http.Header
	Body   string
}

type Server struct {
	*httptest.Server

	Ollama *Reply
	Zai    *Reply

	mu       sync.Mutex
	n        int
	keys     map[string]bool
	requests []Request
}

func New(t testing.TB) *Server {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	s := &Server{keys: map[string]bool{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *Server) Settings(service string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"service": service, "base_url": s.URL})
	return b
}

func (s *Server) BaseSettings() json.RawMessage {
	b, _ := json.Marshal(map[string]string{"base_url": s.URL})
	return b
}

func (s *Server) Key() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	k := fmt.Sprintf("quotareaderstest-key-%d", s.n)
	s.keys[k] = true
	return k
}

func (s *Server) Revoke(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.keys, key)
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) valid(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keys[key]
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	s.mu.Lock()
	s.requests = append(s.requests, Request{Method: r.Method, Path: r.URL.RequestURI(), Header: r.Header.Clone()})
	s.mu.Unlock()
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switch r.URL.Path {
	case "/api/balance":
		key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !s.valid(key) {
			write(w, Reply{Status: http.StatusUnauthorized, Body: `{"error":"unauthorized"}`})
			return
		}
		reply := Reply{Status: http.StatusOK, Body: OllamaBalance}
		if s.Ollama != nil {
			reply = *s.Ollama
		}
		write(w, reply)
	case "/api/monitor/usage/quota/limit":
		if !s.valid(r.Header.Get("Authorization")) {
			write(w, Reply{Status: http.StatusUnauthorized, Body: `{"msg":"unauthorized"}`})
			return
		}
		reply := Reply{Status: http.StatusOK, Body: ZaiLimits}
		if s.Zai != nil {
			reply = *s.Zai
		}
		write(w, reply)
	default:
		http.NotFound(w, r)
	}
}

func write(w http.ResponseWriter, r Reply) {
	for k, vs := range r.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(r.Status)
	_, _ = io.WriteString(w, r.Body)
}
