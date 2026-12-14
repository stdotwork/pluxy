package core

import (
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

const noQuotaHeld = 15 * time.Minute

func (c *Core) noteNoQuota(id string, e *llm.Error) {
	held := noQuotaHeld
	if s := c.cur.Load(); s != nil && s.Config != nil {
		held = max(held, s.Config.Routing.QuotaRefresh()+noQuotaHeld)
	}
	c.state.NoteNoQuota(id, *e, time.Now().Add(held))
}

func (c *Core) noQuotaFor(id string) *llm.Error {
	e, ok := c.state.NoQuota(id, time.Now())
	if !ok {
		return nil
	}
	return &e
}
