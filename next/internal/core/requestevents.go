package core

import (
	"log"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

func (c *Core) requestFinished(ev usage.Event) {
	if err := c.events.Publish(management.EventRequestFinished, ev); err != nil {
		log.Printf("events: %v", err)
	}
}

func (c *Core) publishQuota(a route.Account, at time.Time, q *protocol.Quota) {
	if q != nil {
		c.pokeQuotaPieces()
	}
	if q == nil || !c.events.Listening() {
		return
	}
	updated := management.QuotaUpdated{Account: a.ID, PublicID: c.state.PublicID(a.ID), Name: a.ID, Provider: a.Extension, FetchedAt: at, Quota: q}
	if r, ok := c.loginRecord(a.ID); ok {
		updated.Name, updated.Label = r.Name(), r.Label
	}
	if err := c.events.Publish(management.EventQuotaUpdated, updated); err != nil {
		log.Printf("events: %v", err)
	}
}
