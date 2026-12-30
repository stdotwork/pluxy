package link

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/internal/keptfile"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const switchAdvice = "To switch from a disconnected home, run pluxy link switch - and paste the new home's join code"

var (
	ErrLinked      = errors.New("this pluxy is already linked to a home. Use pluxy link <address> if your home moved. " + switchAdvice)
	ErrWaiting     = errors.New("this pluxy is already waiting for a home to approve it; pluxy unlink cancels that")
	ErrAsking      = errors.New("this pluxy is asking a home to link right now, and that cannot be cancelled: wait until your home answers or pluxy stops waiting for it; pluxy link status shows the result")
	ErrNotLinked   = errors.New("this pluxy is not linked to a home")
	ErrLinkChanged = errors.New("the connection to your home changed. Check it before switching homes")

	errAskerLeft = errors.New("the page or command that started it closed before your home answered: link again, with the same join code if you used one")
)

type busyLinkingError string

func (e busyLinkingError) Error() string { return string(e) }

func (e busyLinkingError) Is(target error) bool { return target == ErrIsNode }

const (
	errNodeAsking  busyLinkingError = "this pluxy is asking a home to link right now, so devices cannot link to it, and that cannot be cancelled: wait until your home answers or pluxy stops waiting for it; pluxy link status shows the result"
	errNodeWaiting busyLinkingError = "this pluxy is waiting for a home to approve its link request, so devices cannot link to it; pluxy unlink cancels the request"
)

type HomeError struct {
	Code    string
	Message string
	Status  int
	Shaped  bool
	Cause   error
}

func (e *HomeError) Error() string { return e.Message }

func (e *HomeError) Unwrap() error { return e.Cause }

type homeLink struct {
	AllowUpdates bool `json:"allow_updates,omitempty"`

	HomeID    string    `json:"home_id"`
	LeaseLink string    `json:"lease_link,omitempty"`
	HomeName  string    `json:"home_name"`
	Name      string    `json:"name"`
	Address   string    `json:"address"`
	Token     string    `json:"token"`
	CoreID    string    `json:"core_id"`
	Match     string    `json:"match"`
	LinkedAt  time.Time `json:"linked_at"`

	Addresses     []knownAddress `json:"addresses,omitempty"`
	OnHomeNetwork bool           `json:"on_home_network,omitempty"`
}

type attempt struct {
	switchRevision string

	asked   management.LinkAttempt
	name    string
	home    management.LinkHome
	id      string
	secret  string
	match   string
	expires time.Time
	cancel  context.CancelFunc
}

func (a *attempt) refusal() error {
	if a.id == "" {
		return ErrAsking
	}
	return ErrWaiting
}

type Node struct {
	notices  sync.Mutex
	file     linkFile
	ends     jsonFile[management.LinkEnded]
	self     Self
	now      func() time.Time
	isHome   func() error
	ctx      context.Context
	stop     context.CancelFunc
	wg       sync.WaitGroup
	plain    *http.Client
	resolve  func(ctx context.Context, host string) ([]netip.Addr, error)
	dialIP   func(ctx context.Context, network, address string) (net.Conn, error)
	ping     time.Duration
	pong     time.Duration
	answered time.Duration
	settle   time.Duration
	nudges   time.Duration
	awake    func() time.Duration
	nudged   atomic.Pointer[nudgeTime]
	nudge    chan struct{}
	woke     atomic.Bool

	mu             sync.Mutex
	link           *homeLink
	switchRevision string
	takingOver     bool
	attempt        *attempt
	failed         *management.LinkAttempt
	connection     string
	since          time.Time
	lastErr        string
	trouble        map[string]string
	homeVer        string
	homeLimits     bool
	clockAhead     time.Duration
	usageAhead     atomic.Int64
	ended          *management.LinkEnded
	cancelConn     context.CancelFunc
	cancelSearch   context.CancelCauseFunc
	tryFirst       string
	onHome         func(home, leaseLink string)
	onLeases       func(home string, accounts []json.RawMessage, keep []string)
	online         *peer
	missing        []management.MissingProvider
	missingOut     chan struct{}
	updateOut      chan struct{}
	update         management.DeviceUpdate
	onUpdate       func(func() bool)
	statusOut      chan struct{}
	statusEvery    time.Duration
	statusTools    atomic.Pointer[[]management.DeviceTool]
	statusAccounts []management.DeviceAccount
	statusPackages []management.DevicePackage
	running        []management.ComputerRequest
	runningOut     chan struct{}
	computers      computersAnswer
	computersAsk   *computersAsk
	spendReplies   map[string]chan bool
	onOnline       func()
	onInstall      func()
	onChange       func()
	encrypts       func(ctx context.Context, addr netip.Addr) bool
	keys           keptCopy[HomeKeys]
	settings       keptCopy[HomeSettings]
	routing        routingSync
	usage          *outbox
}

func NewNode(path, endedPath string, self Self, validConfig func(json.RawMessage) error) *Node {
	ctx, stop := context.WithCancel(context.Background())
	n := &Node{file: newLinkFile(path), ends: jsonFile[management.LinkEnded]{path: endedPath},
		keys: newKeptKeys(filepath.Join(filepath.Dir(path), HomeKeysFile)), settings: newKeptSettings(filepath.Join(filepath.Dir(path), HomeSettingsFile), validConfig),
		usage: newOutbox(filepath.Dir(path)), self: self, now: time.Now, ctx: ctx, stop: stop, missingOut: make(chan struct{}, 1), updateOut: make(chan struct{}, 1), statusOut: make(chan struct{}, 1), runningOut: make(chan struct{}, 1), statusEvery: statusEvery, ping: pingEvery,
		pong: pongWithin, answered: pingAnswered, settle: settleFor, nudges: nudgeEvery, nudge: make(chan struct{}, 1)}
	started := time.Now()
	n.awake = func() time.Duration { return time.Since(started) }
	n.resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
	n.dialIP = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	n.plain = newPlainClient(n.dialOnly(n.plainAllowed, errPlainRefused))
	n.ended = n.loadEnded()
	l, found, err := n.file.read()
	if found {
		l.knowsItsAddress()
		n.link, n.ended = &l, nil
	}
	home := ""
	if n.link != nil {
		home = n.link.HomeID
	}
	if err == nil {
		n.keys.load(home, l.LeaseLink)
		n.settings.load(home, l.LeaseLink)
		n.usage.load(home)
	}
	return n
}

type linkFile struct{ *keptfile.File }

func newLinkFile(path string) linkFile {
	return linkFile{keptfile.New(path, "the link to the home", "this pluxy does not connect to its home", func(b []byte) error {
		var l homeLink
		if err := json.Unmarshal(b, &l); err != nil {
			return err
		}
		if l.Token == "" || l.Address == "" || l.HomeID == "" {
			return errors.New("it names no home, address or token")
		}
		return nil
	})}
}

func (f linkFile) read() (l homeLink, found bool, err error) {
	b, err := f.Load()
	if errors.Is(err, fs.ErrNotExist) {
		return l, false, nil
	}
	if err != nil {
		return l, false, err
	}
	err = json.Unmarshal(b, &l)
	return l, err == nil, err
}

func (f linkFile) switchTo(l *homeLink) error {
	err := f.SaveJSON(*l)
	if err == nil {
		return nil
	}
	var saved homeLink
	b, readErr := f.Peek()
	if readErr != nil || json.Unmarshal(b, &saved) != nil || saved.HomeID != l.HomeID || saved.Token != l.Token {
		return fmt.Errorf("the new home accepted this computer but pluxy could not save its link. Try the same code again before it expires: %w", err)
	}
	log.Printf("error: link: the new link was written but its folder could not be synced: %v", err)
	_, _ = f.Load()
	return nil
}

func LinkedHome(path string) (home, leaseLink string) {
	var l homeLink
	if b, err := newLinkFile(path).Peek(); err == nil {
		_ = json.Unmarshal(b, &l)
	}
	return l.HomeID, l.LeaseLink
}

func (n *Node) loadEnded() *management.LinkEnded {
	e, found, err := n.ends.load()
	if err == nil && found && (!slices.Contains(endings, e.Why) || e.At.IsZero()) {
		err = errors.New("it names no known reason or time")
	}
	if err != nil {
		log.Printf("error: link: %s cannot be used, so pluxy link status does not say why the last link ended: %v", n.ends.path, err)
		return nil
	}
	if !found {
		return nil
	}
	e.Message = cleanTo(e.Message, maxReason)
	if e.Home != nil {
		e.Home.CoreID, e.Home.Name, e.Home.Address, e.Home.Version = clean(e.Home.CoreID), clean(e.Home.Name), cleanTo(e.Home.Address, maxReason), clean(e.Home.Version)
	}
	return &e
}

var endings = []string{management.EndedUnlinkedByHome, management.EndedUnlinked, management.EndedDeclined, management.EndedExpired, management.EndedFailed}

func (n *Node) SetIsHome(f func() error) { n.isHome = f }

func (n *Node) OnHomeChange(f func(home, leaseLink string)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onHome = f
}

func (n *Node) OnLeases(f func(home string, accounts []json.RawMessage, keep []string)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onLeases = f
}

func (n *Node) OnOnline(f func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onOnline = f
}

func (n *Node) OnChange(f func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onChange = f
}

func (n *Node) changed() {
	if n.onChange != nil {
		n.onChange()
	}
}

func (n *Node) Ask(id string) bool {
	n.mu.Lock()
	p := n.online
	n.mu.Unlock()
	if p == nil {
		return false
	}
	go func() {
		if err := p.send(n.ctx, leaseAsk{Type: msgLeaseAsk, ID: id}); err != nil {
			log.Printf("link: asking your home for a new lease of account %s: %v", id, err)
		}
	}()
	return true
}

type nudgeTime struct {
	awake time.Duration
	wall  time.Time
}

func (n *Node) Nudge() {
	now, last := &nudgeTime{awake: n.awake(), wall: n.now().Round(0)}, n.nudged.Load()
	recent := last != nil && now.awake-last.awake < n.nudges && now.wall.Sub(last.wall) < n.nudges
	if recent || !n.nudged.CompareAndSwap(last, now) {
		return
	}
	select {
	case n.nudge <- struct{}{}:
	default:
	}
}

func (n *Node) Woke() {
	n.woke.Store(true)
	n.mu.Lock()
	n.usageAhead.Store(0)
	n.mu.Unlock()
	n.Nudge()
	n.LeasesAgain()
}

func (n *Node) HomeMayAnswer() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.link != nil && (n.connection == management.ConnectionOnline || n.now().Sub(n.since) < homeMissedFor)
}

func (n *Node) ClockAheadOfHome() time.Duration {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.clockAhead
}

func (n *Node) AtHome(t time.Time) time.Time {
	return t.Add(-time.Duration(n.usageAhead.Load()))
}

func (n *Node) tookLeases(l *homeLink, m leasesMessage) {
	ahead := time.Duration(0)
	if m.Now != 0 {
		ahead = n.now().Sub(time.Unix(m.Now, 0)).Round(clocksAgree)
	}
	n.mu.Lock()
	if n.link != l {
		n.mu.Unlock()
		return
	}
	f, was := n.onLeases, n.clockAhead
	n.clockAhead = ahead
	n.usageAhead.Store(int64(ahead))
	n.mu.Unlock()
	if ahead != was && ahead != 0 {
		log.Printf("link: this computer's clock and its home's differ by %s, so the times your home sends are read by your home's clock. Set both clocks right", ahead.Abs())
	}
	if f != nil {
		f(l.HomeID, m.Accounts, m.Keep)
	}
}

func (n *Node) Start() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != nil {
		n.connect()
	}
}

func (n *Node) Stop() {
	n.mu.Lock()
	n.stop()
	n.mu.Unlock()
	n.wg.Wait()
}

func (n *Node) Busy() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.link != nil || n.attempt != nil
}

func (n *Node) HomeBlocker() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case n.link != nil:
		return ErrIsNode
	case n.attempt == nil:
		return nil
	case n.attempt.id == "":
		return errNodeAsking
	}
	return errNodeWaiting
}

func (n *Node) CanLink() error {
	if n.isHome != nil {
		if err := n.isHome(); err != nil {
			return err
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case n.link != nil:
		return ErrLinked
	case n.attempt != nil:
		return n.attempt.refusal()
	}
	return nil
}

func (n *Node) switchRevisionLocked() string {
	if n.link == nil || n.cancelConn == nil || n.online != nil || n.connection == management.ConnectionOnline || n.ctx.Err() != nil {
		return ""
	}
	return n.switchRevision
}

func (n *Node) Status() management.LinkStatus {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.statusLocked()
}

func (n *Node) statusLocked() management.LinkStatus {
	s := management.LinkStatus{State: management.LinkNone, CoreID: n.self.CoreID, Name: n.self.Name, OS: n.self.OS, Ended: n.ended}
	switch {
	case n.link != nil:
		s.RoutingSync = n.routing.status()
		s.Name = cmpOr(n.link.Name, s.Name)
		at, since := n.link.LinkedAt, second(n.since)
		s.State, s.LinkedAt, s.Match = management.LinkLinked, &at, n.link.Match
		s.Home = &management.LinkHome{CoreID: n.link.HomeID, Name: n.link.HomeName, Address: n.link.Address, Version: n.homeVer}
		s.Connection, s.Since, s.LastError = n.connection, &since, n.lastErr
		s.Addresses = n.addressViews(n.link)
		s.UsagePending = n.usage.pending()
		s.Providers = slices.Clone(n.missing)
		s.SwitchRevision = n.switchRevisionLocked()
		if n.onUpdate != nil {
			u := n.updateView()
			s.Update = &u
		}
	case n.attempt == nil:
		s.Attempt = n.failed
	case n.attempt.id == "":
		asked := n.attempt.asked
		s.Attempt = &asked
	default:
		home, expires := n.attempt.home, n.attempt.expires
		s.State, s.Home, s.Match, s.ExpiresAt = management.LinkWaiting, &home, n.attempt.match, &expires
	}
	return s
}

func (n *Node) Link(ctx context.Context, address, name string) (management.LinkStatus, error) {
	return n.linkTo(ctx, address, name, "")
}

func (n *Node) Switch(ctx context.Context, revision, address, name string) (management.LinkStatus, error) {
	if revision == "" {
		return management.LinkStatus{}, ErrLinkChanged
	}
	if !IsJoinCode(address) {
		return management.LinkStatus{}, errBadCode
	}
	return n.linkTo(ctx, address, name, revision)
}

func (n *Node) linkTo(ctx context.Context, address, name, revision string) (management.LinkStatus, error) {
	joining := IsJoinCode(address)
	addr, err := GivenAddress(address)
	if err != nil && !joining {
		return management.LinkStatus{}, err
	}
	if n.isHome != nil {
		if err := n.isHome(); err != nil {
			return management.LinkStatus{}, err
		}
	}
	if name = clean(name); name == "" {
		name = n.self.Name
	}
	if joining {
		return n.join(ctx, address, name, revision)
	}
	n.mu.Lock()
	switch {
	case n.link != nil:
		l := n.link
		n.mu.Unlock()
		return n.readdress(ctx, l, addr)
	case n.attempt != nil:
		err := n.attempt.refusal()
		n.mu.Unlock()
		return management.LinkStatus{}, err
	}
	a := &attempt{name: name}
	n.startAttempt(a, management.LinkAttempt{Address: shownAddress(addr)})
	n.mu.Unlock()
	fail := func(err error) (management.LinkStatus, error) {
		n.failAttempt(ctx, a, err)
		return management.LinkStatus{}, err
	}
	var d management.Descriptor
	if err := n.call(ctx, http.MethodGet, addr+WellKnown, "", nil, &d); err != nil {
		return fail(n.diagnosed([]string{addr}, map[string]error{addr: err}, withoutName(addr, err)))
	}
	switch {
	case !ValidCoreID(d.CoreID):
		return fail(&HomeError{Code: "unexpected", Message: fmt.Sprintf("%s did not answer as a pluxy home: its core id is malformed", placeOf(addr))})
	case d.CoreID == n.self.CoreID:
		return fail(&HomeError{Code: "conflict", Message: "that address is this pluxy: link to the pluxy on another computer"})
	case d.Link != management.LinkOpen:
		return fail(&HomeError{Code: "link_closed", Message: fmt.Sprintf("the pluxy at %s is not taking link requests: run pluxy device add on it, then try again", placeOf(addr))})
	}
	var r askReply
	if err := n.call(ctx, http.MethodPost, addr+requestsPath, "", askBody{CoreID: n.self.CoreID, Name: name, OS: n.self.OS, Version: n.self.Version}, &r); err != nil {
		return fail(withoutName(addr, err))
	}
	if !wordy(r.ID, 64) || !wordy(r.Secret, 64) || !validMatch(r.Match) {
		return fail(&HomeError{Code: "unexpected", Message: fmt.Sprintf("%s did not answer as a pluxy home: its link request reply is malformed", placeOf(addr))})
	}
	d.Name, d.Version = clean(d.Name), clean(d.Version)
	if latest := n.now().Add(requestFor); r.ExpiresAt.After(latest) || r.ExpiresAt.IsZero() {
		r.ExpiresAt = latest
	}
	actx, cancel := context.WithDeadline(n.ctx, r.ExpiresAt.Add(time.Minute))
	n.mu.Lock()
	a.home = management.LinkHome{CoreID: d.CoreID, Name: d.Name, Address: addr, Version: d.Version}
	a.id, a.secret, a.match, a.expires, a.cancel = r.ID, r.Secret, r.Match, r.ExpiresAt, cancel
	n.setEnded(nil)
	n.changed()
	n.mu.Unlock()
	log.Printf("link: asked %s (%s) to link; match: %s", d.Name, addr, r.Match)
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		defer cancel()
		n.await(actx, a)
	}()
	return n.Status(), nil
}

func (n *Node) startAttempt(a *attempt, asked management.LinkAttempt) {
	asked.StartedAt = second(n.now())
	a.asked = asked
	n.attempt, n.failed = a, nil
	n.changed()
}

func (n *Node) failAttempt(ctx context.Context, a *attempt, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.attempt != a {
		return
	}
	if a.switchRevision != "" {
		n.attempt = nil
		n.changed()
		return
	}
	if ctx.Err() != nil {
		err = errAskerLeft
	}
	failed, at := a.asked, second(n.now())
	failed.EndedAt, failed.Code, failed.Error = &at, attemptCode(err), cleanTo(err.Error(), maxReason)
	n.attempt, n.failed = nil, &failed
	n.changed()
}

func attemptCode(err error) string {
	var he *HomeError
	switch {
	case errors.Is(err, errAskerLeft):
		return management.LinkAskerLeft
	case errors.As(err, &he):
		switch he.Code {
		case "invalid_request", "link_closed", "code_ended", "not_reachable", "conflict":
			return he.Code
		}
		return "home_refused"
	case errors.Is(err, ErrUnreachable):
		return CodeUnreached(err)
	}
	return "internal"
}

func (n *Node) await(ctx context.Context, a *attempt) {
	path := a.home.Address + requestsPath + "/" + url.PathEscape(a.id) + "?wait=1"
	backoff := time.Second
	for {
		next := time.Now().Add(pollAtLeast)
		var ans answer
		err := n.call(ctx, http.MethodGet, path, a.secret, nil, &ans)
		var he *HomeError
		switch {
		case ctx.Err() != nil:
			n.endAttempt(a, management.EndedExpired, "your home did not answer before the request expired")
			return
		case errors.As(err, &he) && he.Code == "not_found":
			n.endAttempt(a, management.EndedExpired, "the link request expired before anyone approved it")
			return
		case errors.As(err, &he) && !errors.Is(err, errPlainRefused):
			n.endAttempt(a, management.EndedFailed, he.Message)
			return
		case err != nil:
			select {
			case <-ctx.Done():
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		backoff = time.Second
		switch ans.State {
		case answerPending:
			select {
			case <-ctx.Done():
			case <-time.After(time.Until(next)):
			}
			continue
		case answerDeclined:
			n.endAttempt(a, management.EndedDeclined, "your home declined the link request")
			return
		case answerApproved:
			if _, err := n.approved(a, ans, nil); err != nil {
				n.endAttempt(a, management.EndedFailed, err.Error())
			}
			return
		default:
			n.endAttempt(a, management.EndedFailed, fmt.Sprintf("your home answered %q, which this pluxy does not know", ans.State))
			return
		}
	}
}

func (n *Node) endAttempt(a *attempt, why, msg string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.attempt != a {
		return
	}
	n.attempt = nil
	home := a.home
	n.setEnded(&management.LinkEnded{Why: why, At: second(n.now()), Home: &home, Message: msg})
	n.changed()
	log.Printf("link: linking to %s ended: %s", home.Name, msg)
}

func (a *attempt) accepts(ans answer) bool {
	token, ok := strings.CutPrefix(ans.Token, "pxd_")
	if ans.CoreID != a.home.CoreID || !ok || !wordy(token, 64) {
		return false
	}
	if a.switchRevision != "" {
		b, err := base64.RawURLEncoding.Strict().DecodeString(token)
		return ans.State == answerApproved && err == nil && len(b) == 32
	}
	return true
}

func (n *Node) approved(a *attempt, ans answer, others []string) (management.LinkStatus, error) {
	if !a.accepts(ans) {
		return management.LinkStatus{}, &HomeError{Code: "unexpected", Message: "your home did not send a valid approval for this link"}
	}
	l := &homeLink{HomeID: a.home.CoreID, HomeName: cmpOr(clean(ans.Name), a.home.Name), Address: a.home.Address, Token: ans.Token,
		Name: a.name, CoreID: n.self.CoreID, Match: a.match, LinkedAt: second(n.now()), LeaseLink: randomText(16)}
	l.knowsItsAddress()
	l.alsoAt(others)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.attempt != a {
		return management.LinkStatus{}, errors.New("the link request was withdrawn")
	}
	if a.switchRevision != "" {
		if a.switchRevision != n.switchRevisionLocked() {
			return management.LinkStatus{}, ErrLinkChanged
		}
		if err := n.file.switchTo(l); err != nil {
			return management.LinkStatus{}, err
		}
		old := n.link
		n.clearHomeLocked()
		n.wg.Go(func() {
			tell, cancel := context.WithTimeout(n.ctx, unlinkTellWait)
			defer cancel()
			_ = n.leave(tell, old)
		})
	} else if err := n.file.SaveJSON(*l); err != nil {
		return management.LinkStatus{}, fmt.Errorf("link: %w", err)
	}
	n.attempt = nil
	n.setEnded(nil)
	n.link = l
	if n.onHome != nil {
		n.onHome(l.HomeID, l.LeaseLink)
	}
	n.usage.load(l.HomeID)
	log.Printf("link: linked to %s (%s)", l.HomeName, l.Address)
	n.connect()
	n.changed()
	return n.statusLocked(), nil
}

func (n *Node) Withdraw(ctx context.Context, match string) (management.UnlinkReply, error) {
	n.mu.Lock()
	a := n.attempt
	if a == nil || a.cancel == nil || a.match != match {
		n.mu.Unlock()
		return management.UnlinkReply{}, ErrNotFound
	}
	n.mu.Unlock()
	r, ok := n.withdraw(ctx, a)
	if !ok {
		return management.UnlinkReply{}, ErrNotFound
	}
	return r, nil
}

func (n *Node) withdraw(ctx context.Context, a *attempt) (r management.UnlinkReply, ok bool) {
	n.mu.Lock()
	if n.attempt != a {
		n.mu.Unlock()
		return r, false
	}
	n.attempt = nil
	home := a.home
	n.setEnded(&management.LinkEnded{Why: management.EndedUnlinked, At: second(n.now()), Home: &home,
		Message: "the link request was withdrawn here"})
	n.changed()
	n.mu.Unlock()
	a.cancel()
	path := a.home.Address + requestsPath + "/" + url.PathEscape(a.id)
	err := n.call(ctx, http.MethodDelete, path, a.secret, nil, nil)
	return management.UnlinkReply{LinkStatus: n.Status(), HomeTold: err == nil}, true
}

var unlinkTellWait = 5 * time.Second

func (n *Node) Unlink(ctx context.Context) (management.UnlinkReply, error) {
	return n.unlink(ctx, nil)
}

func (n *Node) UnlinkForSwitch(ctx context.Context, revision string) (management.UnlinkReply, error) {
	return n.unlink(ctx, &revision)
}

func (n *Node) unlink(ctx context.Context, revision *string) (management.UnlinkReply, error) {
	n.mu.Lock()
	if revision != nil && (*revision == "" || *revision != n.switchRevisionLocked()) {
		n.mu.Unlock()
		return management.UnlinkReply{}, ErrLinkChanged
	}
	a, l := n.attempt, n.link
	if a != nil && a.id == "" {
		n.mu.Unlock()
		return management.UnlinkReply{}, ErrAsking
	}
	if l != nil && n.cancelConn != nil {
		n.cancelConn()
		n.cancelConn = nil
	}
	n.mu.Unlock()
	tell, cancel := context.WithTimeout(ctx, unlinkTellWait)
	defer cancel()
	switch {
	case a != nil:
		r, ok := n.withdraw(tell, a)
		if !ok {
			return n.Unlink(ctx)
		}
		return r, nil
	case l != nil:
		err := n.leave(tell, l)
		var he *HomeError
		told := err == nil || errors.As(err, &he) && he.Code == "unauthorized"
		n.mu.Lock()
		if revision != nil && n.link != l {
			n.mu.Unlock()
			return management.UnlinkReply{}, ErrLinkChanged
		}
		err = n.dropLocked(l, management.LinkEnded{Why: management.EndedUnlinked, Message: "unlinked here"})
		n.mu.Unlock()
		if err != nil {
			return management.UnlinkReply{}, err
		}
		s := n.Status()
		s.Name = cmpOr(l.Name, s.Name)
		return management.UnlinkReply{LinkStatus: s, HomeTold: told}, nil
	}
	return management.UnlinkReply{LinkStatus: n.Status(), HomeTold: true}, nil
}

func (n *Node) leave(ctx context.Context, l *homeLink) error {
	s := n.search(ctx, l.HomeID, n.waysHome(l))
	defer s.stop()
	r := s.next()
	if r == nil {
		return s.failed(n.lastAddress(l))
	}
	defer r.close()
	return callWith(ctx, r.client, http.MethodDelete, r.address+devicePath+"?reason=unlink", l.Token, nil, nil)
}

func (n *Node) drop(l *homeLink, ended management.LinkEnded) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.dropLocked(l, ended)
}

func (n *Node) dropLocked(l *homeLink, ended management.LinkEnded) error {
	if n.link != l {
		return nil
	}
	if err := n.file.Remove(); err != nil {
		return err
	}
	n.clearHomeLocked()
	home := management.LinkHome{CoreID: l.HomeID, Name: l.HomeName, Address: l.Address}
	ended.At, ended.Home = second(n.now()), &home
	n.setEnded(&ended)
	if n.onHome != nil {
		n.onHome("", "")
	}
	n.changed()
	log.Printf("link: unlinked from %s: %s", l.HomeName, ended.Message)
	return nil
}

func (n *Node) clearHomeLocked() {
	if n.cancelConn != nil {
		n.cancelConn()
		n.cancelConn = nil
	}
	n.link, n.connection, n.lastErr, n.homeVer, n.trouble = nil, "", "", "", nil
	n.homeLimits = false
	n.missing = nil
	n.statusAccounts = slices.DeleteFunc(n.statusAccounts, func(a management.DeviceAccount) bool { return a.Source == "home" })
	n.cancelSearch = nil
	n.tryFirst = ""
	n.clockAhead = 0
	n.usageAhead.Store(0)
	n.online = nil
	n.finishComputers()
	n.computers = computersAnswer{}
	n.running = nil
	n.keys.drop()
	n.settings.drop()
	n.routing = routingSync{latest: n.routing.latest, settled: n.routing.latest}
	n.usage.leave()
}

func (n *Node) setEnded(e *management.LinkEnded) {
	if e != nil {
		e.Message = cleanTo(e.Message, maxReason)
	}
	n.ended = e
	var err error
	if e == nil {
		err = n.ends.remove()
	} else {
		err = n.ends.save(*e)
	}
	if err != nil {
		log.Printf("error: %v", err)
	}
}

func (n *Node) connect() {
	ctx, cancel := context.WithCancel(n.ctx)
	n.cancelConn = cancel
	n.switchRevision = randomText(16)
	n.connection, n.since, n.lastErr = management.ConnectionConnecting, n.now(), ""
	l := n.link
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		n.run(ctx, l)
	}()
}

func (n *Node) saveLink(l *homeLink) {
	if err := n.file.SaveJSON(*l); err != nil {
		log.Printf("error: link: the addresses of your home apply until this pluxy stops: %v", err)
	}
}

func (n *Node) setConnection(l *homeLink, state, lastErr string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != l {
		return
	}
	was, wasErr := n.connection, n.lastErr
	if (n.connection == management.ConnectionOnline) != (state == management.ConnectionOnline) {
		n.since = n.now()
		if state == management.ConnectionOnline {
			n.switchRevision = randomText(16)
		}
	}
	n.connection = state
	if lastErr != "" || state == management.ConnectionOnline {
		n.lastErr = cleanTo(lastErr, maxReason)
	}
	if n.connection != was || n.lastErr != wasErr {
		n.changed()
	}
}

func (n *Node) run(ctx context.Context, l *homeLink) {
	backoff := time.Second
	var reason string
	for ctx.Err() == nil {
		online, err := n.session(ctx, l)
		if ctx.Err() != nil {
			return
		}
		if err == errAddressChanged {
			continue
		}
		var gone *goneError
		if errors.As(err, &gone) {
			return
		}
		if online {
			backoff = time.Second
			reason = ""
		}
		msg := "the connection to your home ended"
		var closed websocket.CloseError
		switch {
		case errors.As(err, &closed):
			reason = cleanTo(closed.Reason, maxReason)
			if reason != "" {
				msg = "your home closed the connection: " + reason
			}
		case err != nil:
			msg = err.Error()
			if reason != "" && errors.Is(err, errHomeRefused) {
				msg = fmt.Sprintf("%s. Your home reported %q", msg, reason)
			}
		}
		n.setConnection(l, management.ConnectionOffline, msg)
		select {
		case <-ctx.Done():
			return
		case <-n.nudge:
		case <-time.After(backoff/2 + rand.N(backoff/2)):
		}
		backoff = min(backoff*2, reconnectWithin)
		if n.woke.Swap(false) {
			backoff = time.Second
		}
		n.setConnection(l, management.ConnectionConnecting, "")
	}
}

var errHomeSilent = errors.New("your home did not answer when this pluxy checked the connection")
var errAddressChanged = errors.New("your home has a new address")

type goneError struct{ why, movedTo string }

func (e *goneError) Error() string { return e.why }

func (n *Node) session(ctx context.Context, l *homeLink) (bool, error) {
	dial, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var first string
	n.mu.Lock()
	if n.link == l {
		n.cancelSearch = cancel
		first, n.tryFirst = n.tryFirst, ""
	}
	n.mu.Unlock()
	online, err := n.tryHome(dial, l, first)
	var gone *goneError
	if errors.As(err, &gone) {
		n.mu.Lock()
		defer n.mu.Unlock()
		if cause := context.Cause(dial); cause != nil {
			return false, cause
		}
		_ = n.dropLocked(l, management.LinkEnded{Why: management.EndedUnlinkedByHome, Message: gone.why, MovedTo: gone.movedTo})
	}
	return online, err
}

func (n *Node) tryHome(ctx context.Context, l *homeLink, first string) (bool, error) {
	s := n.search(ctx, l.HomeID, n.waysHome(l))
	defer s.stop()
	for r := s.nextPreferring(first); r != nil; r = s.next() {
		ws, hello, err := n.greet(ctx, l, r)
		if gone := (*goneError)(nil); errors.As(err, &gone) {
			r.close()
			return false, err
		}
		if err != nil {
			r.close()
			s.errs[r.address] = err
			continue
		}
		s.stop()
		if err := n.finishSearch(ctx, l, s.errs); err != nil {
			_ = ws.CloseNow()
			return false, err
		}
		return true, n.stay(ctx, l, r, ws, hello)
	}
	for address, err := range s.errs {
		s.errs[address] = connectError(err)
	}
	if err := n.finishSearch(ctx, l, s.errs); err != nil {
		return false, err
	}
	return false, s.failed(n.lastAddress(l))
}

func (n *Node) greet(ctx context.Context, l *homeLink, r *route) (*websocket.Conn, message, error) {
	ctx, cancel := context.WithTimeout(ctx, reachWithin)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(r.address, "http")+connectPath, &websocket.DialOptions{HTTPClient: r.client,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + l.Token}}, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound) {
			return nil, message{}, forgotten(ctx, l, r, err)
		}
		if resp != nil && resp.StatusCode == http.StatusServiceUnavailable {
			var refusal struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.NewDecoder(resp.Body).Decode(&refusal) == nil && refusal.Error.Message != "" {
				return nil, message{}, homeUnreachable(errors.New("your home says: " + refusal.Error.Message))
			}
		}
		return nil, message{}, connectError(err)
	}
	ws.SetReadLimit(maxLeases)
	var hello message
	err = wsjson.Write(ctx, ws, message{Type: msgHello, CoreID: n.self.CoreID, Name: cmpOr(l.Name, n.self.Name), Version: n.self.Version, OS: n.self.OS, Tells: []string{tellsLimits, tellsRouting}})
	if err == nil {
		err = wsjson.Read(ctx, ws, &hello)
	}
	switch {
	case err != nil:
		err = homeUnreachable(err)
	case hello.Type == msgUnlinked:
		err = &goneError{why: cmpOr(clean(hello.Reason), EndedByHome), movedTo: clean(hello.MovedTo)}
	case hello.Type != msgHello || hello.CoreID != l.HomeID:
		err = errors.New("the address answers as another pluxy than your home this one linked to")
	}
	if err != nil {
		_ = ws.CloseNow()
		return nil, message{}, err
	}
	return ws, hello, nil
}

func (n *Node) stay(ctx context.Context, l *homeLink, r *route, ws *websocket.Conn, hello message) error {
	var sending sync.WaitGroup
	defer sending.Wait()
	defer waitUntilDone(ctx, func() { _ = ws.CloseNow() })
	n.arrived(l, r)
	p := &peer{ws: ws, spend: slices.Contains(hello.Tells, msgSpend), tellsComputers: slices.Contains(hello.Tells, msgComputers)}
	sctx, scancel := context.WithCancelCause(ctx)
	defer scancel(nil)
	n.mu.Lock()
	if n.link != l {
		n.mu.Unlock()
		return ErrLinkChanged
	}
	n.homeVer, n.homeLimits = clean(hello.Version), slices.Contains(hello.Tells, tellsLimits)
	n.routing.receipt = ""
	n.online = p
	online := n.onOnline
	n.mu.Unlock()
	n.setConnection(l, management.ConnectionOnline, "")
	log.Printf("link: connected to %s (%s)", l.HomeName, r.address)
	sending.Go(func() { n.sendMissing(sctx, p) })
	sending.Go(func() { n.sendStatus(sctx, p) })
	go n.sendUpdates(sctx, p, l)
	sending.Go(func() { n.sendRunning(sctx, p) })
	if online != nil {
		online()
	}
	n.usage.online()
	sending.Go(func() { n.sendUsage(sctx, p) })
	defer func() {
		n.mu.Lock()
		if n.online == p {
			n.online = nil
			n.finishComputers()
		}
		n.mu.Unlock()
	}()
	var check atomic.Pointer[time.Timer]
	heard := func() {
		if t := check.Swap(nil); t != nil {
			t.Stop()
		}
	}
	defer heard()
	expect := func(within time.Duration) {
		if t := check.Swap(time.AfterFunc(within, func() { scancel(errHomeSilent) })); t != nil {
			t.Stop()
		}
	}
	go func() {
		t := time.NewTicker(n.ping)
		defer t.Stop()
		connected := time.Now()
		for {
			select {
			case <-sctx.Done():
				return
			case <-n.nudge:
				if time.Since(connected) < n.settle {
					continue
				}
				expect(n.pong)
				if err := p.send(sctx, message{Type: msgPing}); err != nil {
					scancel(nil)
					return
				}
			case <-t.C:
				if !r.allowedStill(sctx) {
					scancel(r.refused)
					return
				}
				if check.Load() == nil {
					expect(n.answered)
				}
				if err := p.send(sctx, message{Type: msgPing}); err != nil {
					scancel(nil)
					return
				}
			}
		}
	}()
	err := p.serve(sctx, n.fromHome(p, l), heard)
	if cause := context.Cause(sctx); cause != nil && (errors.Is(cause, r.refused) || errors.Is(cause, errHomeSilent)) {
		log.Printf("link: closed the connection to %s (%s): %v", l.HomeName, r.address, cause)
		return cause
	}
	if gone := (*goneError)(nil); errors.As(err, &gone) {
		return err
	}
	var closeErr websocket.CloseError
	if errors.As(err, &closeErr) && (closeErr.Code == websocket.StatusGoingAway || closeErr.Code == websocket.StatusNormalClosure) {
		return closeErr
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return homeUnreachable(err)
}

func (n *Node) fromHome(p *peer, l *homeLink) handlers {
	return handlers{
		msgLeases: func(_ context.Context, raw json.RawMessage) error {
			var m leasesMessage
			if err := json.Unmarshal(raw, &m); err != nil {
				log.Printf("error: link: your home's accounts message cannot be read, so the accounts it lends stay as they were: %v", err)
				return nil
			}
			n.tookLeases(l, m)
			return nil
		},
		msgAddresses: on(func(_ context.Context, m addressesMessage) error {
			n.keepAddresses(l, m.Addresses)
			return nil
		}),
		msgKeys: on(func(_ context.Context, m keysMessage) error {
			n.keep(l, func() { n.keys.set(l.HomeID, l.LeaseLink, m.HomeKeys) })
			return nil
		}),
		msgSettings: func(_ context.Context, raw json.RawMessage) error {
			n.receiveSettings(p, l, raw)
			return nil
		},
		msgSpendAnswer: on(func(_ context.Context, m spendAnswer) error { n.spendAnswer(p, m); return nil }),
		msgComputers: on(func(_ context.Context, m computersMessage) error {
			n.tookComputers(l, m)
			return nil
		}),
		msgUpdate: func(context.Context, json.RawMessage) error { n.requestUpdate(l, p); return nil },
		msgInstall: func(context.Context, json.RawMessage) error {
			n.mu.Lock()
			f := n.onInstall
			n.mu.Unlock()
			if f != nil {
				f()
			}
			return nil
		},
		msgName: on(func(_ context.Context, m message) error {
			n.named(l, m.Name)
			return nil
		}),
		msgUsageAck: on(func(_ context.Context, m usageAck) error {
			n.keep(l, func() { n.usage.ack(m.Seq) })
			return nil
		}),
		msgUnlinked: on(func(ctx context.Context, m message) error {
			waitUntilDone(ctx, func() { _ = p.ws.Close(websocket.StatusNormalClosure, "") })
			return &goneError{why: cmpOr(clean(m.Reason), EndedByHome), movedTo: clean(m.MovedTo)}
		}),
	}
}

func (n *Node) keep(l *homeLink, set func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link == l {
		set()
	}
}

func forgotten(ctx context.Context, l *homeLink, r *route, dialErr error) error {
	err := r.meet(ctx, l.HomeID)
	if another := (*anotherPluxyError)(nil); errors.As(err, &another) {
		return err
	}
	if err != nil {
		return homeUnreachable(dialErr)
	}
	return &goneError{why: EndedByHome}
}

var ErrUnreachable = errors.New("your home cannot be reached")

var errHomeRefused = errors.New("the connection to your home was refused. Check that pluxy is running there")

func homeUnreachable(err error) error {
	return fmt.Errorf("%w: %s", ErrUnreachable, cleanTo(err.Error(), maxReason))
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// https://www.rfc-editor.org/rfc/rfc1035#section-2.3.4
const longestLabel = 63

var errNoSuchName = &HomeError{Code: "invalid_request", Message: fmt.Sprintf("that is not a home's address: a part of its name is longer than %d characters, which no name has. If it is a join code, copy all of it, from %s on", longestLabel, management.JoinCodePrefix)}

func NormalizeAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", &HomeError{Code: "invalid_request", Message: "enter your home address as http://host:port or https://host"}
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", &HomeError{Code: "invalid_request", Message: "enter only the scheme, host and port of your home address"}
	}
	if slices.ContainsFunc(strings.Split(u.Hostname(), "."), func(label string) bool { return len(label) > longestLabel }) {
		return "", errNoSuchName
	}
	host := u.Host
	if u.Port() == "" && u.Scheme == "http" {
		host = net.JoinHostPort(strings.Trim(u.Hostname(), "[]"), strconv.Itoa(DefaultPort))
	}
	return u.Scheme + "://" + host, nil
}

var errPlainRefused = errors.New("plain http carries the link's token, so it goes only to this computer, a local network or an address a network such as Tailscale encrypts: link to your home's tailnet address with Tailscale here on its own network interface, not in userspace networking, or give your home's https:// address")

func PlainAllowed(ctx context.Context, a netip.Addr, encrypts func(context.Context, netip.Addr) bool) bool {
	return onHomeNetwork(a) || encrypts != nil && encrypts(ctx, a.Unmap())
}

func onHomeNetwork(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() && !tailnetV6.Contains(a) || a.IsLinkLocalUnicast()
}

var tlsClient = &http.Client{
	Transport: &http.Transport{Proxy: nil, DialContext: notSentDial((&net.Dialer{Timeout: 10 * time.Second}).DialContext), TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: longPoll + 10*time.Second, IdleConnTimeout: 90 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (n *Node) clientFor(address string) *http.Client {
	if wirecase.HasScheme(address, "http") {
		return n.plain
	}
	return tlsClient
}

func (n *Node) plainAllowed(ctx context.Context, a netip.Addr) bool {
	n.mu.Lock()
	f := n.encrypts
	n.mu.Unlock()
	return PlainAllowed(ctx, a, f)
}

func (n *Node) call(ctx context.Context, method, u, token string, in, out any) error {
	return callWith(ctx, n.clientFor(u), method, u, token, in, out)
}

func callWith(ctx context.Context, client *http.Client, method, u, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, longPoll+15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrMoveUnsafe) {
			return ErrMoveUnsafe
		}
		if errors.Is(err, errPlainRefused) {
			return &HomeError{Code: "invalid_request", Message: errPlainRefused.Error(), Cause: errPlainRefused}
		}
		return &unreachableError{cause: err}
	}
	defer resp.Body.Close()
	b, err := bounded.ReadAll(resp.Body, maxMessage)
	if errors.Is(err, bounded.ErrTooLarge) {
		return &HomeError{Code: "unexpected", Message: fmt.Sprintf("%s answered with more than %d bytes, which no pluxy home sends", u, maxMessage)}
	}
	if err != nil {
		return &unreachableError{cause: err}
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if json.Unmarshal(b, &e) != nil || e.Error.Code == "" {
			return &HomeError{Code: "unexpected", Status: resp.StatusCode, Message: fmt.Sprintf("%s did not answer as a pluxy home: HTTP %d", u, resp.StatusCode)}
		}
		code := e.Error.Code
		if !wordy(code, maxName) {
			code = "unexpected"
		}
		return &HomeError{Code: code, Status: resp.StatusCode, Shaped: true, Message: "your home says: " + cleanTo(e.Error.Message, maxReason)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return &HomeError{Code: "unexpected", Message: fmt.Sprintf("%s did not answer as a pluxy home: %v", u, err)}
	}
	return nil
}
