package core

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/uipiece"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

func (c *Core) handlePieces(m *server.Management) {
	m.Handle("GET /pieces", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if !onlyParams(w, q, "slot", "account", "request", "package") {
			return
		}
		slot := q.Get("slot")
		if slot == "" {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("slot is required: one of %s", strings.Join(uipiece.SuggestSlots, ", ")))
			return
		}
		if !slices.Contains(uipiece.SuggestSlots, slot) {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("slot must be one of %s", strings.Join(uipiece.SuggestSlots, ", ")))
			return
		}
		pkg := q.Get("package")
		if q.Has("package") && !host.ValidID(pkg) {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("package %q is not a package ID of the form publisher/name", pkg))
			return
		}
		s := c.cur.Load()
		params, ok := c.pieceParams(w, s, q, slot)
		if !ok {
			return
		}
		reply := management.PiecesReply{Slot: slot}
		var wg sync.WaitGroup
		var sg suggestions
		wg.Go(func() { sg = c.suggestions(r.Context(), s, slot, pkg) })
		reply.Pieces = c.readPieces(r.Context(), s, slot, pkg, params)
		wg.Wait()
		reply.Suggestions, reply.More, reply.SuggestionsError, reply.RegistriesRead = sg.list, sg.more, sg.err, sg.read
		respond.JSON(w, http.StatusOK, reply)
	})

	m.Handle("GET /extensions/{publisher}/{name}/pieces/{piece}", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if !onlyParams(w, q, "account", "request") {
			return
		}
		id, piece := manage.PackageID(r), r.PathValue("piece")
		s := c.cur.Load()
		i := slices.IndexFunc(s.pieces, func(p packagePieces) bool { return p.id == id })
		if i < 0 {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no enabled package %s declares pieces", id))
			return
		}
		p := &s.pieces[i]
		j := slices.IndexFunc(p.decls, func(d uipiece.Decl) bool { return d.ID == piece })
		if j < 0 {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("package %s declares no piece %q", id, piece))
			return
		}
		d := p.decls[j]
		params, ok := c.pieceParams(w, s, q, d.Slot)
		if !ok {
			return
		}
		respond.JSON(w, http.StatusOK, c.readPiece(r.Context(), s, p, d, params))
	})
}

func onlyParams(w http.ResponseWriter, q url.Values, known ...string) bool {
	for k, v := range q {
		if !slices.Contains(known, k) {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("unknown query parameter %q (this call takes %s)", k, strings.Join(known, ", ")))
			return false
		}
		if len(v) > 1 {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("query parameter %q is given more than once", k))
			return false
		}
	}
	return true
}

func (c *Core) pieceParams(w http.ResponseWriter, s *snapshot, q url.Values, slot string) (protocol.PieceParams, bool) {
	takes := uipiece.SlotParams(slot)
	for _, name := range []string{"account", "request"} {
		switch {
		case q.Has(name) && !slices.Contains(takes, name):
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("the %s slot takes no %s", slot, name))
			return protocol.PieceParams{}, false
		case slices.Contains(takes, name) && q.Get(name) == "":
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("the %s slot needs %s: the %s its pieces are shown for", slot, name, name))
			return protocol.PieceParams{}, false
		}
	}
	params := protocol.PieceParams{Account: q.Get("account"), Request: q.Get("request")}
	if params.Request != "" && !server.IsTraceID(params.Request) {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "request must be a request's trace ID, such as 20261202093000-0123456789abcdef")
		return protocol.PieceParams{}, false
	}
	if params.Account != "" {
		if _, ok := c.account(s, params.Account); !ok {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no account %q", params.Account))
			return protocol.PieceParams{}, false
		}
	}
	return params, true
}
