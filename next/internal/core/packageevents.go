package core

import (
	"log"
	"maps"
	"slices"

	"github.com/stdotwork/pluxy/next/management"
)

type packageSeen struct {
	version, state, err string
}

type packageViews struct {
	poke chan struct{}
	last map[string]packageSeen
}

func (c *Core) startPackageEvents() {
	c.views.last = c.packagesSeen()
	c.reportPackageStatus(c.views.last)
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-c.views.poke:
				c.publishPackageChanges()
			}
		}
	}()
}

func (c *Core) pokePackageEvents() {
	select {
	case c.views.poke <- struct{}{}:
	default:
	}
}

func (c *Core) packagesSeen() map[string]packageSeen {
	seen := map[string]packageSeen{}
	for _, v := range c.Packages() {
		seen[v.ID] = packageSeen{version: v.Version, state: v.State, err: v.Error}
	}
	return seen
}

func (c *Core) publishPackageChanges() {
	now := c.packagesSeen()
	last := c.views.last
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
		if !had {
			was.state = management.PackageNotInstalled
		}
		if !has {
			is = packageSeen{version: was.version, state: management.PackageNotInstalled}
		}
		if had && has && was == is {
			continue
		}
		change := management.PackageChanged{ID: id, Version: is.version, OldState: was.state, State: is.state, Error: is.err}
		if err := c.events.PublishAbout(management.EventPackageChanged, id, change); err != nil {
			log.Printf("events: %v", err)
		}
	}
	c.views.last = now
	c.reportPackageStatus(now)
}
