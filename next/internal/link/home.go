package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/management"
)

var (
	ErrNotFound   = errors.New("not found")
	ErrIsNode     = errors.New("this pluxy is linked to a home, so devices cannot link to it; pluxy unlink makes it standalone first")
	ErrIsHome     = errors.New("this pluxy is a home: devices are linked to it, or it takes link requests; pluxy devices remove and pluxy devices close make it standalone first")
	ErrClosed     = errors.New("this pluxy is not taking link requests now: run pluxy devices add on it, then ask again")
	ErrTooMany    = errors.New("too many link requests are waiting; approve or decline them on the home first")
	ErrNotPending = errors.New("the link request was already answered")
	ErrBroken     = errors.New("this pluxy's devices file cannot be read")
)

type storedDevice struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	OS          string     `json:"os,omitempty"`
	Version     string     `json:"version,omitempty"`
	TokenSHA256 string     `json:"token_sha256"`
	Match       string     `json:"match"`
	LinkedAt    time.Time  `json:"linked_at"`
	LastSeen    *time.Time `json:"last_seen,omitempty"`
	Address     string     `json:"address,omitempty"`
}

type devicesFile struct {
	Devices []storedDevice `json:"devices"`
}

type request struct {
	view       management.LinkRequest
	secretHash string
	answer     answer
	done       chan struct{}
}

type Home struct {
	path   string
	broken error
	self   Self
	now    func() time.Time
	isNode func() bool

	ctx      context.Context
	stop     context.CancelFunc
	handlers sync.WaitGroup

	mu        sync.Mutex
	stopped   bool
	devices   []storedDevice
	openUntil time.Time
	requests  map[string]*request
	conns     map[string]*homeConn
}

func NewHome(path string, self Self) *Home {
	h := &Home{path: path, self: self, now: time.Now, requests: map[string]*request{}, conns: map[string]*homeConn{}}
	h.ctx, h.stop = context.WithCancel(context.Background())
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return h
	}
	var f devicesFile
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if err != nil {
		h.broken = fmt.Errorf("%w: %s: %v; fix it, then restart pluxy (removing it unlinks every device)", ErrBroken, path, err)
		log.Printf("error: link: %v. Until then devices cannot connect, and keep their link", h.broken)
		return h
	}
	h.devices = f.Devices
	return h
}

func (h *Home) Broken() error { return h.broken }

func (h *Home) LinkBlocker() error {
	if h.broken != nil {
		return h.broken
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	pending := slices.ContainsFunc(slices.Collect(maps.Values(h.requests)), func(r *request) bool { return r.answer.State == answerPending })
	if len(h.devices) > 0 || h.open() || pending {
		return ErrIsHome
	}
	return nil
}

func (h *Home) SetIsNode(f func() bool) { h.isNode = f }

func (h *Home) Active() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	return h.broken != nil || len(h.devices) > 0 || h.open() || len(h.requests) > 0
}

func (h *Home) open() bool { return h.now().Before(h.openUntil) }

func (h *Home) Descriptor() management.Descriptor {
	d := management.Descriptor{CoreID: h.self.CoreID, Version: h.self.Version}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.open():
		d.Name, d.Link = h.self.Name, management.LinkOpen
	case len(h.devices) > 0 || h.broken != nil:
		d.Name, d.Link = h.self.Name, management.LinkClosed
	}
	return d
}

func (h *Home) Open(d time.Duration) (management.Linking, error) {
	if d <= 0 {
		d = defaultOpen
	}
	if d > maxOpen {
		return management.Linking{}, fmt.Errorf("linking stays open for at most %s", maxOpen)
	}
	if h.broken != nil {
		return management.Linking{}, h.broken
	}
	if h.isNode != nil && h.isNode() {
		return management.Linking{}, ErrIsNode
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.openUntil = h.now().Add(d).Truncate(time.Second)
	return h.linking(), nil
}

func (h *Home) Close() management.Linking {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.openUntil = time.Time{}
	for _, r := range h.requests {
		if r.answer.State == answerPending {
			h.settle(r, answer{State: answerDeclined})
		}
	}
	return h.linking()
}

func (h *Home) linking() management.Linking {
	if !h.open() {
		return management.Linking{}
	}
	until := h.openUntil
	return management.Linking{Open: true, Until: &until}
}

func (h *Home) List() (management.DevicesReply, error) {
	if h.broken != nil {
		return management.DevicesReply{}, h.broken
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	out := management.DevicesReply{Linking: h.linking(), Devices: []management.Device{}, Requests: []management.LinkRequest{}}
	for _, d := range h.devices {
		out.Devices = append(out.Devices, h.view(d))
	}
	for _, r := range h.requests {
		if r.answer.State == answerPending {
			out.Requests = append(out.Requests, h.requestView(r))
		}
	}
	slices.SortFunc(out.Requests, func(a, b management.LinkRequest) int { return a.AskedAt.Compare(b.AskedAt) })
	return out, nil
}

func (h *Home) requestView(r *request) management.LinkRequest {
	v := r.view
	if i := slices.IndexFunc(h.devices, func(d storedDevice) bool { return d.ID == v.CoreID }); i >= 0 {
		v.Replaces = h.devices[i].Name
	}
	return v
}

func (h *Home) view(d storedDevice) management.Device {
	v := management.Device{ID: d.ID, Name: d.Name, OS: d.OS, Version: d.Version, Match: d.Match, LinkedAt: d.LinkedAt,
		LastSeen: d.LastSeen, Address: d.Address}
	if c := h.conns[d.ID]; c != nil {
		since, seen := c.since, c.seen()
		v.Online, v.Since, v.LastSeen = true, &since, &seen
	}
	return v
}

func second(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

func (h *Home) stamp() time.Time {
	return second(h.now())
}

func (h *Home) ask(b askBody, address string) (askReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	if !h.open() {
		return askReply{}, ErrClosed
	}
	pending, fromHere := 0, 0
	matches := map[string]bool{}
	for _, r := range h.requests {
		if r.answer.State != answerPending {
			continue
		}
		pending++
		if r.view.Address == address {
			fromHere++
		}
		matches[r.view.Match] = true
	}
	if pending >= maxPending || fromHere >= maxPendingPer {
		return askReply{}, ErrTooMany
	}
	match := matchPhrase()
	for matches[match] {
		match = matchPhrase()
	}
	now := h.stamp()
	secret := randomText(32)
	r := &request{secretHash: hashOf(secret), answer: answer{State: answerPending}, done: make(chan struct{}),
		view: management.LinkRequest{ID: randomText(16), CoreID: b.CoreID, Name: b.Name, OS: b.OS, Version: b.Version,
			Match: match, Address: address, AskedAt: now, ExpiresAt: now.Add(requestFor)}}
	h.requests[r.view.ID] = r
	log.Printf("link: %s (%s) asks to link from %s; match: %s", b.Name, b.OS, address, match)
	return askReply{ID: r.view.ID, Secret: secret, Match: match, ExpiresAt: r.view.ExpiresAt}, nil
}

func (h *Home) requestFor(id, secret string) (*request, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	r := h.requests[id]
	if r == nil || hashOf(secret) != r.secretHash {
		return nil, false
	}
	return r, true
}

func (h *Home) knows(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	return h.requests[id] != nil
}

func (h *Home) answerOf(r *request) answer {
	h.mu.Lock()
	defer h.mu.Unlock()
	return r.answer
}

func (h *Home) withdraw(r *request) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch r.answer.State {
	case answerPending:
		delete(h.requests, r.view.ID)
		h.settle(r, answer{})
	case answerApproved:
		if h.requests[r.view.ID] != r {
			return nil
		}
		sum := hashOf(r.answer.Token)
		devices := slices.DeleteFunc(slices.Clone(h.devices), func(d storedDevice) bool { return d.ID == r.view.CoreID && d.TokenSHA256 == sum })
		if len(devices) != len(h.devices) {
			if err := h.save(devices); err != nil {
				return err
			}
			h.devices = devices
			log.Printf("link: %s (%s) withdrew its request after it was approved, so it is unlinked", r.view.Name, r.view.CoreID)
		}
		delete(h.requests, r.view.ID)
	}
	return nil
}

func (h *Home) Find(key string) (management.LinkRequest, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	for _, r := range h.requests {
		if r.answer.State == answerPending && (r.view.ID == key || r.view.Match == key) {
			return h.requestView(r), true
		}
	}
	return management.LinkRequest{}, false
}

func (h *Home) Approve(id string) (management.Device, error) {
	if h.broken != nil {
		return management.Device{}, h.broken
	}
	if h.isNode != nil && h.isNode() {
		return management.Device{}, ErrIsNode
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	r := h.requests[id]
	if r == nil {
		return management.Device{}, ErrNotFound
	}
	if r.answer.State != answerPending {
		return management.Device{}, ErrNotPending
	}
	token := "pxd_" + randomText(32)
	d := storedDevice{ID: r.view.CoreID, Name: r.view.Name, OS: r.view.OS, Version: r.view.Version, TokenSHA256: hashOf(token),
		Match: r.view.Match, LinkedAt: h.stamp(), Address: r.view.Address}
	devices := slices.DeleteFunc(slices.Clone(h.devices), func(o storedDevice) bool { return o.ID == d.ID })
	devices = append(devices, d)
	if err := h.save(devices); err != nil {
		return management.Device{}, err
	}
	h.devices = devices
	if c := h.conns[d.ID]; c != nil {
		go c.end("linked again")
	}
	h.settle(r, answer{State: answerApproved, Token: token, CoreID: h.self.CoreID, Name: h.self.Name})
	log.Printf("link: %s (%s) linked, match %s", d.Name, d.ID, d.Match)
	return h.view(d), nil
}

func (h *Home) Decline(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	r := h.requests[id]
	if r == nil {
		return ErrNotFound
	}
	if r.answer.State != answerPending {
		return ErrNotPending
	}
	h.settle(r, answer{State: answerDeclined})
	log.Printf("link: the request of %s, match %s, was declined", r.view.Name, r.view.Match)
	return nil
}

func (h *Home) settle(r *request, a answer) {
	r.answer = a
	close(r.done)
}

func (h *Home) Remove(id string) (management.Device, error) {
	if h.broken != nil {
		return management.Device{}, h.broken
	}
	h.mu.Lock()
	i := slices.IndexFunc(h.devices, func(d storedDevice) bool { return d.ID == id })
	if i < 0 {
		h.mu.Unlock()
		return management.Device{}, ErrNotFound
	}
	gone := h.devices[i]
	devices := slices.Delete(slices.Clone(h.devices), i, i+1)
	if err := h.save(devices); err != nil {
		h.mu.Unlock()
		return management.Device{}, err
	}
	h.devices = devices
	v := h.view(gone)
	c := h.conns[id]
	for rid, r := range h.requests {
		if r.answer.State == answerApproved && r.view.CoreID == id {
			delete(h.requests, rid)
		}
	}
	h.mu.Unlock()
	if c != nil {
		go c.end(EndedByHome)
	}
	log.Printf("link: %s (%s) unlinked", gone.Name, gone.ID)
	return v, nil
}

func (h *Home) deviceFor(token string) (storedDevice, bool) {
	sum := hashOf(token)
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, d := range h.devices {
		if d.TokenSHA256 == sum {
			return d, true
		}
	}
	return storedDevice{}, false
}

func (h *Home) sweep() {
	now := h.now()
	for id, r := range h.requests {
		if now.Before(r.view.ExpiresAt) {
			continue
		}
		if r.answer.State == answerPending {
			h.settle(r, answer{})
		}
		delete(h.requests, id)
	}
}

func (h *Home) save(devices []storedDevice) error {
	if len(devices) == 0 {
		if err := os.Remove(h.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("link: removing %s: %w", h.path, err)
		}
		return nil
	}
	b, err := json.MarshalIndent(devicesFile{Devices: devices}, "", "  ")
	if err != nil {
		return err
	}
	if err := private.WritePath(h.path, append(b, '\n'), private.WriteOptions{}); err != nil {
		return fmt.Errorf("link: saving %s: %w", h.path, err)
	}
	return nil
}

func (h *Home) connected(d storedDevice, c *homeConn, hello message) bool {
	h.mu.Lock()
	i := slices.IndexFunc(h.devices, func(o storedDevice) bool { return o.ID == d.ID && o.TokenSHA256 == d.TokenSHA256 })
	if i < 0 {
		h.mu.Unlock()
		return false
	}
	old := h.conns[d.ID]
	h.conns[d.ID] = c
	devices := slices.Clone(h.devices)
	devices[i].Version, devices[i].Address = hello.Version, c.address
	seen := c.since
	devices[i].LastSeen = &seen
	if err := h.save(devices); err != nil {
		log.Printf("error: %v", err)
	} else {
		h.devices = devices
	}
	for id, r := range h.requests {
		if r.answer.State == answerApproved && r.view.CoreID == d.ID {
			delete(h.requests, id)
		}
	}
	h.mu.Unlock()
	if old != nil {
		old.end("connected again")
	}
	return true
}

func (h *Home) disconnected(id string, c *homeConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conns[id] != c {
		return
	}
	delete(h.conns, id)
	i := slices.IndexFunc(h.devices, func(o storedDevice) bool { return o.ID == id })
	if i < 0 {
		return
	}
	devices := slices.Clone(h.devices)
	seen := c.seen()
	devices[i].LastSeen = &seen
	if err := h.save(devices); err != nil {
		log.Printf("error: %v", err)
		return
	}
	h.devices = devices
}

func (h *Home) Stop() {
	h.mu.Lock()
	h.stopped = true
	h.stop()
	conns := make([]*homeConn, 0, len(h.conns))
	for _, c := range h.conns {
		conns = append(conns, c)
	}
	h.mu.Unlock()
	for _, c := range conns {
		c.end("")
	}
	h.handlers.Wait()
}

func (h *Home) handling() (context.Context, func(), bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return nil, nil, false
	}
	h.handlers.Add(1)
	return h.ctx, h.handlers.Done, true
}
