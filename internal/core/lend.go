package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var (
	relendLead  = 15 * time.Minute
	relendRetry = time.Minute
	askedEvery  = 30 * time.Second
)

type lentAccount struct {
	Origin        string              `json:"origin,omitempty"`
	Rotations     uint64              `json:"rotations,omitempty"`
	ID            string              `json:"id"`
	PublicID      string              `json:"public_id,omitempty"`
	Extension     string              `json:"extension"`
	Label         string              `json:"label,omitempty"`
	Named         bool                `json:"named,omitempty"`
	ProviderLabel string              `json:"provider_label,omitempty"`
	Identity      map[string]string   `json:"identity,omitempty"`
	Account       route.Account       `json:"account"`
	Credential    protocol.Credential `json:"credential"`
	IssuedAgo     *int64              `json:"issued_ago,omitempty"`
	FromFile      bool                `json:"from_file,omitempty"`
}

type loan struct {
	version uint64
	expires int64
	raw     json.RawMessage
	public  string
	key     *link.LentKey
}

type accessRule struct{ onlyFor, notFor []string }

func ruleOf(a route.Account) accessRule { return accessRule{a.OnlyFor, a.NotFor} }

func (r accessRule) same(o accessRule) bool {
	return slices.Equal(r.onlyFor, o.onlyFor) && slices.Equal(r.notFor, o.notFor)
}

func (n loan) withRule(r accessRule) (loan, error) {
	var a lentAccount
	if err := json.Unmarshal(n.raw, &a); err != nil {
		return n, err
	}
	a.Account.OnlyFor, a.Account.NotFor = r.onlyFor, r.notFor
	raw, err := json.Marshal(a)
	n.raw = raw
	return n, err
}

type lender struct {
	c    *Core
	wake chan struct{}

	loans    map[string]loan
	rules    map[string]accessRule
	notLent  map[string]string
	failing  map[string]string
	retry    map[string]time.Time
	renewing map[string]bool
	sent     []json.RawMessage
	kept     []string
	keys     []link.LentKey

	mu      sync.Mutex
	view    []management.LentAccount
	lent    map[string]string
	asked   map[string]time.Time
	pending map[string]bool
	renewed map[string]bool
	ready   chan struct{}
}

func newLender(c *Core) *lender {
	return &lender{c: c, wake: make(chan struct{}, 1), view: []management.LentAccount{}, lent: map[string]string{}, loans: map[string]loan{}, rules: map[string]accessRule{}, notLent: map[string]string{}, failing: map[string]string{}, retry: map[string]time.Time{}, renewing: map[string]bool{}, asked: map[string]time.Time{}, pending: map[string]bool{}, renewed: map[string]bool{}, ready: make(chan struct{})}
}

func (l *lender) awaitFirstPass(most time.Duration) bool {
	t := time.NewTimer(most)
	defer t.Stop()
	select {
	case <-l.ready:
		return true
	case <-t.C:
		return false
	}
}

func (l *lender) poke() {
	if l == nil {
		return
	}
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (l *lender) ask(device, id string) {
	now := time.Now()
	l.mu.Lock()
	if !slices.ContainsFunc(l.view, func(a management.LentAccount) bool { return a.ID == id && a.Lent }) {
		l.mu.Unlock()
		return
	}
	for other, at := range l.asked {
		if now.Sub(at) >= askedEvery {
			delete(l.asked, other)
		}
	}
	if _, recent := l.asked[id]; recent {
		l.mu.Unlock()
		return
	}
	l.asked[id] = now
	l.pending[id] = true
	l.mu.Unlock()
	log.Printf("link: device %s says the provider refused its lease of account %s; renewing it", device, id)
	l.poke()
}

func (l *lender) takeAsked() map[string]bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.pending
	l.pending = map[string]bool{}
	return out
}

func (l *lender) renew(ctx context.Context, rec cred.Record) {
	l.renewing[rec.ID] = true
	l.c.bgWG.Go(func() {
		renewed := l.c.creds.Rejected(ctx, rec.ID, rec.Version)
		l.mu.Lock()
		l.renewed[rec.ID] = renewed
		l.mu.Unlock()
		l.poke()
	})
}

func (l *lender) takeRenewed() {
	l.mu.Lock()
	ended := l.renewed
	l.renewed = map[string]bool{}
	l.mu.Unlock()
	for id, renewed := range ended {
		delete(l.renewing, id)
		if !renewed {
			delete(l.loans, id)
			delete(l.retry, id)
		}
	}
}

func (l *lender) run(ctx context.Context) {
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	for {
		wait := l.pass(ctx)
		t.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-l.wake:
		case <-t.C:
		}
		if !t.Stop() {
			select {
			case <-t.C:
			default:
			}
		}
	}
}

func (l *lender) pass(ctx context.Context) time.Duration {
	l.c.shareKeys(l.c.Config())
	l.c.shareSettings()
	creds := l.c.creds
	now := time.Now()
	next := now.Add(time.Hour)
	defer l.publish()
	l.takeRenewed()
	if !creds.Sharing() {
		clear(l.loans)
		clear(l.notLent)
		clear(l.failing)
		clear(l.retry)
		l.takeAsked()
		return time.Hour
	}
	seen := map[string]bool{}
	asked := l.takeAsked()
	for _, rec := range creds.Records() {
		if rec.Home != "" || rec.Disabled {
			continue
		}
		seen[rec.ID] = true
		if !rec.Usable() {
			l.refuse(rec, "it needs a new sign-in here")
			continue
		}
		if !creds.Shared(rec) {
			switch l.c.providerState(rec.Extension) {
			case providerDown:
				delete(l.loans, rec.ID)
				delete(l.notLent, rec.ID)
				l.failing[rec.ID] = fmt.Sprintf("its provider (%s) could not start here", rec.Extension)
				l.retry[rec.ID] = now.Add(relendRetry)
				next = earliest(next, l.retry[rec.ID])
			case providerOff:
				l.refuse(rec, fmt.Sprintf("its provider (%s) is turned off or not installed here", rec.Extension))
			default:
				l.refuse(rec, fmt.Sprintf("its provider (%s) cannot lend accounts", rec.Extension))
			}
			continue
		}
		cur, has := l.loans[rec.ID]
		if has && asked[rec.ID] && !l.renewing[rec.ID] {
			l.renew(ctx, rec)
		}
		if has && cur.version == rec.Version && !l.due(cur, now) {
			next = earliest(next, relendAt(cur))
			continue
		}
		if at := l.retry[rec.ID]; at.After(now) && (!has || cur.version == rec.Version) {
			next = earliest(next, at)
			continue
		}
		lease, e := l.lease(ctx, rec)
		switch {
		case e != nil && e.Code == llm.CodeUnsupported:
			l.refuse(rec, e.Message)
			continue
		case e != nil:
			log.Printf("link: account %s: your home could not make a lease for its devices: %s", route.LogName(rec.ID, rec.Name()), e.Message)
			delete(l.notLent, rec.ID)
			l.failing[rec.ID] = e.Message
			l.retry[rec.ID] = now.Add(relendRetry)
			next = earliest(next, l.retry[rec.ID])
			if rule := ruleOf(rec.Account); has && !rule.same(l.rules[rec.ID]) {
				if held, err := cur.withRule(rule); err == nil {
					l.loans[rec.ID], l.rules[rec.ID] = held, rule
				} else {
					delete(l.loans, rec.ID)
				}
			}
			continue
		}
		acct := rec.Account
		acct.ID, acct.Credential = rec.ID, nil
		public := l.c.state.PublicID(rec.ID)
		raw, err := json.Marshal(lentAccount{ID: rec.ID, PublicID: public, Extension: rec.Extension, Label: rec.Label, Named: rec.Named, ProviderLabel: rec.ProviderLabel,
			Identity: rec.Identity, Account: acct, Credential: *lease})
		if err != nil {
			l.refuse(rec, err.Error())
			continue
		}
		delete(l.notLent, rec.ID)
		delete(l.failing, rec.ID)
		got := loan{version: rec.Version, expires: lease.ExpiresAt, raw: raw, public: public}
		if link.LongLived(lease.Kind, lease.ExpiresAt, now) {
			got.key = &link.LentKey{ID: rec.ID, Extension: rec.Extension, Name: rec.Name(), Kind: lease.Kind, ExpiresAt: lease.ExpiresAt, Print: link.Fingerprint(*lease)}
		}
		l.loans[rec.ID], l.rules[rec.ID] = got, ruleOf(rec.Account)
		delete(l.retry, rec.ID)
		if l.due(got, now) {
			l.retry[rec.ID] = now.Add(relendRetry)
		}
		next = earliest(next, relendAt(got))
	}
	for id := range l.loans {
		if !seen[id] {
			delete(l.loans, id)
		}
	}
	maps.DeleteFunc(l.rules, func(id string, _ accessRule) bool { return !seen[id] })
	for id := range l.notLent {
		if !seen[id] {
			delete(l.notLent, id)
		}
	}
	for id := range l.failing {
		if !seen[id] {
			delete(l.failing, id)
		}
	}
	for id := range l.retry {
		if !seen[id] {
			delete(l.retry, id)
		}
	}
	return max(next.Sub(now), time.Second)
}

func (l *lender) due(c loan, now time.Time) bool {
	return c.expires != 0 && !now.Before(time.Unix(c.expires, 0).Add(-relendLead))
}

func relendAt(c loan) time.Time {
	if c.expires == 0 {
		return time.Now().Add(time.Hour)
	}
	return time.Unix(c.expires, 0).Add(-relendLead)
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func (l *lender) refuse(rec cred.Record, why string) {
	delete(l.loans, rec.ID)
	delete(l.failing, rec.ID)
	if l.notLent[rec.ID] != why {
		log.Printf("link: account %s is not lent to devices: %s", route.LogName(rec.ID, rec.Name()), why)
	}
	l.notLent[rec.ID] = why
}

func (l *lender) lease(ctx context.Context, rec cred.Record) (*protocol.Credential, *llm.Error) {
	g, release := l.c.lease(rec.Extension)
	if g == nil {
		return nil, unavailableEvent(rec.Extension).Error
	}
	defer release()
	c := rec.Credential
	a := rec.Account
	return g.Lease(ctx, protocol.Account{ID: rec.ID, Settings: a.Settings, Credential: &c, ProxyURL: a.ProxyURL, Headers: a.Headers, Timeouts: a.Timeouts})
}

func (l *lender) ruled() []string {
	out := []string{}
	for _, r := range l.c.creds.Records() {
		if r.Home == "" && len(r.Account.OnlyFor)+len(r.Account.NotFor) > 0 {
			out = append(out, r.ID)
		}
	}
	slices.Sort(out)
	return out
}

func (l *lender) publish() {
	view := []management.LentAccount{}
	out := make([]json.RawMessage, 0, len(l.loans))
	keys := []link.LentKey{}
	publics := l.lentPublicIDs()
	size := 0
	for id := range l.failing {
		size += len(id) + 3
	}
	for _, id := range slices.Sorted(maps.Keys(l.loans)) {
		raw := l.loans[id].raw
		if size += len(raw) + 1; size > link.MaxLent || len(out) >= link.MaxLentAccounts {
			view = append(view, management.LentAccount{ID: id, Why: "your home lends more accounts than one message to a device holds"})
			continue
		}
		out = append(out, raw)
		if p := l.loans[id].public; p != "" {
			publics[p] = id
		}
		if k := l.loans[id].key; k != nil {
			keys = append(keys, *k)
		}
		view = append(view, management.LentAccount{ID: id, Lent: true})
	}
	for _, id := range slices.Sorted(maps.Keys(l.notLent)) {
		view = append(view, management.LentAccount{ID: id, Why: l.notLent[id]})
	}
	kept := []string{}
	for _, id := range slices.Sorted(maps.Keys(l.failing)) {
		if _, lent := l.loans[id]; !lent {
			if l.knowsRule(id) {
				kept = append(kept, id)
			}
			publics[l.c.state.PublicID(id)] = id
			view = append(view, management.LentAccount{ID: id, Why: "your home could not make a lease of it yet: " + l.failing[id]})
		}
	}
	slices.SortStableFunc(view, func(a, b management.LentAccount) int { return strings.Compare(a.ID, b.ID) })
	l.mu.Lock()
	viewChanged := !slices.Equal(l.view, view)
	l.view = view
	l.lent = publics
	select {
	case <-l.ready:
	default:
		close(l.ready)
	}
	l.mu.Unlock()
	if viewChanged {
		l.c.publishLinkChange(management.EventDevicesChanged)
	}
	l.c.home.Ruled(l.ruled())
	same := func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }
	if l.sent != nil && slices.EqualFunc(out, l.sent, same) && slices.Equal(kept, l.kept) && slices.Equal(keys, l.keys) {
		return
	}
	l.mu.Lock()
	l.sent, l.kept, l.keys = out, kept, keys
	l.mu.Unlock()
	l.c.home.Lend(out, kept, keys)
}

func (l *lender) knowsRule(id string) bool {
	lent, known := l.rules[id]
	rec, ok := l.c.creds.Record(id)
	return !known || !ok || lent.same(ruleOf(rec.Account))
}

func (l *lender) accounts() []management.LentAccount {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.view)
}

func (l *lender) lentPublicIDs() map[string]string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return maps.Clone(l.lent)
}

const (
	providerRunning = iota
	providerDown
	providerOff
)

func (c *Core) providerState(id string) int {
	s := c.cur.Load()
	switch {
	case s == nil || c.opts.SafeMode || s.failed[id] != "":
		return providerDown
	case s.exts[id] == nil:
		return providerOff
	}
	return providerRunning
}
