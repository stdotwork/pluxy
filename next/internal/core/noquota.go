package core

import (
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

const noQuotaHeld = 15 * time.Minute

type noQuota struct {
	until time.Time
	err   llm.Error
}

func (c *Core) noteNoQuota(id string, e *llm.Error) {
	c.noQuota.Store(id, noQuota{until: time.Now().Add(noQuotaHeld), err: *e})
}

func (c *Core) noQuotaFor(id string) *llm.Error {
	v, ok := c.noQuota.Load(id)
	if !ok {
		return nil
	}
	n := v.(noQuota)
	if !time.Now().Before(n.until) {
		c.noQuota.Delete(id)
		return nil
	}
	e := n.err
	return &e
}
