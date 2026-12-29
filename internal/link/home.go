package link

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/management"
)

var (
	ErrNotFound   = errors.New("not found")
	ErrIsNode     = errors.New("this pluxy is linked to a home, so devices cannot link to it; pluxy unlink makes it standalone first")
	ErrIsHome     = errors.New("this pluxy is a home: devices are linked to it, or it takes link requests or has a join code; pluxy device remove and pluxy device close make it standalone first")
	ErrClosed     = errors.New("this pluxy is not taking link requests now: run pluxy device add on it, then ask again")
	ErrTooMany    = errors.New("too many link requests are waiting; approve or decline them on your home first")
	ErrNotPending = errors.New("the link request was already answered")
	ErrBroken     = errors.New("this pluxy's devices file cannot be read")
)

type storedDevice struct {
	Group        string     `json:"group,omitempty"`
	ClientKeyIDs *[]string  `json:"client_key_ids,omitempty"`
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Renamed      bool       `json:"renamed,omitempty"`
	OS           string     `json:"os,omitempty"`
	Version      string     `json:"version,omitempty"`
	TokenSHA256  string     `json:"token_sha256"`
	Match        string     `json:"match"`
	Code         string     `json:"code,omitempty"`
	LinkedAt     time.Time  `json:"linked_at"`
	LastSeen     *time.Time `json:"last_seen,omitempty"`
	Address      string     `json:"address,omitempty"`
	Keys         []LentKey  `json:"keys,omitempty"`
	Missing      []string   `json:"missing,omitempty"`
	MissingAt    *time.Time `json:"missing_at,omitempty"`
	UsageSeq     uint64     `json:"usage_seq,omitempty"`
	LimitedTo    *[]string  `json:"limited_to,omitempty"`
}

type devicesFile struct {
	Whole     bool           `json:"whole,omitempty"`
	Devices   []storedDevice `json:"devices"`
	OpenUntil time.Time      `json:"open_until,omitzero"`
	Codes     []storedCode   `json:"codes,omitempty"`
	LostAt    time.Time      `json:"lost_at,omitzero"`
}

type request struct {
	view       management.LinkRequest
	secretHash string
	answer     answer
	done       chan struct{}
}

type Home struct {
	owner     ownership
	self      Self
	now       func() time.Time
	isNode    func() error
	onLinked  func(bool)
	onAsk     func(device, account string)
	onChange  func()
	onUsage   func(device, name string, records []json.RawMessage) (int, error)
	onMove    func(device, move string, account json.RawMessage) (string, error)
	onOnline  func()
	onAsked   func(management.LinkRequest)
	onRunning func(device string, requests []management.ComputerRequest)

	onSpend        func(string, SpendRequest) bool
	onComputersAsk func() management.HomeComputers
	computersMu    sync.Mutex
	sharedMap      management.HomeComputers
	mapAt          time.Time

	onLimited func(s HomeSettings, accounts []string) HomeSettings

	ctx      context.Context
	stop     context.CancelFunc
	handlers sync.WaitGroup

	mu             sync.Mutex
	stopped        bool
	devices        *deviceStore
	requests       map[string]*request
	conns          map[string]*homeConn
	statuses       map[string]management.DeviceStatus
	running        map[string][]management.ComputerRequest
	missing        map[string]providerReport
	storing        map[string]*sync.Mutex
	usageStored    map[string]uint64
	lent           []json.RawMessage
	lentRev        uint64
	keep           []string
	keys           []LentKey
	sharedKeys     sharedCopy[HomeKeys]
	ruled          []string
	sharedSettings sharedCopy[HomeSettings]

	sharedAddresses sharedCopy[[]management.HomeAddress]

	timer *time.Timer
}

func NewHome(path string, self Self) *Home {
	h := &Home{self: self, now: time.Now, devices: openDevices(path), requests: map[string]*request{}, conns: map[string]*homeConn{}, statuses: map[string]management.DeviceStatus{}, running: map[string][]management.ComputerRequest{}, missing: map[string]providerReport{}, storing: map[string]*sync.Mutex{}, usageStored: map[string]uint64{},
		sharedKeys: sharedCopy[HomeKeys]{equal: HomeKeys.equal}, sharedSettings: sharedCopy[HomeSettings]{equal: HomeSettings.equal}, sharedAddresses: sharedCopy[[]management.HomeAddress]{equal: slices.Equal[[]management.HomeAddress]}}
	h.ctx, h.stop = context.WithCancel(context.Background())
	h.checkOwnership(path)
	h.separateNames()
	h.resumeLinking()
	return h
}

func (h *Home) resumeLinking() {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch until := h.devices.openUntil; {
	case until.IsZero():
	case !h.open() || until.After(h.now().Add(maxOpen)):
		h.devices.takeRequestsUntil(time.Time{})
	default:
		log.Printf("link: taking link requests until %s, as before this pluxy started again", until.Local().Format(time.TimeOnly))
	}
	h.expireCodes()
	h.schedule()
}

func (h *Home) Broken() error { return h.devices.broken }

func (h *Home) Restored() string {
	if h.devices.restored != "" {
		return h.devices.restored
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.devices.lostNotice(h.now())
}

func (h *Home) LinkBlocker() error {
	if h.devices.broken != nil {
		return h.devices.broken
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	pending := slices.ContainsFunc(slices.Collect(maps.Values(h.requests)), func(r *request) bool { return r.answer.State == answerPending })
	if len(h.devices.list) > 0 || h.open() || pending || len(h.goodCodes()) > 0 {
		return ErrIsHome
	}
	return nil
}

func (h *Home) SetIsNode(f func() error) { h.isNode = f }

func (h *Home) NodeBlocker() error {
	if h.isNode == nil {
		return nil
	}
	return h.isNode()
}

func (h *Home) OnLinkedChange(f func(linked bool)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onLinked = f
	f(len(h.devices.list) > 0 || h.mayHoldMore())
}

func (h *Home) putDevices(list []storedDevice) error {
	return h.saveDevices(devicesFile{Devices: list, OpenUntil: h.devices.openUntil, Codes: h.devices.codes})
}

func (h *Home) saveDevices(f devicesFile) error {
	was := len(h.devices.list) > 0
	for i, d := range f.Devices {
		f.Devices[i].UsageSeq = max(d.UsageSeq, h.usageStored[d.TokenSHA256])
	}
	if err := h.devices.keep(f); err != nil {
		return err
	}
	clear(h.usageStored)
	if now := len(f.Devices) > 0; now != was && h.onLinked != nil {
		h.onLinked(now)
	}
	return nil
}

func (h *Home) OnAsk(f func(device, account string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onAsk = f
}

func (h *Home) OnOnline(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onOnline = f
}

func (h *Home) OnAsked(f func(management.LinkRequest)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onAsked = f
}

func (h *Home) AnyOnline() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns) > 0
}

func (h *Home) ShareAddresses(addresses []management.HomeAddress) {
	h.share(func() bool { return h.sharedAddresses.share(slices.Clone(addresses)) })
}

func (h *Home) OnChange(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onChange = f
}

func (h *Home) changed() {
	if h.onChange != nil {
		h.onChange()
	}
}

func (h *Home) schedule() {
	next := h.devices.openUntil
	for _, r := range h.requests {
		if r.answer.State == answerPending && (next.IsZero() || r.view.ExpiresAt.Before(next)) {
			next = r.view.ExpiresAt
		}
	}
	for _, c := range h.devices.codes {
		if c.good() && (next.IsZero() || c.ExpiresAt.Before(next)) {
			next = c.ExpiresAt
		}
	}
	if next.IsZero() || h.stopped {
		return
	}
	wait := max(next.Sub(h.now()), 0)
	if h.timer == nil {
		h.timer = time.AfterFunc(wait, h.tick)
		return
	}
	h.timer.Reset(wait)
}

func (h *Home) tick() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return
	}
	if !h.devices.openUntil.IsZero() && !h.open() {
		h.devices.takeRequestsUntil(time.Time{})
		h.changed()
	}
	h.sweep()
	h.expireCodes()
	h.schedule()
}

func (h *Home) Lend(accounts []json.RawMessage, keep []string, keys []LentKey) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lent, h.keep, h.keys = append([]json.RawMessage{}, accounts...), slices.Clone(keep), slices.Clone(keys)
	h.lentRev++
	for _, c := range h.conns {
		c.poke()
	}
}

func (h *Home) recordKeys(id string, keys []LentKey) {
	h.mu.Lock()
	defer h.mu.Unlock()
	i := h.devices.index(id)
	if i < 0 || len(keys) == 0 {
		return
	}
	have := slices.Clone(h.devices.list[i].Keys)
	changed := false
	for _, k := range keys {
		j := slices.IndexFunc(have, func(o LentKey) bool { return o.ID == k.ID })
		switch {
		case j < 0:
			have, changed = append(have, k), true
		case have[j] != k:
			have[j], changed = k, true
		}
	}
	if !changed {
		return
	}
	devices := slices.Clone(h.devices.list)
	devices[i].Keys = have
	if err := h.putDevices(devices); err != nil {
		log.Printf("error: %v", err)
	}
}

func (h *Home) Active() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	return h.mayHoldMore() || len(h.devices.list) > 0 || h.open() || len(h.requests) > 0 || len(h.goodCodes()) > 0
}

func (h *Home) mayHoldMore() bool { return h.devices.broken != nil || h.devices.lost(h.now()) }

func (h *Home) open() bool { return h.now().Before(h.devices.openUntil) }

func (h *Home) Descriptor() management.Descriptor {
	d := management.Descriptor{CoreID: h.self.CoreID, Version: h.self.Version}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.open():
		d.Name, d.Link = h.self.Name, management.LinkOpen
	case len(h.devices.list) > 0 || h.mayHoldMore() || len(h.goodCodes()) > 0:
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
	if h.devices.broken != nil {
		return management.Linking{}, h.devices.broken
	}
	if err := h.NodeBlocker(); err != nil {
		return management.Linking{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.devices.takeRequestsUntil(h.now().Add(d).UTC().Truncate(time.Second))
	h.schedule()
	h.changed()
	return h.linking(), nil
}

func (h *Home) Close() management.LinkingClosed {
	h.mu.Lock()
	defer h.mu.Unlock()
	ended := h.endCodes(codeRevoked, storedCode.good)
	h.devices.takeRequestsUntil(time.Time{})
	for _, r := range h.requests {
		if r.answer.State == answerPending {
			h.settle(r, answer{State: answerDeclined})
		}
	}
	h.changed()
	return management.LinkingClosed{Linking: h.linking(), CodesRevoked: ended}
}

func (h *Home) linking() management.Linking {
	if !h.open() {
		return management.Linking{}
	}
	until := h.devices.openUntil
	return management.Linking{Open: true, Until: &until}
}

func (h *Home) List() (management.DevicesReply, error) {
	if h.devices.broken != nil {
		return management.DevicesReply{}, h.devices.broken
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	out := management.DevicesReply{Linking: h.linking(), Devices: []management.Device{}, Requests: h.waiting(), Codes: h.goodCodes()}
	groups := h.approvalGroups()
	out.GroupAccessRevisions = true
	out.GroupRevisions = make(map[string]string, len(groups))
	for _, g := range groups {
		out.GroupRevisions[g.Name] = g.Revision
	}
	if len(out.Requests) > 0 {
		out.ApprovalGroups = groups
	}
	for _, d := range h.devices.list {
		out.Devices = append(out.Devices, h.view(d))
	}
	return out, nil
}

func (h *Home) Waiting() []management.LinkRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweep()
	return h.waiting()
}

func (h *Home) waiting() []management.LinkRequest {
	out := []management.LinkRequest{}
	for _, r := range h.requests {
		if r.answer.State == answerPending {
			out = append(out, h.requestView(r))
		}
	}
	slices.SortFunc(out, func(a, b management.LinkRequest) int { return a.AskedAt.Compare(b.AskedAt) })
	return out
}

func (h *Home) requestView(r *request) management.LinkRequest {
	v := r.view
	v.DeviceLimit = &management.DeviceLimit{}
	if i := h.devices.index(v.CoreID); i >= 0 {
		v.Replaces = h.devices.list[i].Name
		v.LimitedTo = h.devices.list[i].LimitedTo
	}
	return v
}

func (h *Home) view(d storedDevice) management.Device {
	v := management.Device{Group: d.Group, ClientKeyIDs: d.ClientKeyIDs, ID: d.ID, Name: d.Name, OS: d.OS, Version: d.Version, Match: d.Match, Code: d.Code, LinkedAt: d.LinkedAt,
		LastSeen: d.LastSeen, Address: d.Address, LimitedTo: d.LimitedTo, AccessRevision: d.accessRevision()}
	c := h.conns[d.ID]
	if c != nil {
		if c.update != nil {
			u := *c.update
			v.Update = &u
		}
		since, seen := c.since, c.seen()
		v.Online, v.Since, v.LastSeen, v.HeldBack = true, &since, &seen, h.heldBack(c, d.LimitedTo, d.ClientKeyIDs)
	}
	v.MissingProviders, v.MissingReportedAt = slices.Clone(d.Missing), d.MissingAt
	if report := h.missing[d.ID]; len(report.providers) > 0 && report.providers[0].State != "" {
		v.Providers = slices.Clone(report.providers)
		v.MissingReportedAt = &report.at
	}
	if s, ok := h.statuses[d.ID]; ok {
		current := c != nil && c.reported
		s.Current = &current
		if !current {
			s.RoutingState = ""
		} else if c.tellsRouting && h.sharedSettings.set {
			s.RoutingState = ""
			if c.settings.matches(h.sharedSettings.rev, d.LimitedTo) {
				s.RoutingState = c.settings.state
			}
			confirmed := s.RoutingState != ""
			s.RoutingCurrent = &confirmed
		}
		s.Tools = slices.Clone(s.Tools)
		s.Accounts, s.Packages = slices.Clone(s.Accounts), slices.Clone(s.Packages)
		v.Status = &s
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
	h.schedule()
	h.changed()
	if h.onAsked != nil {
		h.onAsked(h.requestView(r))
	}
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
		h.changed()
	case answerApproved:
		if h.requests[r.view.ID] != r {
			return nil
		}
		sum := hashOf(r.answer.Token)
		devices := slices.DeleteFunc(slices.Clone(h.devices.list), func(d storedDevice) bool { return d.ID == r.view.CoreID && d.TokenSHA256 == sum })
		if len(devices) != len(h.devices.list) {
			if err := h.putDevices(devices); err != nil {
				return err
			}
			delete(h.statuses, r.view.CoreID)
			h.changed()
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
	return h.approve(id, nil)
}

func (h *Home) ApproveFor(id string, accounts *[]string) (management.Device, error) {
	return h.approve(id, func(d *storedDevice) error {
		d.LimitedTo = accounts
		return nil
	})
}

func (h *Home) approve(id string, choose func(*storedDevice) error) (management.Device, error) {
	if h.devices.broken != nil {
		return management.Device{}, h.devices.broken
	}
	if err := h.NodeBlocker(); err != nil {
		return management.Device{}, err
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
	d.Name, d.Renamed = h.nameFor(d.ID, d.Name)
	if i := h.devices.index(d.ID); i >= 0 {
		d.LimitedTo = h.devices.list[i].LimitedTo
		d.ClientKeyIDs = h.devices.list[i].ClientKeyIDs
	}
	if choose != nil {
		if err := choose(&d); err != nil {
			return management.Device{}, err
		}
	}
	if err := h.putDevices(append(h.devices.without(d.ID), d)); err != nil {
		return management.Device{}, err
	}
	delete(h.statuses, d.ID)
	if c := h.conns[d.ID]; c != nil {
		c.relinked = true
		go c.end("linked again")
	}
	h.settle(r, answer{State: answerApproved, Token: token, CoreID: h.self.CoreID, Name: h.self.Name})
	h.changed()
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
	h.changed()
	log.Printf("link: the request of %s, match %s, was declined", r.view.Name, r.view.Match)
	return nil
}

func (h *Home) settle(r *request, a answer) {
	r.answer = a
	close(r.done)
}

func (h *Home) Remove(id string) (management.DeviceRemoved, error) {
	return h.remove(id, "")
}

func (h *Home) remove(id, registration string) (management.DeviceRemoved, error) {
	if h.devices.broken != nil {
		return management.DeviceRemoved{}, h.devices.broken
	}
	h.mu.Lock()
	i := h.devices.index(id)
	if i < 0 || registration != "" && h.devices.list[i].TokenSHA256 != registration {
		h.mu.Unlock()
		return management.DeviceRemoved{}, ErrNotFound
	}
	gone := h.devices.list[i]
	if err := h.putDevices(slices.Delete(slices.Clone(h.devices.list), i, i+1)); err != nil {
		h.mu.Unlock()
		return management.DeviceRemoved{}, err
	}
	v := h.view(gone)
	lent := slices.Clone(h.keys)
	delete(h.statuses, id)
	delete(h.missing, id)
	c := h.conns[id]
	for rid, r := range h.requests {
		if r.answer.State == answerApproved && r.view.CoreID == id {
			delete(h.requests, rid)
		}
	}
	h.changed()
	h.mu.Unlock()
	if c != nil {
		go c.end(EndedByHome)
	}
	log.Printf("link: %s (%s) unlinked", gone.Name, gone.ID)
	return management.DeviceRemoved{Device: v, Keys: stillWorking(gone.Keys, lent, h.now())}, nil
}

func (h *Home) Expel(id string) (management.DeviceRemoved, error) {
	ended := h.endCodeOf(id)
	d, err := h.Remove(id)
	d.CodeEnded = ended
	return d, err
}

func (h *Home) endCodeOf(device string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expireCodes()
	i := h.devices.index(device)
	if i < 0 || h.devices.broken != nil {
		return ""
	}
	code := h.devices.list[i].Code
	if h.endCodes(codeRevoked, func(c storedCode) bool { return c.ID == code }) == 0 {
		return ""
	}
	log.Printf("link: join code %s was revoked, as a computer that joined with it is removed", code)
	return code
}

func (h *Home) deviceFor(token string) (storedDevice, bool) {
	sum := hashOf(token)
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.devices.byTokenHash(sum)
}

func (h *Home) lostDevice(token string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, known := h.devices.byTokenHash(hashOf(token))
	return !known && h.devices.lost(h.now())
}

func (h *Home) sweep() {
	now := h.now()
	for id, r := range h.requests {
		if now.Before(r.view.ExpiresAt) {
			continue
		}
		if r.answer.State == answerPending {
			h.settle(r, answer{})
			h.changed()
		}
		delete(h.requests, id)
	}
}

func (h *Home) connected(d storedDevice, c *homeConn, hello message) bool {
	h.mu.Lock()
	i := slices.IndexFunc(h.devices.list, func(o storedDevice) bool { return o.ID == d.ID && o.TokenSHA256 == d.TokenSHA256 })
	if i < 0 {
		h.mu.Unlock()
		return false
	}
	old := h.conns[d.ID]
	h.conns[d.ID] = c
	delete(h.running, d.ID)
	delete(h.owner.unseen, d.ID)
	delete(h.owner.confirmed, d.ID)
	devices := slices.Clone(h.devices.list)
	devices[i].Version, devices[i].Address = hello.Version, c.address
	seen := c.since
	devices[i].LastSeen = &seen
	devices[i].Missing, devices[i].MissingAt = nil, nil
	delete(h.missing, d.ID)
	if err := h.putDevices(devices); err != nil {
		log.Printf("error: %v", err)
	}
	for id, r := range h.requests {
		if r.answer.State == answerApproved && r.view.CoreID == d.ID {
			delete(h.requests, id)
		}
	}
	h.changed()
	online := h.onOnline
	h.mu.Unlock()
	if old != nil {
		go old.end("connected again")
	}
	if online != nil {
		online()
	}
	return true
}

func (h *Home) EndLocallyProxied() {
	h.mu.Lock()
	var ending []*homeConn
	for id, c := range h.conns {
		if c.proxied {
			ending = append(ending, c)
			h.dropLocked(id, c)
		}
	}
	h.mu.Unlock()
	for _, c := range ending {
		go c.end(shareEnded)
	}
}

func (h *Home) disconnected(id string, c *homeConn) (replaced bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dropLocked(id, c)
	return h.replacedLocked(id, c)
}

func (h *Home) replacedLocked(id string, c *homeConn) bool {
	now := h.conns[id]
	return now != nil && now != c
}

func (h *Home) dropLocked(id string, c *homeConn) {
	if h.conns[id] != c {
		return
	}
	delete(h.conns, id)
	delete(h.running, id)
	i := h.devices.index(id)
	if i < 0 {
		return
	}
	devices := slices.Clone(h.devices.list)
	seen := c.seen()
	devices[i].LastSeen = &seen
	if err := h.putDevices(devices); err != nil {
		log.Printf("error: %v", err)
	}
	h.changed()
}

func (h *Home) Stop() {
	h.mu.Lock()
	h.stopped = true
	if h.timer != nil {
		h.timer.Stop()
	}
	conns := make([]*homeConn, 0, len(h.conns))
	for _, c := range h.conns {
		conns = append(conns, c)
	}
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(h.ctx, stopWithin)
	defer cancel()
	waitUntilDone(ctx, func() {
		var ending sync.WaitGroup
		for _, c := range conns {
			ending.Go(func() { c.end("") })
		}
		ending.Wait()
	})
	h.stop()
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
