package core

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
)

type keyLimitRequest struct {
	EndsAt   json.RawMessage `json:"ends_at"`
	Accounts json.RawMessage `json:"accounts"`
}

func (q keyLimitRequest) sent() bool { return q.EndsAt != nil || q.Accounts != nil }

func (c *Core) changedLimit(l server.KeyLimit, q keyLimitRequest) (server.KeyLimit, error) {
	if q.EndsAt != nil {
		previous := l.EndsAt
		l.EndsAt = nil
		if err := json.Unmarshal(q.EndsAt, &l.EndsAt); err != nil {
			return l, fmt.Errorf("ends_at must be a time such as %s, or null for a key that does not end", time.Now().Add(24*time.Hour).UTC().Format(time.RFC3339))
		}
		if l.EndsAt != nil {
			at := l.EndsAt.UTC().Truncate(time.Second)
			l.EndsAt = &at
		}
		if l.EndsAt == nil || !l.EndsAt.Equal(time.Unix(0, 0)) {
			l.EndedAt = nil
		} else if previous == nil || !previous.Equal(*l.EndsAt) {
			now := time.Now().UTC().Truncate(time.Second)
			l.EndedAt = &now
			if previous != nil && previous.Before(now) {
				l.EndedAt = previous
			}
		}
	}
	if q.Accounts == nil {
		return l, nil
	}
	l.Accounts = nil
	var names *[]string
	if err := json.Unmarshal(q.Accounts, &names); err != nil {
		return l, fmt.Errorf("accounts must be a list of account IDs, or null for every account")
	}
	if names == nil {
		return l, nil
	}
	if len(*names) == 0 {
		return l, fmt.Errorf("accounts must name at least one account, or be null for every account")
	}
	s, release := c.acquire()
	defer release()
	ids := []string{}
	for _, name := range *names {
		a, ok := c.namedAccount(s, name)
		if !ok {
			return l, fmt.Errorf("accounts names %q, which is not an account of this pluxy", name)
		}
		if !slices.Contains(ids, a.ID) {
			ids = append(ids, a.ID)
		}
	}
	slices.Sort(ids)
	l.Accounts = &ids
	return l, nil
}

func (c *Core) limitKey(d *configdoc.Doc, key string, l server.KeyLimit) error {
	digest := server.KeyDigest(key)
	if err := d.RemoveClientKeyLimitsOf(digest); err != nil {
		return err
	}
	l.HashedKey = digest
	if l.Empty() {
		l.HashedKey = ""
	}
	return setKeyLimit(d, c.keyID(key), l)
}

func setKeyLimit(d *configdoc.Doc, id string, l server.KeyLimit) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return d.SetClientKeyLimit(id, raw)
}

func withLimit(v clientKeyView, l server.KeyLimit, tools []string) clientKeyView {
	v.EndsAt, v.Accounts, v.Tools = l.EndsAt, l.Accounts, tools
	v.Ended = l.EndsAt != nil && !time.Now().Before(*l.EndsAt)
	if v.Ended && l.EndsAt.Equal(time.Unix(0, 0)) {
		v.EndedAt = l.EndedAt
	}
	return v
}

func (c *Core) toolsOfKey(id string) []string {
	if c.setup == nil {
		return nil
	}
	return c.setup.toolsOfKey(id)
}

func (m *setupManager) toolsOfKey(id string) []string {
	if known := m.keyTools.Load(); known != nil {
		return (*known)[id]
	}
	m.recordsMu.Lock()
	defer m.recordsMu.Unlock()
	known := map[string][]string{}
	for _, tool := range connectableTools() {
		if r, err := m.record(tool); err == nil && r != nil && r.KeyID != "" {
			known[r.KeyID] = append(known[r.KeyID], tool)
		}
	}
	m.keyTools.Store(&known)
	return known[id]
}

func (c *Core) checkCallerNames(names []string) error {
	for _, name := range names {
		if connectable(name) {
			continue
		}
		if _, _, known := c.Config().CallerWithKey(name); known {
			continue
		}
		return fmt.Errorf("%q is neither a tool pluxy connects (such as codex) nor the ID of a client key (pluxy key list)", name)
	}
	return nil
}

func (c *Core) callerNamed(name string) (route.Caller, *route.PlanKey, error) {
	tool := ""
	if connectable(name) {
		tool = name
		rec, err := c.setup.record(name)
		if err != nil {
			return route.Caller{}, nil, err
		}
		if rec == nil || rec.KeyID == "" {
			return route.Caller{Tools: []string{name}}, &route.PlanKey{Tool: name}, nil
		}
		name = rec.KeyID
	}
	caller, endsAt, known := c.Config().CallerWithKey(name)
	if !known {
		if tool != "" {
			return route.Caller{Tools: []string{tool}}, &route.PlanKey{Tool: tool}, nil
		}
		return route.Caller{}, nil, &editError{http.StatusNotFound, "not_found", fmt.Sprintf("no client key %q, and no tool pluxy connects has that name", name)}
	}
	return caller, &route.PlanKey{ID: name, Label: c.Config().KeyLabel(name), Tool: tool, EndsAt: endsAt,
		Ended: endsAt != nil && !time.Now().Before(*endsAt)}, nil
}

func (c *Core) forgetKeyAccount(account string) {
	named := func(l server.KeyLimit) bool { return l.Accounts != nil && slices.Contains(*l.Accounts, account) }
	if c.cur.Load() == nil {
		return
	}
	found := false
	for _, l := range c.Config().ClientKeyLimits {
		found = found || named(l)
	}
	if _, linked := c.linkedHome(); !found || linked {
		return
	}
	err := c.WriteConfig("took a removed account out of the keys that named it", c.edit(func(d *configdoc.Doc) error {
		for id, l := range c.Config().ClientKeyLimits {
			if !named(l) {
				continue
			}
			if l.HashedKey != "" {
				if err := d.RemoveClientKeyLimitsOf(l.HashedKey); err != nil {
					return err
				}
			}
			left := slices.DeleteFunc(slices.Clone(*l.Accounts), func(a string) bool { return a == account })
			l.Accounts = &left
			if err := setKeyLimit(d, id, l); err != nil {
				return err
			}
		}
		return nil
	}))
	if err != nil {
		log.Printf("error: account %s was removed, but client keys limited to chosen accounts still name it: %v", account, err)
	}
}
