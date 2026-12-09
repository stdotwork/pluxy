package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/next/internal/jsonerr"
	"github.com/stdotwork/pluxy/next/internal/server"
)

const (
	EndedByHome = "unlinked by home"
	idChanged   = "this device's core id changed since it linked: remove it on the home, then link it again"
)

type Gate interface {
	CheckToken(w http.ResponseWriter, r *http.Request, what string, valid func(token string) bool) (string, bool)
}

const tokenWhat = "link tokens"

func (h *Home) Handler(gate Gate) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+requestsPath, h.serveAsk)
	mux.HandleFunc("GET "+requestsPath+"/{id}", func(w http.ResponseWriter, r *http.Request) { h.serveAnswer(w, r, gate) })
	mux.HandleFunc("DELETE "+requestsPath+"/{id}", func(w http.ResponseWriter, r *http.Request) { h.serveWithdraw(w, r, gate) })
	mux.HandleFunc("GET "+connectPath, func(w http.ResponseWriter, r *http.Request) { h.serveConnect(w, r, gate) })
	mux.HandleFunc("DELETE "+devicePath, func(w http.ResponseWriter, r *http.Request) { h.serveLeave(w, r, gate) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.Active() {
			writeError(w, http.StatusNotFound, "not_found", "404 page not found")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if h.devices.broken != nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable", "this home cannot read its devices file; its owner has to fix it")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (h *Home) ServeDescriptor(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, h.Descriptor())
}

func (h *Home) serveAsk(w http.ResponseWriter, r *http.Request) {
	var b askBody
	if !readJSON(w, r, &b) {
		return
	}
	b.Name, b.OS, b.Version = clean(b.Name), clean(b.OS), clean(b.Version)
	if !validCoreID(b.CoreID) || b.Name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "a link request needs the device's core_id (32 hex digits) and a name")
		return
	}
	if b.CoreID == h.self.CoreID {
		writeError(w, http.StatusConflict, "conflict", "this is the pluxy asking: a pluxy cannot link to itself")
		return
	}
	reply, err := h.ask(b, server.ClientIP(r).String())
	switch {
	case errors.Is(err, ErrClosed):
		writeError(w, http.StatusForbidden, "link_closed", err.Error())
	case errors.Is(err, ErrTooMany):
		writeError(w, http.StatusTooManyRequests, "too_many_requests", err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	default:
		writeJSON(w, http.StatusAccepted, reply)
	}
}

func (h *Home) requestOf(w http.ResponseWriter, r *http.Request, gate Gate) (*request, bool) {
	if !h.knows(r.PathValue("id")) {
		writeError(w, http.StatusNotFound, "not_found", "no such link request: it expired, was withdrawn or was never made")
		return nil, false
	}
	var req *request
	_, ok := gate.CheckToken(w, r, tokenWhat, func(secret string) bool {
		var ok bool
		req, ok = h.requestFor(r.PathValue("id"), secret)
		return ok
	})
	return req, ok
}

func (h *Home) serveAnswer(w http.ResponseWriter, r *http.Request, gate Gate) {
	req, ok := h.requestOf(w, r, gate)
	if !ok {
		return
	}
	if h.answerOf(req).State == answerPending && r.URL.Query().Get("wait") != "" {
		t := time.NewTimer(longPoll)
		defer t.Stop()
		select {
		case <-req.done:
		case <-t.C:
		case <-r.Context().Done():
			return
		}
	}
	a := h.answerOf(req)
	if a.State == answerPending && !h.now().Before(req.view.ExpiresAt) || a.State == "" {
		writeError(w, http.StatusNotFound, "not_found", "the link request expired or was withdrawn")
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (h *Home) serveWithdraw(w http.ResponseWriter, r *http.Request, gate Gate) {
	req, ok := h.requestOf(w, r, gate)
	if !ok {
		return
	}
	if err := h.withdraw(req); err != nil {
		log.Printf("error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "the home could not save its devices file")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Home) deviceOf(w http.ResponseWriter, r *http.Request, gate Gate) (storedDevice, bool) {
	var d storedDevice
	_, ok := gate.CheckToken(w, r, tokenWhat, func(token string) bool {
		var ok bool
		d, ok = h.deviceFor(token)
		return ok
	})
	return d, ok
}

func (h *Home) serveLeave(w http.ResponseWriter, r *http.Request, gate Gate) {
	d, ok := h.deviceOf(w, r, gate)
	if !ok {
		return
	}
	if _, err := h.Remove(d.ID); err != nil && !errors.Is(err, ErrNotFound) {
		log.Printf("error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "the home could not save its devices file")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type homeConn struct {
	peer
	address string
	since   time.Time
	mu      sync.Mutex
	last    time.Time
	once    sync.Once
	cancel  context.CancelFunc
	leases  chan struct{}
}

func (c *homeConn) poke() {
	select {
	case c.leases <- struct{}{}:
	default:
	}
}

func (h *Home) sendLeases(ctx context.Context, c *homeConn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.leases:
		}
		accounts, keep := h.lending()
		if accounts == nil {
			continue
		}
		if err := c.send(ctx, leasesMessage{Type: msgLeases, Accounts: accounts, Keep: keep}); err != nil {
			c.end("")
			return
		}
	}
}

func (c *homeConn) seen() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

func (c *homeConn) touch(t time.Time) {
	c.mu.Lock()
	c.last = t
	c.mu.Unlock()
}

func (c *homeConn) end(why string) {
	c.once.Do(func() {
		if why == EndedByHome || why == idChanged {
			_ = c.send(context.Background(), message{Type: msgUnlinked, Reason: why})
			_ = c.ws.Close(websocket.StatusNormalClosure, "unlinked")
		} else {
			_ = c.ws.Close(websocket.StatusGoingAway, why)
		}
		c.cancel()
	})
}

func (h *Home) serveConnect(w http.ResponseWriter, r *http.Request, gate Gate) {
	d, ok := h.deviceOf(w, r, gate)
	if !ok {
		return
	}
	base, done, ok := h.handling()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "this pluxy is stopping")
		return
	}
	defer done()
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	ws.SetReadLimit(maxMessage)
	ctx, cancel := context.WithCancel(base)
	defer cancel()
	now := h.stamp()
	c := &homeConn{peer: peer{ws: ws}, address: server.ClientIP(r).String(), since: now, last: now, cancel: cancel, leases: make(chan struct{}, 1)}
	hctx, hcancel := context.WithTimeout(ctx, helloWithin)
	var hello message
	err = wsjson.Read(hctx, ws, &hello)
	hcancel()
	if err != nil || hello.Type != msgHello {
		_ = ws.Close(websocket.StatusPolicyViolation, "the link starts with hello")
		return
	}
	if hello.CoreID != d.ID {
		c.end(idChanged)
		return
	}
	hello.Name, hello.Version, hello.OS = clean(hello.Name), clean(hello.Version), clean(hello.OS)
	if err := c.send(ctx, message{Type: msgHello, CoreID: h.self.CoreID, Name: h.self.Name, Version: h.self.Version, OS: h.self.OS}); err != nil {
		_ = ws.CloseNow()
		return
	}
	if !h.connected(d, c, hello) {
		c.end(EndedByHome)
		return
	}
	log.Printf("link: %s (%s) connected from %s", d.Name, d.ID, c.address)
	c.poke()
	go h.sendLeases(ctx, c)
	defer func() {
		h.disconnected(d.ID, c)
		c.end("")
		log.Printf("link: %s (%s) disconnected", d.Name, d.ID)
	}()
	_ = c.serve(ctx, h.fromDevice(c, d.ID), func() { c.touch(h.stamp()) })
}

func (h *Home) fromDevice(c *homeConn, device string) handlers {
	return handlers{
		msgPing: func(ctx context.Context, _ json.RawMessage) error { return c.send(ctx, message{Type: msgPong}) },
		msgLeaseAsk: on(func(_ context.Context, m leaseAsk) error {
			h.mu.Lock()
			f := h.onAsk
			h.mu.Unlock()
			if f != nil && wordy(strings.ReplaceAll(m.ID, ".", "_"), 128) {
				f(device, m.ID)
			}
			return nil
		}),
	}
}

func validCoreID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

func clean(s string) string { return cleanTo(s, maxName) }

func cleanTo(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > most {
		s = string(r[:most])
	}
	return s
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "invalid_request", fmt.Sprintf("the body is larger than %d bytes", maxBody))
		return false
	}
	if err := json.Unmarshal(b, v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "request body: "+jsonerr.Text(err, v))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, kind, msg string) {
	writeJSON(w, code, map[string]any{"error": map[string]string{"code": kind, "message": msg}})
}
