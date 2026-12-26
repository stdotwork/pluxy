package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func (c *Core) borrow(home string, raws []json.RawMessage, keep []string) {
	if len(raws) > link.MaxLentAccounts {
		log.Printf("error: link: your home sent %d accounts, more than the %d a device takes; none of them were changed", len(raws), link.MaxLentAccounts)
		return
	}
	ahead := c.node.ClockAheadOfHome()
	leases := make([]cred.Record, 0, len(raws))
	for i, raw := range raws {
		r, err := lentRecord(raw)
		if err != nil {
			log.Printf("error: link: your home's account %d is not used: %s", i+1, cleanText(err.Error()))
			continue
		}
		r.Credential.ExpiresAt = expiryHere(r.Credential.ExpiresAt, ahead)
		leases = append(leases, r)
	}
	for _, err := range c.creds.SetLeased(home, leases, keep) {
		log.Printf("error: link: %v", err)
	}
}

func expiryHere(at int64, ahead time.Duration) int64 {
	if at == 0 || ahead < 0 {
		return at
	}
	return at + int64(ahead/time.Second)
}

func lentRecord(raw json.RawMessage) (cred.Record, error) {
	var a lentAccount
	if err := json.Unmarshal(raw, &a); err != nil {
		return cred.Record{}, err
	}
	if !cred.ValidID(a.ID) {
		return cred.Record{}, fmt.Errorf("its ID %q is not a valid account ID", a.ID)
	}
	if a.PublicID != "" && !route.IsPublicID(a.PublicID) {
		return cred.Record{}, fmt.Errorf("account %s: its public ID %q is not one", a.ID, a.PublicID)
	}
	if !host.ValidID(a.Extension) {
		return cred.Record{}, fmt.Errorf("account %s names no valid extension", a.ID)
	}
	for _, label := range []string{a.Label, a.ProviderLabel} {
		if err := server.CheckSignInLabel(label); err != nil {
			return cred.Record{}, fmt.Errorf("account %s: %w", a.ID, err)
		}
	}
	if err := checkIdentity(a.Identity); err != nil {
		return cred.Record{}, fmt.Errorf("account %s: %w", a.ID, err)
	}
	if problem := protocol.LeaseProblem(nil, &a.Credential); problem != "" {
		return cred.Record{}, fmt.Errorf("account %s: its lease %s", a.ID, problem)
	}
	a.Account.ID, a.Account.Credential = a.ID, nil
	return cred.Record{ID: a.ID, PublicID: a.PublicID, Extension: a.Extension, Label: a.Label, Named: a.Named, ProviderLabel: a.ProviderLabel,
		Identity: a.Identity, Account: a.Account, Credential: a.Credential}, nil
}

func checkIdentity(id map[string]string) error {
	if len(id) > protocol.MaxIdentityFields {
		return fmt.Errorf("its identity has more than %d fields", protocol.MaxIdentityFields)
	}
	for k, v := range id {
		if k == "" || len(k) > protocol.MaxIdentityKey || v == "" || len(v) > protocol.MaxIdentityValue {
			return errors.New("its identity has an empty or overlong field")
		}
	}
	return nil
}

func cleanText(s string) string {
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

func (c *Core) wakeForLeases(now time.Time) {
	var next time.Time
	for _, r := range c.creds.Records() {
		if _, at := c.creds.WaitingForHome(r, now); at.After(now) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	c.leaseWakeMu.Lock()
	defer c.leaseWakeMu.Unlock()
	if c.leaseWake != nil {
		c.leaseWake.Stop()
	}
	if next.IsZero() || c.bgCtx.Err() != nil {
		return
	}
	c.leaseWake = time.AfterFunc(time.Until(next)+10*time.Millisecond, func() {
		if c.bgCtx.Err() == nil {
			c.accountsChanged()
		}
	})
}
