package core

import "log"

type lateNotices struct {
	snap    *snapshot
	notices []string
}

func (c *Core) noteStartKeyNotices(s *snapshot) {
	c.bgMu.Lock()
	defer c.bgMu.Unlock()
	if c.bgClosed {
		return
	}
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		notices := s.Config.SharedKeyNoticesWithHashedManagementKey()
		if len(notices) == 0 || c.bgCtx.Err() != nil {
			return
		}
		c.mu.Lock()
		current := c.cur.Load() == s
		if current {
			c.lateNotes = lateNotices{snap: s, notices: notices}
		}
		c.mu.Unlock()
		if !current {
			return
		}
		for _, n := range notices {
			log.Print(n)
		}
	}()
}
