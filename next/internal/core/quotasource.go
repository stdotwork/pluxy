package core

import (
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/quotasource"
	"github.com/stdotwork/pluxy/next/internal/server"
)

type quotaViews struct {
	once sync.Once
	m    *server.Management
}

func (c *Core) quotaSource() quotasource.Reply {
	c.quotaViews.once.Do(func() { c.quotaViews.m = c.newManagement() })
	s := c.cur.Load()
	title := func(ext string) string {
		if s == nil {
			return ext
		}
		return c.providerTitle(s, ext)
	}
	return quotasource.Build(c.quotaViews.m.Views(), title, time.Now())
}
