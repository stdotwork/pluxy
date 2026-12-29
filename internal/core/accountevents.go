package core

import (
	"errors"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const accountTimerSlack = 20 * time.Millisecond

var accountRecheck = time.Minute

type accountSeen struct {
	homeID, publicID                             string
	name, label, provider, state, reason, source string
	until                                        time.Time
	disabled, quotaOnly                          bool
}

func (a accountSeen) shown() accountSeen {
	return accountSeen{name: a.name, label: a.label, state: a.state, reason: a.reason, until: a.until.Round(time.Second), disabled: a.disabled, quotaOnly: a.quotaOnly}
}

type accountViews struct {
	poke    chan struct{}
	last    map[string]accountSeen
	outages map[string]management.Outage
}

func (c *Core) startAccountEvents() {
	m := c.newManagement()
	c.accountViews.last, _ = c.accountsSeen(m)
	c.state.OnChange(c.pokeAccountEvents)
	c.pokeAccountEvents()
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		timer := time.NewTimer(time.Hour)
		timer.Stop()
		defer timer.Stop()
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-c.accountViews.poke:
			case <-timer.C:
			}
			back, failed := c.turnOnDue(m, time.Now())
			next := c.publishAccountChanges(m, back)
			c.publishOutages()
			if failed && next.IsZero() {
				next = time.Now().Add(accountRecheck)
			}
			if next.IsZero() {
				timer.Stop()
			} else {
				timer.Reset(min(max(time.Until(next), 0)+accountTimerSlack, accountRecheck))
			}
		}
	}()
}

func (c *Core) pokeAccountEvents() {
	select {
	case c.accountViews.poke <- struct{}{}:
	default:
	}
}

func (c *Core) accountsSeen(m *server.Management) (map[string]accountSeen, time.Time) {
	var report func([]management.DeviceAccount)
	if c.node != nil {
		report = c.node.AccountReporter()
	}
	seen := map[string]accountSeen{}
	var earliest time.Time
	now := time.Now()
	for _, v := range m.Views() {
		a := accountSeen{homeID: v.HomeID, publicID: v.PublicID, name: v.Name, label: v.Label, provider: v.Extension, state: v.Health.State, reason: v.Health.Why, source: v.Source, disabled: v.Disabled, quotaOnly: v.QuotaOnly}
		if v.Health.Until != nil {
			a.until = v.Health.Until.UTC()
			if a.until.After(now) && (earliest.IsZero() || a.until.Before(earliest)) {
				earliest = a.until
			}
		}
		seen[v.ID] = a
	}
	if report != nil {
		report(deviceAccounts(seen))
	}
	return seen, earliest
}

func (c *Core) turnOnDue(m *server.Management, now time.Time) (back map[string]bool, failed bool) {
	back = map[string]bool{}
	done := func(id string, err error) {
		if err != nil {
			failed = true
			log.Printf("error: account %s was due to turn on again: %v", id, err)
			return
		}
		back[id] = true
		c.state.Unban(id)
		log.Printf("account %s is on again: the time it was turned off until has come", id)
	}
	for _, r := range c.creds.Records() {
		if !r.Disabled || r.OffUntil == nil || r.OffUntil.After(now) {
			continue
		}
		before, after, err := c.creds.TurnOnDue(r.ID, now)
		if errors.Is(err, cred.ErrConflict) || errors.Is(err, cred.ErrNotFound) {
			continue
		}
		done(r.ID, err)
		if err == nil {
			c.keepTurnOn(m, before, after)
		}
	}
	for _, id := range c.off.due(now) {
		if c.reserved(id) {
			_, err := c.setConfigAccountOff(id, cred.Switch{}, func(current cred.Switch) error {
				if !current.Off || current.Until == nil || current.Until.After(now) {
					return cred.ErrConflict
				}
				return nil
			})
			if !errors.Is(err, cred.ErrConflict) {
				done(id, err)
			}
		}
	}
	return back, failed
}

func (c *Core) publishAccountChanges(m *server.Management, back map[string]bool) time.Time {
	now, earliest := c.accountsSeen(m)
	last := c.accountViews.last
	ids := slices.Sorted(maps.Keys(last))
	for id := range now {
		if _, had := last[id]; !had {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		was, had := last[id]
		is, has := now[id]
		if had && has && was.shown() == is.shown() {
			continue
		}
		change := management.AccountChanged{ID: id, PublicID: is.publicID, Name: is.name, Label: is.label, Provider: is.provider,
			OldState: was.state, State: is.state, Reason: is.reason, TurnedBackOn: back[id]}
		if !had {
			change.OldState = management.AccountNone
		}
		if !has {
			change = management.AccountChanged{ID: id, PublicID: was.publicID, Name: was.name, Label: was.label, Provider: was.provider,
				OldState: was.state, State: management.AccountNone}
		}
		if has && !is.until.IsZero() {
			until := is.until
			change.Until = &until
		}
		if err := c.events.Publish(management.EventAccountChanged, change); err != nil {
			log.Printf("events: %v", err)
		}
	}
	c.accountViews.last = now
	return earliest
}
