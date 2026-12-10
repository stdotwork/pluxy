package core

import (
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const publicKeyFile = "account-key"

func (c *Core) loadPublicKey() {
	path := filepath.Join(StateDir(c.opts.ConfigPath), publicKeyFile)
	if b, err := os.ReadFile(path); err == nil {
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
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", "model is required")
			return
		}
		pin := strings.TrimSpace(q.Get("account"))
		session := route.NormalizeSession(q.Get("session"))
		if session == "" && strings.TrimSpace(q.Get("session")) != "" {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", "session must not hold control characters")
			return
		}
		s, release := c.acquire()
		defer release()
		if pin != "" && !c.knowsAccount(s, pin) {
			manage.WriteError(w, http.StatusNotFound, "not_found", fmt.Sprintf("no account %q: pluxy account list shows them", pin))
			return
		}
		p := s.Router.Plan(r.Context(), route.PlanRequest{Model: model, Pin: pin, Session: session})
		c.explainProviders(s, &p)
		manage.WriteJSON(w, http.StatusOK, management.RouteReply(p))
	})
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
		switch st := g.Status(); st.State {
		case host.StateCrashed, host.StateQuarantined, host.StateStopped:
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
