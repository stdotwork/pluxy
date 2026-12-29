package link

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	EndedByHome = "unlinked by home"
	idChanged   = "this device's core id changed since it linked: remove it on your home, then link it again"
	shareEnded  = "your home stopped sharing core"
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
	mux.HandleFunc("POST "+joinPath, func(w http.ResponseWriter, r *http.Request) { h.serveJoin(w, r, gate) })
	mux.HandleFunc("GET "+connectPath, func(w http.ResponseWriter, r *http.Request) { h.serveConnect(w, r, gate) })
	mux.HandleFunc("DELETE "+devicePath, func(w http.ResponseWriter, r *http.Request) { h.serveLeave(w, r, gate) })
	mux.HandleFunc("POST "+replacedPath, func(w http.ResponseWriter, r *http.Request) { h.serveReplacement(w, r, gate) })
	mux.HandleFunc("POST "+movesPath, func(w http.ResponseWriter, r *http.Request) { h.serveMove(w, r, gate) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.Active() {
			respond.Error(w, http.StatusNotFound, "not_found", "404 page not found")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if h.devices.broken != nil {
			respond.Error(w, http.StatusServiceUnavailable, "unavailable", "this home cannot read its devices file; its owner has to fix it")
			return
		}
		respond.Mux(mux, w, r, "link")
	})
}

func (h *Home) ServeDescriptor(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	respond.JSON(w, http.StatusOK, h.Descriptor())
}

func (h *Home) askOf(w http.ResponseWriter, r *http.Request) (askBody, bool) {
	var b askBody
	if raw, ok := respond.Body(w, r, maxBody); !ok || !respond.Decode(w, raw, &b) {
		return askBody{}, false
	}
	b.Name, b.OS, b.Version = clean(b.Name), clean(b.OS), clean(b.Version)
	if !ValidCoreID(b.CoreID) || b.Name == "" {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "a link request needs the device's core_id (32 hex digits) and a name")
		return askBody{}, false
	}
	if b.CoreID == h.self.CoreID {
		respond.Error(w, http.StatusConflict, "conflict", "this is the pluxy asking: a pluxy cannot link to itself")
		return askBody{}, false
	}
	return b, true
}

func (h *Home) serveAsk(w http.ResponseWriter, r *http.Request) {
	b, ok := h.askOf(w, r)
	if !ok {
		return
	}
	reply, err := h.ask(b, server.ClientIP(r).String())
	switch {
	case errors.Is(err, ErrClosed):
		respond.Error(w, http.StatusForbidden, "link_closed", err.Error())
	case errors.Is(err, ErrTooMany):
		respond.Error(w, http.StatusTooManyRequests, "too_many_requests", err.Error())
	case err != nil:
		respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
	default:
		respond.JSON(w, http.StatusAccepted, reply)
	}
}

func (h *Home) requestOf(w http.ResponseWriter, r *http.Request, gate Gate) (*request, bool) {
	if !h.knows(r.PathValue("id")) {
		respond.Error(w, http.StatusNotFound, "not_found", "no such link request: it expired, was withdrawn or was never made")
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
		respond.Error(w, http.StatusNotFound, "not_found", "the link request expired or was withdrawn")
		return
	}
	respond.JSON(w, http.StatusOK, a)
}

func (h *Home) serveWithdraw(w http.ResponseWriter, r *http.Request, gate Gate) {
	req, ok := h.requestOf(w, r, gate)
	if !ok {
		return
	}
	if err := h.withdraw(req); err != nil {
		log.Printf("error: %v", err)
		respond.Error(w, http.StatusInternalServerError, "internal", "your home could not save its devices file")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Home) deviceOf(w http.ResponseWriter, r *http.Request, gate Gate) (storedDevice, bool) {
	var d storedDevice
	if token, _ := wirecase.Bearer(r.Header.Get("Authorization")); token != "" && h.lostDevice(token) {
		respond.Error(w, http.StatusServiceUnavailable, "unavailable", "this home lost its list of linked devices; unlink this one and link it again")
		return d, false
	}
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
	if r.URL.Query().Get("reason") != "unlink" {
		if err := h.olderDeviceLeft(d); err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", "the home could not pause renewals")
			return
		}
	}
	if _, err := h.remove(d.ID, d.TokenSHA256); err != nil && !errors.Is(err, ErrNotFound) {
		log.Printf("error: %v", err)
		respond.Error(w, http.StatusInternalServerError, "internal", "your home could not save its devices file")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type homeConn struct {
	peer
	address string
	proxied bool
	since   time.Time
	mu      sync.Mutex
	last    time.Time
	once    sync.Once
	home    context.Context
	cancel  context.CancelFunc
	wake    chan struct{}
	again   chan struct{}

	reported     bool
	tellsRouting bool
	settings     settingsDelivery
	relinked     bool
	update       *management.DeviceUpdate
	installs     bool
	limits       bool

	toldComputers time.Time
	movedTo       string
}

func (c *homeConn) poke() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (h *Home) sendShared(ctx context.Context, c *homeConn, device, sentName string) {
	var sentLeases, sentKeys, sentAddresses uint64
	var sentLimit, sentClientKeys *[]string
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-c.again:
			sentLeases = 0
		}
		limit, clientKeys, linked := h.limitsOf(device)
		if !linked {
			return
		}
		if limit != sentLimit {
			sentLimit, sentLeases, sentKeys = limit, 0, 0
		}
		if sentClientKeys != clientKeys {
			sentClientKeys, sentKeys = clientKeys, 0
		}
		err := sendCopy(ctx, h, c, &h.sharedKeys, &sentKeys, keysFor(limit, clientKeys, c.limits))
		if err == nil {
			err = h.sendSettings(ctx, c, limit)
		}
		if err == nil {
			err = sendCopy(ctx, h, c, &h.sharedAddresses, &sentAddresses, addressesOut)
		}
		if name := h.nameOf(device); err == nil && name != sentName {
			sentName = name
			err = c.send(ctx, message{Type: msgName, Name: name})
		}
		if err != nil {
			c.end("")
			return
		}
		accounts, keep, keys, rev := h.lending(limit, c.limits)
		if accounts == nil || rev == sentLeases {
			continue
		}
		h.recordKeys(device, keys)
		if err := c.send(ctx, leasesMessage{Type: msgLeases, Accounts: accounts, Keep: keep, Now: h.now().Unix()}); err != nil {
			c.end("")
			return
		}
		sentLeases = rev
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
		waitUntilDone(c.home, func() {
			if why == EndedByHome || why == idChanged {
				_ = c.send(c.home, message{Type: msgUnlinked, Reason: why, MovedTo: c.movedTo})
				_ = c.ws.Close(websocket.StatusNormalClosure, "unlinked")
			} else {
				_ = c.ws.Close(websocket.StatusGoingAway, why)
			}
		})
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
		respond.Error(w, http.StatusServiceUnavailable, "unavailable", "this pluxy is stopping")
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
	c := &homeConn{peer: peer{ws: ws}, address: server.ClientIP(r).String(), proxied: server.ThroughLocalProxy(r), since: now, last: now, home: base, cancel: cancel, wake: make(chan struct{}, 1), again: make(chan struct{}, 1)}
	hctx, hcancel := context.WithTimeout(ctx, helloWithin)
	var hello message
	err = wsjson.Read(hctx, ws, &hello)
	hcancel()
	if err != nil || hello.Type != msgHello {
		waitUntilDone(base, func() { _ = ws.Close(websocket.StatusPolicyViolation, "the link starts with hello") })
		return
	}
	if hello.CoreID != d.ID {
		c.end(idChanged)
		return
	}
	c.limits = slices.Contains(hello.Tells, tellsLimits)
	c.tellsRouting = slices.Contains(hello.Tells, tellsRouting)
	hello.Name, hello.Version, hello.OS = clean(hello.Name), clean(hello.Version), clean(hello.OS)
	if err := c.send(ctx, message{Type: msgHello, CoreID: h.self.CoreID, Name: h.self.Name, Version: h.self.Version, OS: h.self.OS, Tells: []string{msgComputers, tellsLimits, msgSpend}}); err != nil {
		_ = ws.CloseNow()
		return
	}
	if !h.connected(d, c, hello) {
		c.end(EndedByHome)
		return
	}
	var sharing sync.WaitGroup
	defer func() {
		replaced := h.disconnected(d.ID, c)
		c.end("")
		sharing.Wait()
		if !replaced {
			log.Printf("link: %s (%s) disconnected", d.Name, d.ID)
		}
	}()
	log.Printf("link: %s (%s) connected from %s", d.Name, d.ID, c.address)
	if seq, _, _ := h.usageSeq(d.ID); c.send(ctx, usageAck{Type: msgUsageAck, Seq: seq}) != nil {
		return
	}
	c.poke()
	sharing.Go(func() { h.sendShared(ctx, c, d.ID, hello.Name) })
	_ = c.serve(ctx, h.fromDevice(c, d.ID), func() { c.touch(h.stamp()) })
}

func (h *Home) fromDevice(c *homeConn, device string) handlers {
	return handlers{
		msgPing:         func(ctx context.Context, _ json.RawMessage) error { return c.send(ctx, message{Type: msgPong}) },
		msgUpdateStatus: on(func(_ context.Context, u management.DeviceUpdate) error { h.takeUpdate(c, device, u); return nil }),
		msgMissing: on(func(_ context.Context, m missingMessage) error {
			h.takeMissing(c, device, m)
			return nil
		}),
		msgSpend: on(func(ctx context.Context, m SpendRequest) error { return h.answerSpend(ctx, c, device, m) }),
		msgUsage: on(func(ctx context.Context, m usageMessage) error { return h.takeUsage(ctx, c, device, m) }),
		msgStatus: on(func(_ context.Context, m statusMessage) error {
			h.takeStatus(c, device, m)
			return nil
		}),
		msgRunning: on(func(_ context.Context, m runningMessage) error {
			h.takeRunning(c, device, m)
			return nil
		}),
		msgComputersAsk: onComputersAsk(h, c, device),
		msgLeasesAgain: func(context.Context, json.RawMessage) error {
			select {
			case c.again <- struct{}{}:
			default:
			}
			return nil
		},
		msgLeaseAsk: on(func(_ context.Context, m leaseAsk) error {
			h.mu.Lock()
			f := h.onAsk
			h.mu.Unlock()
			limit, linked := h.LimitOf(device)
			if f != nil && linked && gets(limit, m.ID) && wordy(strings.ReplaceAll(m.ID, ".", "_"), 128) {
				f(device, m.ID)
			}
			return nil
		}),
	}
}

func ValidCoreID(s string) bool {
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

func CleanName(s string) string { return clean(s) }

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
