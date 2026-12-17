package core

import (
	"log"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/management"
)

func (c *Core) requestStarted(ev management.RequestStarted) {
	if err := c.events.Publish(management.EventRequestStarted, ev); err != nil {
		log.Printf("events: %v", err)
	}
}

func (c *Core) requestFinished(ev usage.Event) {
	if err := c.events.Publish(management.EventRequestFinished, ev); err != nil {
		log.Printf("events: %v", err)
	}
}

func (c *Core) publishQuota(a route.Account, r route.QuotaReading) {
	if r.Quota != nil {
		c.pokeQuotaPieces()
	}
	if r.Quota == nil || !c.events.Listening() {
		return
	}
	updated := management.QuotaUpdated{Account: a.ID, PublicID: c.state.PublicID(a.ID), Name: a.ID, Provider: a.Extension, FetchedAt: r.At, Source: r.Source, Quota: r.Quota}
	if r, ok := c.loginRecord(a.ID); ok {
		updated.Name, updated.Label = r.Name(), r.Label
	}
	if err := c.events.Publish(management.EventQuotaUpdated, updated); err != nil {
		log.Printf("events: %v", err)
	}
}
