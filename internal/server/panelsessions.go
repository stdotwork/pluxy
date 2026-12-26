package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	sessionPath      = "/panel/sessions"
	sessionPrefix    = "pxs_"
	maxPanelSessions = 64
	maxPanelFailures = 20
)

type panelSession struct {
	view              management.PanelSession
	token, generation [sha256.Size]byte
	local             bool
	lifetime          context.Context
	end               context.CancelFunc
}

type panelSessions struct {
	mu     sync.Mutex
	active []*panelSession
	failed []management.PanelFailure
}

func panelDevice(r *http.Request) string {
	ua := r.UserAgent()
	for _, os := range []string{"iPhone", "iPad", "Android", "Windows", "Macintosh", "CrOS", "Linux"} {
		if strings.Contains(ua, os) {
			switch os {
			case "Macintosh":
				return "Mac"
			case "CrOS":
				return "Chromebook"
			}
			return os
		}
	}
	return "Browser"
}

func (s *panelSessions) failure(r *http.Request, why string) {
	if r.Method != http.MethodPost || r.URL.Path != ManagementPrefix+sessionPath && r.URL.Path != ManagementPrefix+panelSignInPath {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = append(s.failed, management.PanelFailure{Device: panelDevice(r), Address: ClientIP(r).String(), At: time.Now().UTC(), Reason: why})
	if len(s.failed) > maxPanelFailures {
		s.failed = s.failed[1:]
	}
}

func (s *panelSessions) prune(key [sha256.Size]byte) {
	s.active = slices.DeleteFunc(s.active, func(p *panelSession) bool {
		if p.generation == key && p.lifetime.Err() == nil {
			return false
		}
		p.end()
		return true
	})
}

func (s *panelSessions) issue(r *http.Request, generation [sha256.Size]byte, local, remember bool) string {
	token := sessionPrefix + rand.Text()
	duration := 12 * time.Hour
	if remember {
		duration = 30 * 24 * time.Hour
	}
	now := time.Now().UTC()
	p := &panelSession{view: management.PanelSession{ID: rand.Text(), Device: panelDevice(r), Address: ClientIP(r).String(), Since: now, LastSeen: now, Expires: now.Add(duration)}, token: sha256.Sum256([]byte(token)), generation: generation, local: local}
	p.lifetime, p.end = context.WithTimeout(context.Background(), duration)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(generation)
	if len(s.active) >= maxPanelSessions {
		s.active[0].end()
		s.active = s.active[1:]
	}
	s.active = append(s.active, p)
	return token
}

func (s *panelSessions) lookup(token string, generation [sha256.Size]byte, here bool) context.Context {
	digest := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(generation)
	for _, p := range s.active {
		if p.token == digest && (!p.local || here) {
			p.view.LastSeen = time.Now().UTC()
			return p.lifetime
		}
	}
	return nil
}

func (m *Management) sessionRequest(w http.ResponseWriter, r *http.Request, token string, cfg *Config, here bool) {
	lifetime := m.sessions.lookup(token, cfg.managementKeyDigest(), here)
	if lifetime == nil {
		respond.Error(w, http.StatusUnauthorized, "unauthorized", "this panel session has ended, sign in again")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()
	w.Header().Set("Cache-Control", "no-store")
	m.route(w, r.WithContext(ctx))
}

type loginGeneration struct{}

func (m *Management) startSession(w http.ResponseWriter, r *http.Request) {
	generation, ok := r.Context().Value(loginGeneration{}).([sha256.Size]byte)
	if !ok {
		respond.Error(w, http.StatusForbidden, "management_key_required", "sign in with the management key")
		return
	}
	var input struct {
		Remember bool `json:"remember"`
	}
	if !respond.ReadStrict(w, r, &input) {
		return
	}
	token := m.sessions.issue(r, generation, false, input.Remember)
	respond.JSON(w, http.StatusOK, management.PanelSignInReply{Key: token})
}

func (m *Management) confirmSession(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Check string `json:"check"`
	}
	if !respond.ReadStrict(w, r, &input) {
		return
	}
	if _, err := hex.DecodeString(input.Check); len(input.Check) != 16 || err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_check", "expected a 16 digit hexadecimal reference")
		return
	}
	if !FromThisMachine(r) {
		token, _ := wirecase.Bearer(r.Header.Get("Authorization"))
		digest := sha256.Sum256([]byte(token))
		s := &m.sessions
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, p := range s.active {
			if p.token == digest {
				p.view.Check = input.Check
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
	}
	respond.Error(w, http.StatusForbidden, "remote_session_required", "confirm from a signed-in browser on another device")
}

func (m *Management) listSessions(w http.ResponseWriter, r *http.Request) {
	token, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	digest := sha256.Sum256([]byte(token))
	s := &m.sessions
	s.mu.Lock()
	s.prune(m.cfg().managementKeyDigest())
	out := management.PanelSessions{Sessions: []management.PanelSession{}, Failures: append([]management.PanelFailure{}, s.failed...)}
	for _, p := range s.active {
		item := p.view
		item.Current = p.token == digest
		out.Sessions = append(out.Sessions, item)
	}
	s.mu.Unlock()
	slices.Reverse(out.Sessions)
	slices.Reverse(out.Failures)
	respond.JSON(w, http.StatusOK, out)
}

func (m *Management) endSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	token, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	digest := sha256.Sum256([]byte(token))
	s := &m.sessions
	s.mu.Lock()
	s.active = slices.DeleteFunc(s.active, func(p *panelSession) bool {
		if p.view.ID != id && !(id == "current" && p.token == digest) {
			return false
		}
		p.end()
		return true
	})
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
