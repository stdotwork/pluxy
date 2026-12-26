package core

import (
	"log"

	"github.com/stdotwork/pluxy/management"
)

func (c *Core) reportUpdate() {
	if c.node == nil {
		return
	}
	state := "ready"
	if _, err := c.findInstall(); err != nil || c.opts.SafeMode || c.restartMode() == management.CoreRestartManual {
		state = "local"
	}
	u := c.self
	u.mu.Lock()
	latest, last := u.rec.Latest, u.rec.Last
	if state == "ready" {
		if last != nil && last.Action == management.CoreUpdateActionRollback && last.To == u.version && !newer(latest, last.From) {
			state = "restored"
		}
		if u.task != nil {
			state = u.task.State
		}
	}
	u.mu.Unlock()
	c.node.SetUpdate(state, latest)
}

func (c *Core) updateFromHome(permitted func() bool) {
	c.bgMu.Lock()
	if c.bgClosed {
		c.bgMu.Unlock()
		return
	}
	c.bgWG.Add(1)
	c.bgMu.Unlock()
	go func() {
		defer c.bgWG.Done()
		result := c.beginSelfUpdate(c.bgCtx, management.CoreUpdateActionUpdate, "home", permitted)
		if result.code == "" || result.code == "busy" || result.code == "disabled" {
			c.reportUpdate()
			return
		}
		log.Printf("link: update from home: %s", result.why)
		state := "failed"
		switch result.code {
		case "release_refused":
			state = "refused"
		case "restored":
			state = "restored"
		case "no_build":
			state = "local"
		}
		c.self.mu.Lock()
		latest := c.self.rec.Latest
		c.self.mu.Unlock()
		c.node.SetUpdate(state, latest)
	}()
}
