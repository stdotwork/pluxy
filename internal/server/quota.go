package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/stdotwork/pluxy/internal/quotasource"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const QuotaPath = "/v0/quota"

var errQuotaKey = &llm.Error{Code: llm.CodeAuth, Status: http.StatusUnauthorized, ProviderCode: "invalid_api_key",
	Message: "this route takes a quota key, not a client key: make one with pluxy key quota add"}

func serveQuota(mux *http.ServeMux, src Source, keys *throttle) {
	var plain, detailed quotaSnapshot
	mux.HandleFunc(QuotaPath, accessLog(refuseQuotaMethod))
	mux.HandleFunc("GET "+QuotaPath, accessLog(func(w http.ResponseWriter, r *http.Request) {
		g, release := src.Acquire()

		if e := keys.refusedUnless(g.Config, r, false, g.Config.isQuotaKey); e != nil {
			release()
			if e == errClientKey && g.Config.isClientKey(clientToken(r, false)) {
				e = errQuotaKey
				w.Header().Set("X-Should-Retry", "false")
			}
			chatFormat.writeError(w, e)
			return
		}
		details := r.URL.Query().Get("usage") == "today"
		cache := &plain
		if details {
			cache = &detailed
		}
		body := cache.read(g, details)
		release()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Add("Vary", "Accept")
		if r.Method == http.MethodGet && strings.EqualFold(strings.TrimSpace(r.Header.Get("Accept")), "text/event-stream") {
			cache.stream(w, r, src, details, body)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(body)
	}))
}

type quotaSnapshot struct {
	mu         sync.Mutex
	generation weak.Pointer[Generation]
	expires    time.Time
	body       []byte
}

func (s *quotaSnapshot) read(g *Generation, details bool) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if now.Before(s.expires) && s.generation.Value() == g {
		return s.body
	}
	reply := quotasource.Empty()
	if g.Quota != nil {
		reply = g.Quota(details)
	}
	if details {
		today := &quotasource.Usage{Date: now.Format(time.DateOnly), Enabled: g.Usage != nil}
		if g.Usage != nil {
			sum := g.Usage.Summarize(usage.Filter{Since: now.Truncate(24 * time.Hour)}, time.Hour, 24)
			today.Requests, today.Failed, today.Tokens = sum.Requests, sum.Failure, sum.Tokens.Total
		}
		reply.Today = today
	}
	s.body, _ = json.Marshal(reply)
	s.expires = now.Add(time.Second)
	s.generation = weak.Make(g)
	return s.body
}

func (s *quotaSnapshot) stream(w http.ResponseWriter, r *http.Request, src Source, details bool, body []byte) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	ctrl := http.NewResponseController(w)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	token := clientToken(r, false)
	var last []byte
	var sent time.Time
	for {
		if !bytes.Equal(last, body) || time.Since(sent) >= 15*time.Second {
			_ = ctrl.SetWriteDeadline(time.Now().Add(10 * time.Second))
			var err error
			if bytes.Equal(last, body) {
				_, err = w.Write([]byte(": keepalive\n\n"))
			} else {
				_, err = w.Write(append(append([]byte("data: "), body...), '\n', '\n'))
			}
			if err != nil || ctrl.Flush() != nil {
				return
			}
			_ = ctrl.SetWriteDeadline(time.Time{})
			last, sent = body, time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
		g, release := src.Acquire()
		if !g.Config.isQuotaKey(token) {
			release()
			return
		}
		body = s.read(g, details)
		release()
	}
}

func refuseQuotaMethod(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "GET, HEAD")
	chatFormat.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusMethodNotAllowed, ProviderCode: "method_not_allowed",
		Message: QuotaPath + " takes GET, not " + r.Method})
}
