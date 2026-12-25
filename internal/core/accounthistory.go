package core

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

var errChangedSinceRead = errors.New("changed since it was read (If-Match names another version); read it again")

func (c *Core) accountChanged(m *server.Management, r *http.Request, before, after cred.Record) {
	c.keepAccountChange(m, before, after, clientOf(r), "")
}

func (c *Core) keepTurnOn(m *server.Management, before, after cred.Record) {
	c.keepAccountChange(m, before, after, "core", "turned on again at the time it was turned off until")
}

func (c *Core) keepAccountChange(m *server.Management, before, after cred.Record, by, why string) {
	was, err := m.KeptRecord(before)
	if err == nil {
		var now []byte
		if now, err = m.KeptRecord(after); err == nil {
			names := changedNames(was, now)
			c.history.recordChange(management.HistoryAccount, after.ID, was, now, by, cmp.Or(why, namesWhy(names)), names)
			return
		}
	}
	log.Printf("config history: account %s: this change is not kept: %v", route.LogName(after.ID, after.Name()), err)
}

func changedNames(was, now []byte) []string {
	var a, b map[string]json.RawMessage
	if json.Unmarshal(was, &a) != nil || json.Unmarshal(now, &b) != nil {
		return nil
	}
	var names []string
	for _, k := range slices.Sorted(maps.Keys(b)) {
		if !bytes.Equal(a[k], b[k]) {
			names = append(names, k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(a)) {
		if _, ok := b[k]; !ok {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	return names
}

func (c *Core) restoreAccount(m *server.Management, r *http.Request, f historyFile) (management.ConfigRestored, error) {
	out := management.ConfigRestored{Restored: f.ID, Kind: management.HistoryAccount, Account: f.Account}
	var kept server.AccountSettings
	if err := json.Unmarshal([]byte(f.Content), &kept); err != nil || kept.Account != f.Account {
		return out, &editError{http.StatusInternalServerError, "internal", fmt.Sprintf("revision %d cannot be read", f.ID)}
	}
	tags, checked := ifMatch(r.Header)
	var check func(server.AccountSettings) error
	if checked {
		check = func(now server.AccountSettings) error {
			b, err := json.Marshal(now)
			if err != nil {
				return err
			}
			if !slices.Contains(tags, fileHash(b)) {
				return fmt.Errorf("account %q's settings %w", f.Account, errChangedSinceRead)
			}
			return nil
		}
	}
	before, after, notes, err := m.RestoreAccountSettings(kept, check)
	out.Notes = notes
	var refused *server.NotPutBack
	switch {
	case errors.Is(err, errChangedSinceRead):
		return out, &editError{http.StatusPreconditionFailed, "conflict", err.Error()}
	case errors.As(err, &refused):
		return out, &editError{http.StatusConflict, "conflict", refused.Reason}
	case errors.Is(err, cred.ErrInvalid), errors.Is(err, cred.ErrConflict), errors.Is(err, cred.ErrNotFound):
		return out, &editError{http.StatusConflict, "conflict", fmt.Sprintf("account %q's settings were not put back: %v", f.Account, err)}
	case err != nil:
		return out, err
	}
	if before.Disabled && !after.Disabled && c.state != nil {
		c.state.Unban(after.ID)
	}
	was, err := m.KeptRecord(before)
	if err != nil {
		return out, err
	}
	now, err := m.KeptRecord(after)
	if err != nil {
		return out, err
	}
	out.Changed = !bytes.Equal(was, now)
	if out.Changed {
		names := changedNames(was, now)
		c.history.recordChange(management.HistoryAccount, f.Account, was, now, clientOf(r), fmt.Sprintf("restored revision %d", f.ID), names)
	}
	return out, nil
}

func indentedJSON(s string) string {
	var out bytes.Buffer
	if json.Indent(&out, []byte(s), "", "  ") != nil {
		return s
	}
	out.WriteByte('\n')
	return out.String()
}

func (c *Core) historyGone(m *server.Management, f historyFile) bool {
	if f.kind() != management.HistoryAccount {
		return false
	}
	var kept server.AccountSettings
	return json.Unmarshal([]byte(f.Content), &kept) != nil || m.AccountGone(kept)
}
