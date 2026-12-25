package core

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const publicKeyFile = "account-key"

func (c *Core) loadPublicKey() {
	path := filepath.Join(StateDir(c.opts.ConfigPath), publicKeyFile)
	if b, err := private.ReadFile(path); err == nil {
		if key, err := hex.DecodeString(strings.TrimSpace(string(b))); err == nil && len(key) == route.PublicKeyLen {
			c.state.SetPublicKey(key)
			c.coreID = coreIDFrom(key)
			return
		}
		log.Printf("routing: %s is not a key core made: it is replaced, and accounts get new public IDs", path)
	}
	key := route.NewPublicKey()
	if err := private.WritePath(path, []byte(hex.EncodeToString(key)+"\n"), private.WriteOptions{}); err != nil {
		log.Printf("error: routing: saving %s failed, so accounts' public IDs change at the next start: %v", path, err)
	}
	c.state.SetPublicKey(key)
	c.coreID = coreIDFrom(key)
}

func (c *Core) handleRoute(m *server.Management) {
	m.Handle("GET /route", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		model := strings.TrimSpace(q.Get("model"))
		if model == "" {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "model is required")
			return
		}
		pin := strings.TrimSpace(q.Get("account"))
		session := route.NormalizeSession(q.Get("session"))
		if session == "" && strings.TrimSpace(q.Get("session")) != "" {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "session must not hold control characters")
			return
		}
		caller, key := route.Everyone, (*route.PlanKey)(nil)
		if name := strings.TrimSpace(q.Get("key")); name != "" {
			var err error
			if caller, key, err = c.callerNamed(name); err != nil {
				c.writeChangeError(w, err)
				return
			}
		}
		s, release := c.acquire()
		defer release()
		if pin != "" && !c.knowsAccount(s, pin) {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no account %q", pin))
			return
		}
		p := s.Router.Plan(r.Context(), route.PlanRequest{Model: model, Pin: pin, Session: session, Caller: caller})
		p.Key = key
		c.explainProviders(s, &p)
		respond.JSON(w, http.StatusOK, management.RouteReply(p))
	})

	m.Handle("GET /session-pins", func(w http.ResponseWriter, r *http.Request) {
		s, release := c.acquire()
		defer release()
		out := management.SessionPinsReply{Pins: []management.SessionPin{}}
		for _, p := range s.Router.SessionPins() {
			out.Pins = append(out.Pins, c.sessionPin(s, p))
		}
		respond.JSON(w, http.StatusOK, out)
	})

	m.Handle("PUT /session-pins/{session}", func(w http.ResponseWriter, r *http.Request) {
		session, ok := pinnedSession(w, r)
		if !ok {
			return
		}
		var req management.SessionPinRequest
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		name := strings.TrimSpace(req.Account)
		if name == "" {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "account is required")
			return
		}
		s, release := c.acquire()
		defer release()
		a, ok := c.namedAccount(s, name)
		if !ok {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no account %q", name))
			return
		}
		if a.QuotaOnly || c.quotaReader(s, a.Extension) {
			respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf("account %q only shows its quota: pluxy sends it no requests", name))
			return
		}
		respond.JSON(w, http.StatusOK, c.sessionPin(s, s.Router.PinSession(session, a.ID)))
	})

	m.Handle("DELETE /session-pins/{session}", func(w http.ResponseWriter, r *http.Request) {
		session, ok := pinnedSession(w, r)
		if !ok {
			return
		}
		s, release := c.acquire()
		defer release()
		if !s.Router.UnpinSession(session) {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("session %q is not pinned", session))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func pinnedSession(w http.ResponseWriter, r *http.Request) (string, bool) {
	session := route.NormalizeSession(r.PathValue("session"))
	if session == "" {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "session must not be empty or hold control characters")
	}
	return session, session != ""
}

func (c *Core) namedAccount(s *snapshot, name string) (route.Account, bool) {
	if a, ok := c.account(s, name); ok {
		return a, true
	}
	for _, a := range s.Config.Accounts() {
		if c.state.PublicID(a.ID) == name {
			return c.account(s, a.ID)
		}
	}
	for _, r := range c.creds.Records() {
		if c.state.PublicID(r.ID) == name {
			return c.account(s, r.ID)
		}
	}
	return route.Account{}, false
}

func (c *Core) sessionPin(s *snapshot, p route.SessionPin) management.SessionPin {
	out := management.SessionPin{Session: p.Session, ID: p.Account, Name: p.Account, Account: c.state.PublicID(p.Account), Expires: p.Expires.UTC()}
	if a, ok := c.account(s, p.Account); ok {
		out.Name = cmp.Or(a.Name, p.Account)
	}
	return out
}

func (c *Core) knowsAccount(s *snapshot, pin string) bool {
	named := func(id string) bool { return id == pin || c.state.PublicID(id) == pin }
	return slices.ContainsFunc(s.Config.Accounts(), func(a route.Account) bool { return named(a.ID) }) ||
		slices.ContainsFunc(c.creds.Records(), func(r cred.Record) bool { return named(r.ID) })
}

func (c *Core) explainProviders(s *snapshot, p *route.Plan) {
	for i := range p.Order {
		g := s.exts[p.Order[i].Provider]
		if g == nil {
			continue
		}
		if st := g.Status(); st.Failing() {
			p.Order[i].Extension = &route.PlanExtension{State: st.State, Until: st.RetryAt, Why: st.LastError}
		}
	}
	off := map[string][]string{}
	var order []string
	note := func(extension, id string) {
		if extension == "" || s.exts[extension] != nil || slices.Contains(off[extension], id) {
			return
		}
		if _, ok := off[extension]; !ok {
			order = append(order, extension)
		}
		off[extension] = append(off[extension], id)
	}
	for _, a := range s.Config.Accounts() {
		note(a.Extension, a.ID)
	}
	for _, r := range c.creds.Records() {
		note(r.Extension, r.ID)
	}
	for _, ext := range order {
		state := "not_installed"
		if pkg, ok := s.pkgs[ext]; ok {
			state = "turned_off"
			if pkg.Enabled {
				state = "not_running"
			}
		}
		p.ProvidersOff = append(p.ProvidersOff, route.ProviderOff{Provider: ext, State: state, Accounts: off[ext]})
	}
}
