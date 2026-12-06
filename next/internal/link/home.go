package link

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
	ErrIsHome     = errors.New("devices are linked to this pluxy, so it cannot link to a home; pluxy devices remove takes them off first")
	ErrClosed     = errors.New("this pluxy is not taking link requests now: run pluxy devices add on it, then ask again")
	ErrTooMany    = errors.New("too many link requests are waiting; approve or decline them on the home first")
	ErrNotPending = errors.New("the link request was already answered")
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
	self   Self
	now    func() time.Time
	isNode func() bool

	mu        sync.Mutex
	devices   []storedDevice
	openUntil time.Time
	requests  map[string]*request
	conns     map[string]*homeConn
}

func NewHome(path string, self Self) *Home {
	h := &Home{path: path, self: self, now: time.Now, requests: map[string]*request{}, conns: map[string]*homeConn{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return h
	}
	var f devicesFile
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if err != nil {
		log.Printf("error: link: %s cannot be read, so no device can connect until it is fixed or removed: %v", path, err)
		return h
	}
	h.devices = f.Devices
	return h
}

func (h *Home) SetIsNode(f func() bool) { h.isNode = f }

func (h *Home) Active() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	return len(h.devices) > 0 || h.open() || len(h.requests) > 0
}

func (h *Home) HasDevices() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.devices) > 0 || h.open()
}

func (h *Home) open() bool { return h.now().Before(h.openUntil) }

func (h *Home) Descriptor() management.Descriptor {
	d := management.Descriptor{CoreID: h.self.CoreID, Version: h.self.Version}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.open():
		d.Name, d.Link = h.self.Name, management.LinkOpen
	case len(h.devices) > 0:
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

func (h *Home) List() management.DevicesReply {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	out := management.DevicesReply{Linking: h.linking(), Devices: []management.Device{}, Requests: []management.LinkRequest{}}
	for _, d := range h.devices {
		out.Devices = append(out.Devices, h.view(d))
	}
	for _, r := range h.requests {
		if r.answer.State == answerPending {
			out.Requests = append(out.Requests, r.view)
		}
	}
	slices.SortFunc(out.Requests, func(a, b management.LinkRequest) int { return a.AskedAt.Compare(b.AskedAt) })
	return out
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

func (h *Home) withdraw(r *request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.answer.State == answerPending {
		delete(h.requests, r.view.ID)
		h.settle(r, answer{})
	}
}

func (h *Home) Find(key string) (management.LinkRequest, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	for _, r := range h.requests {
		if r.answer.State == answerPending && (r.view.ID == key || r.view.Match == key) {
			return r.view, true
		}
	}
	return management.LinkRequest{}, false
}

func (h *Home) Approve(id string) (management.Device, error) {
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
		c.end(EndedByHome)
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
			close(r.done)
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
	conns := make([]*homeConn, 0, len(h.conns))
	for _, c := range h.conns {
		conns = append(conns, c)
	}
	h.mu.Unlock()
	for _, c := range conns {
		c.end("")
	}
}
