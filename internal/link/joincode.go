package link

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	joinPath = Prefix + "join"
	joinWhat = "join codes"

	codeVersion   = 1
	codeHalf      = 16
	codeAddresses = 8
	codeKept      = 30 * 24 * time.Hour
	maxCodes      = 100

	codeUsed    = "used"
	codeExpired = "expired"
	codeRevoked = "revoked"

	// https://www.rfc-editor.org/rfc/rfc1035#section-2.3.4: a DNS label has at most 63 characters,
	// so an older pluxy, which takes a join code for a host name, never asks a name server for it.
	codeShortest = 48

	longestName = 253
)

var (
	ErrTooManyCodes = fmt.Errorf("this pluxy has %d join codes already: revoke one first, or wait until one runs out", maxCodes)
	errBadCode      = &HomeError{Code: "invalid_request", Message: "that is not a whole join code: copy all of it, from " + management.JoinCodePrefix + " on"}
	errNewerCode    = &HomeError{Code: "invalid_request", Message: "a newer pluxy made that join code: update this one, or link with your home's address"}
	errCodeAddress  = &HomeError{Code: "invalid_request", Message: "a join code cannot hold an address of this pluxy, as no other computer could use it: give the address other computers reach it at, as http://host:port or https://host"}
	errDeviceOnline = errors.New("a device with this computer's core id is linked and online: a copied pluxy folder gives two computers one core id, so start this one with its own")

	hostLabel = regexp.MustCompile(`^[\pL\p{Nd}_](?:[\pL\pM\p{Nd}_-]{0,61}[\pL\pM\p{Nd}_])?$`)
	onlyDigit = regexp.MustCompile(`^[0-9]+$`)
)

type joinCode struct {
	home      string
	secret    string
	addresses []string
}

func IsJoinCode(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), management.JoinCodePrefix)
}

func (c joinCode) encode() (string, error) {
	home, err := hex.DecodeString(c.home)
	if err != nil {
		return "", err
	}
	secret, err := base64.RawURLEncoding.DecodeString(c.secret)
	if err != nil {
		return "", err
	}
	var short []string
	for _, a := range c.addresses {
		short = append(short, shortAddress(a))
	}
	return management.JoinCodePrefix + base64.RawURLEncoding.EncodeToString(packCode(home, secret, short)), nil
}

func shortAddress(address string) string {
	if host, ok := wirecase.CutScheme(address, "http"); ok {
		return strings.TrimSuffix(host, fmt.Sprintf(":%d", DefaultPort))
	}
	return address
}

func packCode(home, secret []byte, short []string) []byte {
	b := slices.Concat([]byte{codeVersion}, home, secret, []byte(strings.Join(short, " ")))
	if n := codeShortest - len(b); n > 0 {
		b = append(b, bytes.Repeat([]byte(" "), n)...)
	}
	return b
}

func parseJoinCode(s string) (joinCode, error) {
	payload := strings.TrimPrefix(strings.Join(strings.Fields(s), ""), management.JoinCodePrefix)
	c, err := readPayload(payload)
	if err == nil && startsAgain(payload) {
		return joinCode{}, errBadCode
	}
	return c, err
}

func startsAgain(payload string) bool {
	for i := range min(base64.RawURLEncoding.EncodedLen(codeHead), len(payload)) {
		part, rest := payload[:i], payload[i:]
		again, prefixed := strings.CutPrefix(rest, management.JoinCodePrefix)
		if !prefixed && (part == "" || !strings.HasPrefix(rest, part)) {
			continue
		}
		if _, err := readPayload(again); err == nil {
			return true
		}
	}
	return false
}

func readPayload(payload string) (joinCode, error) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(payload)
	switch {
	case err != nil || len(b) < codeShortest:
		return joinCode{}, errBadCode
	case b[0] != codeVersion:
		return joinCode{}, errNewerCode
	}
	home, secret := b[1:1+codeHalf], b[1+codeHalf:1+2*codeHalf]
	short := strings.Fields(string(b[1+2*codeHalf:]))
	if len(short) > codeAddresses || !bytes.Equal(b, packCode(home, secret, short)) {
		return joinCode{}, errBadCode
	}
	c := joinCode{home: hex.EncodeToString(home), secret: base64.RawURLEncoding.EncodeToString(secret)}
	for _, a := range short {
		if withoutZone, ok := cutZone(a); ok {
			if _, ok := codeAddress(withoutZone); !ok {
				return joinCode{}, errBadCode
			}
			continue
		}
		address, ok := codeAddress(a)
		if !ok {
			return joinCode{}, errBadCode
		}
		c.addresses = append(c.addresses, address)
	}
	if len(c.addresses) == 0 {
		return joinCode{}, errBadCode
	}
	return c, nil
}

func cutZone(short string) (string, bool) {
	before, after, zoned := strings.Cut(short, "%")
	zone, rest, closed := strings.Cut(after, "]")
	return before + "]" + rest, zoned && closed && hostLabel.MatchString(zone)
}

func codeAddress(short string) (string, bool) {
	address, err := NormalizeAddress(short)
	if err != nil || shortAddress(address) != short {
		return "", false
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return "", false
		}
	}
	return address, isHost(u.Hostname())
}

func isHost(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	labels := strings.Split(strings.TrimSuffix(host, "."), ".")
	return len(host) <= longestName && !onlyDigit.MatchString(labels[len(labels)-1]) &&
		!slices.ContainsFunc(labels, func(label string) bool { return !hostLabel.MatchString(label) })
}

type storedCode struct {
	ID        string    `json:"id"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Computers int       `json:"computers"`
	Joined    int       `json:"joined,omitempty"`
	Ended     string    `json:"ended,omitempty"`
	LimitedTo *[]string `json:"limited_to,omitempty"`
}

func (c storedCode) good() bool { return c.Ended == "" }

func (c storedCode) view() management.JoinCode {
	return management.JoinCode{ID: c.ID, CreatedAt: c.CreatedAt, ExpiresAt: c.ExpiresAt, Computers: c.Computers, Joined: c.Joined, LimitedTo: c.LimitedTo}
}

type codeEndedError struct{ why string }

func (e *codeEndedError) Error() string {
	why := map[string]string{codeUsed: "linked every computer it was made for", codeExpired: "ran out", codeRevoked: "was revoked"}[e.why]
	return "this join code " + why + ": make another on your home with pluxy device add"
}

func (h *Home) goodCodes() []management.JoinCode {
	h.expireCodes()
	out := []management.JoinCode{}
	for _, c := range h.devices.codes {
		if c.good() {
			out = append(out, c.view())
		}
	}
	return out
}

func (h *Home) expireCodes() {
	now := h.now()
	if !slices.ContainsFunc(h.devices.codes, func(c storedCode) bool { return c.good() && !now.Before(c.ExpiresAt) }) {
		return
	}
	h.endCodes(codeExpired, func(c storedCode) bool { return !now.Before(c.ExpiresAt) })
}

func (h *Home) endCodes(why string, which func(storedCode) bool) (ended int) {
	codes := slices.Clone(h.devices.codes)
	for i, c := range codes {
		if c.good() && which(c) {
			codes[i].Ended = why
			ended++
		}
	}
	if ended == 0 {
		return 0
	}
	if err := h.devices.keep(devicesFile{Devices: h.devices.list, OpenUntil: h.devices.openUntil, Codes: codes}); err != nil {
		h.devices.codes = codes
		log.Printf("error: that join codes ended is not kept for a restart: %v", err)
	}
	h.changed()
	return ended
}

func (h *Home) NewCode(computers int, lasts time.Duration, addresses []string, accounts *[]string) (management.JoinCodeReply, error) {
	switch {
	case computers < 0 || computers > management.JoinCodeMostComputers:
		return management.JoinCodeReply{}, &HomeError{Code: "invalid_request", Message: fmt.Sprintf("a join code links 1 to %d computers", management.JoinCodeMostComputers)}
	case lasts < 0 || lasts > management.JoinCodeLongest:
		return management.JoinCodeReply{}, &HomeError{Code: "invalid_request", Message: fmt.Sprintf("a join code lasts at most %d days", int(management.JoinCodeLongest/(24*time.Hour)))}
	}
	computers = cmp.Or(computers, 1)
	if lasts == 0 {
		lasts = defaultOpen
		if computers > 1 {
			lasts = maxOpen
		}
	}
	if h.devices.broken != nil {
		return management.JoinCodeReply{}, h.devices.broken
	}
	if err := h.NodeBlocker(); err != nil {
		return management.JoinCodeReply{}, err
	}
	secret := randomText(codeHalf)
	code := joinCode{home: h.self.CoreID, secret: secret, addresses: addresses[:min(len(addresses), codeAddresses)]}
	text, err := code.encode()
	if err != nil {
		return management.JoinCodeReply{}, err
	}
	if _, err := parseJoinCode(text); err != nil {
		return management.JoinCodeReply{}, errCodeAddress
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expireCodes()
	now := h.stamp()
	codes := slices.DeleteFunc(slices.Clone(h.devices.codes), func(c storedCode) bool { return !c.good() && now.Sub(c.ExpiresAt) > codeKept })
	if len(codes) >= maxCodes {
		oldest := slices.IndexFunc(codes, func(c storedCode) bool { return !c.good() })
		if oldest < 0 {
			return management.JoinCodeReply{}, ErrTooManyCodes
		}
		codes = slices.Delete(codes, oldest, oldest+1)
	}
	c := storedCode{ID: h.codeID(), SHA256: hashOf(secret), CreatedAt: now, ExpiresAt: now.Add(lasts), Computers: computers, LimitedTo: accounts}
	if err := h.devices.keep(devicesFile{Devices: h.devices.list, OpenUntil: h.devices.openUntil, Codes: append(codes, c)}); err != nil {
		return management.JoinCodeReply{}, err
	}
	h.schedule()
	h.changed()
	log.Printf("link: made join code %s, for %d computers until %s", c.ID, c.Computers, c.ExpiresAt.Local().Format(time.DateTime))
	return management.JoinCodeReply{Code: c.view(), Join: text}, nil
}

func (h *Home) codeID() string {
	for {
		b := make([]byte, 4)
		_, _ = rand.Read(b)
		id := hex.EncodeToString(b)
		if !slices.ContainsFunc(h.devices.codes, func(c storedCode) bool { return c.ID == id }) {
			return id
		}
	}
}

func (h *Home) RevokeCode(id string) error {
	if h.devices.broken != nil {
		return h.devices.broken
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expireCodes()
	if h.endCodes(codeRevoked, func(c storedCode) bool { return c.ID == id }) == 0 {
		return ErrNotFound
	}
	log.Printf("link: join code %s was revoked", id)
	return nil
}

func (h *Home) codeFor(secret string) (storedCode, bool) {
	sum := hashOf(secret)
	i := slices.IndexFunc(h.devices.codes, func(c storedCode) bool { return c.SHA256 == sum })
	if i < 0 {
		return storedCode{}, false
	}
	return h.devices.codes[i], true
}

func (h *Home) join(secret string, b askBody, address string) (answer, error) {
	if err := h.NodeBlocker(); err != nil {
		return answer{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expireCodes()
	code, ok := h.codeFor(secret)
	if !ok {
		return answer{}, ErrNotFound
	}
	var was *storedDevice
	if i := h.devices.index(b.CoreID); i >= 0 {
		was = &h.devices.list[i]
	}
	neverConnected, instead := was != nil && was.Code == code.ID && was.LastSeen == nil, ""
	switch {
	case !code.good() && !(neverConnected && code.Ended == codeUsed && h.now().Before(code.ExpiresAt)):
		return answer{}, &codeEndedError{code.Ended}
	case h.conns[b.CoreID] != nil:
		return answer{}, errDeviceOnline
	}
	if !neverConnected {
		code.Joined++
		if was != nil {
			instead = ", in place of " + was.Name
		}
	}
	if code.Joined >= code.Computers {
		code.Ended = codeUsed
	}
	token := "pxd_" + randomText(32)
	d := storedDevice{ID: b.CoreID, Name: b.Name, OS: b.OS, Version: b.Version, TokenSHA256: hashOf(token), Code: code.ID, LinkedAt: h.stamp(), Address: address}
	d.Name, d.Renamed = h.nameFor(d.ID, d.Name)
	d.LimitedTo = h.devices.limitOf(d.ID)
	if was != nil {
		d.ClientKeyIDs = was.ClientKeyIDs
	}
	if joinedBefore := was != nil && was.Code == code.ID; code.LimitedTo != nil {
		if joinedBefore {
			d.LimitedTo = inBoth(d.LimitedTo, *code.LimitedTo)
		} else {
			d.LimitedTo = code.LimitedTo
		}
	}
	codes := slices.Clone(h.devices.codes)
	codes[slices.IndexFunc(codes, func(c storedCode) bool { return c.ID == code.ID })] = code
	if err := h.saveDevices(devicesFile{Devices: append(h.devices.without(d.ID), d), OpenUntil: h.devices.openUntil, Codes: codes}); err != nil {
		return answer{}, err
	}
	delete(h.statuses, d.ID)
	h.changed()
	log.Printf("link: %s (%s) linked from %s with join code %s, which linked %d of %d computers%s", d.Name, d.ID, address, code.ID, code.Joined, code.Computers, instead)
	return answer{State: answerApproved, Token: token, CoreID: h.self.CoreID, Name: h.self.Name}, nil
}

func (h *Home) serveJoin(w http.ResponseWriter, r *http.Request, gate Gate) {
	secret, ok := gate.CheckToken(w, r, joinWhat, func(secret string) bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		_, ok := h.codeFor(secret)
		return ok
	})
	if !ok {
		return
	}
	b, ok := h.askOf(w, r)
	if !ok {
		return
	}
	a, err := h.join(secret, b, server.ClientIP(r).String())
	switch ended := (*codeEndedError)(nil); {
	case errors.As(err, &ended):
		respond.Error(w, http.StatusForbidden, "code_ended", err.Error())
	case errors.Is(err, ErrNotFound):
		respond.Error(w, http.StatusUnauthorized, "unauthorized", "invalid join code")
	case errors.Is(err, errDeviceOnline), errors.Is(err, ErrIsNode):
		respond.Error(w, http.StatusConflict, "conflict", err.Error())
	case err != nil:
		log.Printf("error: %v", err)
		respond.Error(w, http.StatusInternalServerError, "internal", "your home could not save its devices file")
	default:
		respond.JSON(w, http.StatusOK, a)
	}
}

func (n *Node) join(ctx context.Context, text, name, revision string) (_ management.LinkStatus, err error) {
	code, err := parseJoinCode(text)
	if err != nil {
		return management.LinkStatus{}, err
	}
	n.mu.Lock()
	l, a := n.link, &attempt{name: name, switchRevision: revision}
	sameHome := l != nil && l.HomeID == code.home
	switch {
	case revision != "" && (revision != n.switchRevisionLocked() || n.takingOver):
		n.mu.Unlock()
		return management.LinkStatus{}, ErrLinkChanged
	case revision != "" && (sameHome || code.home == n.self.CoreID):
		n.mu.Unlock()
		return management.LinkStatus{}, &HomeError{Code: "conflict", Message: "to switch homes, use a join code made on a different home"}
	case revision == "" && l != nil && !sameHome:
		n.mu.Unlock()
		return management.LinkStatus{}, ErrLinked
	case !sameHome && n.attempt != nil:
		err := n.attempt.refusal()
		n.mu.Unlock()
		return management.LinkStatus{}, err
	case !sameHome:
		n.startAttempt(a, management.LinkAttempt{JoinCode: true})
	}
	online := n.connection == management.ConnectionOnline
	n.mu.Unlock()
	defer func() {
		if err != nil {
			n.failAttempt(ctx, a, err)
		}
	}()
	if sameHome && online {
		return n.Status(), nil
	}
	s := n.search(ctx, code.home, n.waysOf(code))
	defer s.stop()
	for r := s.next(); r != nil; r = s.next() {
		defer r.close()
		if sameHome {
			err := n.give(l, r)
			return n.Status(), err
		}
		if revision != "" {
			n.mu.Lock()
			current := n.switchRevisionLocked()
			n.mu.Unlock()
			if revision != current {
				return management.LinkStatus{}, ErrLinkChanged
			}
		}
		var ans answer
		err := callWith(ctx, r.client, http.MethodPost, r.address+joinPath, code.secret, askBody{CoreID: n.self.CoreID, Name: name, OS: n.self.OS, Version: n.self.Version}, &ans)
		var he *HomeError
		if err != nil && !(errors.As(err, &he) && he.Shaped) {
			s.errs[r.address] = err
			continue
		}
		if err != nil {
			return management.LinkStatus{}, joinError(he)
		}
		a.home = management.LinkHome{CoreID: code.home, Name: clean(ans.Name), Address: r.address}
		return n.approved(a, ans, code.addresses)
	}
	return management.LinkStatus{}, n.diagnosed(code.addresses, s.errs, s.noneReached())
}

func (n *Node) waysOf(code joinCode) []way {
	var https, plain []way
	for _, a := range code.addresses {
		if wirecase.HasScheme(a, "http") {
			plain = append(plain, way{address: a, plain: n.plainAllowed, refused: errPlainRefused})
		} else {
			https = append(https, way{address: a})
		}
	}
	return append(https, plain...)
}

func (s *search) noneReached() error {
	var why []string
	for _, w := range s.ways {
		if reason := joinTrouble(s.errs[w.address]); !slices.Contains(why, reason) {
			why = append(why, reason)
		}
	}
	return &unreachableError{cause: fmt.Errorf("this computer reaches its pluxy at none of the addresses in the join code. Check that pluxy runs there and that this computer is on its network or tailnet, or make another code on it with pluxy device add (%s)", strings.Join(why, "; "))}
}

func joinTrouble(err error) string {
	var (
		another   *anotherPluxyError
		lookup    *net.DNSError
		untrusted *tls.CertificateVerificationError
	)
	switch {
	case errors.Is(err, errPlainRefused):
		return "plain http outside a local network needs a tailnet: use https"
	case errors.As(err, &another):
		return "another pluxy answered"
	case refused(err):
		return "a connection was refused"
	case errors.As(err, &lookup):
		return "a name could not be looked up"
	case errors.As(err, &untrusted):
		return "a certificate is not one this computer trusts"
	case timedOut(err):
		return "no answer came in time"
	}
	return "no pluxy home answered"
}

func timedOut(err error) bool {
	var (
		dial    *net.OpError
		request net.Error
	)
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &dial) && dial.Timeout() || errors.As(err, &request) && request.Timeout()
}

func joinError(err *HomeError) error {
	switch err.Code {
	case "unauthorized":
		return &HomeError{Code: "invalid_request", Status: err.Status, Message: "your home does not know this join code: copy all of it, or make another on your home with pluxy device add"}
	case "not_found":
		return &HomeError{Code: "code_ended", Status: err.Status, Message: "your home takes no join codes now: make another on it with pluxy device add"}
	}
	return err
}
