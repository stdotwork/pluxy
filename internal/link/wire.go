package link

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/management"
)

const (
	DefaultPort     = 7589
	Prefix          = "/v0/link/"
	WellKnown       = "/.well-known/pluxy"
	requestsPath    = Prefix + "requests"
	connectPath     = Prefix + "connect"
	devicePath      = Prefix + "device"
	pingEvery       = 30 * time.Second
	downAfter       = 90 * time.Second
	pongWithin      = 3 * time.Second
	pingAnswered    = 15 * time.Second
	reconnectWithin = 30 * time.Second
	homeMissedFor   = time.Minute
	clocksAgree     = time.Minute
	nudgeEvery      = 5 * time.Second
	settleFor       = 10 * time.Second
	requestFor      = 10 * time.Minute
	defaultOpen     = 10 * time.Minute
	maxOpen         = time.Hour
	longPoll        = 25 * time.Second
	pollAtLeast     = time.Second
	helloWithin     = 10 * time.Second
	sendWithin      = 10 * time.Second
	stopWithin      = 500 * time.Millisecond
	maxPending      = 16
	maxPendingPer   = 4
	maxName         = 64
	maxReason       = 300
	maxBody         = 4 << 10
	maxMessage      = 64 << 10
	maxLeases       = 4 << 20
	maxMissing      = 64
	MaxLent         = maxLeases - 64<<10
	MaxLentAccounts = 1000
)

const (
	msgHello    = "hello"
	msgPing     = "ping"
	msgPong     = "pong"
	msgUnlinked = "unlinked"
	msgLeases   = "leases"
	msgLeaseAsk = "lease.ask"
	msgMissing  = "providers.missing"
	msgInstall  = "providers.install"
	msgStatus   = "status"

	msgAddresses = "addresses"
)

type Self struct {
	CoreID  string
	Name    string
	Version string
	OS      string
}

type message struct {
	Type    string `json:"type"`
	CoreID  string `json:"core_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	OS      string `json:"os,omitempty"`
	Reason  string `json:"reason,omitempty"`

	Tells   []string `json:"tells,omitempty"`
	MovedTo string   `json:"moved_to,omitempty"`
}

type leasesMessage struct {
	Type     string            `json:"type"`
	Accounts []json.RawMessage `json:"accounts"`
	Keep     []string          `json:"keep,omitempty"`
	Now      int64             `json:"now,omitempty"`
}

type leaseAsk struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type missingMessage struct {
	Type       string                       `json:"type"`
	Extensions []string                     `json:"extensions"`
	Providers  []management.MissingProvider `json:"providers"`
}

type addressesMessage struct {
	Type      string                   `json:"type"`
	Addresses []management.HomeAddress `json:"addresses"`
}

func addressesOut(addresses []management.HomeAddress) any {
	return addressesMessage{Type: msgAddresses, Addresses: addresses}
}

type peer struct {
	ws      *websocket.Conn
	writeMu sync.Mutex

	spend           bool
	tellsComputers  bool
	computersQueued bool
}

func (p *peer) send(ctx context.Context, m any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return p.sendLocked(ctx, m)
}

func (p *peer) sendLocked(ctx context.Context, m any) error {
	ctx, cancel := context.WithTimeout(ctx, sendWithin)
	defer cancel()
	return wsjson.Write(ctx, p.ws, m)
}

func waitUntilDone(ctx context.Context, f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

type handler func(ctx context.Context, body json.RawMessage) error

type handlers map[string]handler

func on[T any](f func(context.Context, T) error) handler {
	return func(ctx context.Context, body json.RawMessage) error {
		var m T
		if err := json.Unmarshal(body, &m); err != nil {
			return err
		}
		return f(ctx, m)
	}
}

type frame struct {
	message
	raw json.RawMessage
}

func (f *frame) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &f.message); err != nil {
		return err
	}
	f.raw = append(f.raw[:0], b...)
	return nil
}

func (p *peer) serve(ctx context.Context, hs handlers, heard func()) error {
	for {
		rctx, cancel := context.WithTimeout(ctx, downAfter)
		var f frame
		err := wsjson.Read(rctx, p.ws, &f)
		cancel()
		if err != nil {
			return err
		}
		if heard != nil {
			heard()
		}
		if h := hs[f.Type]; h != nil {
			if err := h(ctx, f.raw); err != nil {
				return err
			}
		}
	}
}

type askBody struct {
	CoreID  string `json:"core_id"`
	Name    string `json:"name"`
	OS      string `json:"os,omitempty"`
	Version string `json:"version,omitempty"`
}

type askReply struct {
	ID        string    `json:"id"`
	Secret    string    `json:"secret"`
	Match     string    `json:"match"`
	ExpiresAt time.Time `json:"expires_at"`
}

const (
	answerPending  = "pending"
	answerApproved = "approved"
	answerDeclined = "declined"
)

type answer struct {
	State  string `json:"state"`
	Token  string `json:"token,omitempty"`
	CoreID string `json:"core_id,omitempty"`
	Name   string `json:"name,omitempty"`
}

func randomText(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func wordy(s string, most int) bool {
	if s == "" || len(s) > most {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func hashOf(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:])
}
