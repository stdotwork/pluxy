package core

import (
	"cmp"
	"log"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

const (
	trafficHours  = 24
	runningSettle = 200 * time.Millisecond
)

func (c *Core) LinkGeneration() uint64 {
	if c.node == nil {
		return 0
	}
	return c.node.LinkGeneration()
}

func (c *Core) runningHere(generation uint64) (all, shared []management.ComputerRequest) {
	cfg := c.Config()
	all = []management.ComputerRequest{}
	c.requests.Visit(func(r management.RunningRequest, origin uint64, homeKey *usage.Key) {
		req := management.ComputerRequest{ID: r.ID, StartedAt: r.StartedAt, Model: r.Model, Provider: r.Provider,
			Account: r.Account, KeyID: r.KeyID, Label: cfg.KeyLabel(r.KeyID)}
		all = append(all, req)
		if generation != 0 && origin == generation {
			if homeKey != nil {
				req.KeyID, req.Label = homeKey.ID, homeKey.Label
			}
			if req.Account != "" {
				req.Account = c.state.PublicID(req.Account)
			}
			shared = append(shared, req)
		}
	})
	return all, shared
}

func (c *Core) followRunning() {
	wake := make(chan struct{}, 1)
	c.requests.OnChange(func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	c.bgWG.Go(func() {
		var last, lastShared []management.ComputerRequest
		var lastGeneration uint64
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-wake:
			}
			generation := c.LinkGeneration()
			now, shared := c.runningHere(generation)
			if generation == lastGeneration && slices.Equal(now, last) {
				if slices.Equal(shared, lastShared) {
					continue
				}
			} else {
				c.publishRunning("", now)
			}
			last, lastShared, lastGeneration = now, shared, generation
			c.node.SetRunning(generation, shared)
			select {
			case <-c.bgCtx.Done():
				return
			case <-time.After(runningSettle):
			}
		}
	})
}

func (c *Core) withLentAccounts(requests []management.ComputerRequest) []management.ComputerRequest {
	lent := c.lender.lentPublicIDs()
	out := slices.Clone(requests)
	for i, r := range out {
		if id, ok := lent[r.Account]; ok {
			out[i].Account = id
		}
	}
	return out
}

func (c *Core) deviceRunning(device string, requests []management.ComputerRequest) {
	c.publishRunning(device, c.withLentAccounts(requests))
}

func (c *Core) publishRunning(computer string, requests []management.ComputerRequest) {
	if c.events == nil || !c.events.Listening() {
		return
	}
	if err := c.events.Publish(management.EventComputersRunning, management.ComputersRunning{Computer: computer, Running: requests}); err != nil {
		log.Printf("events: %v", err)
	}
}

func (c *Core) computersTraffic() management.ComputersTraffic {
	t := c.usage.Traffic(trafficHours)
	cfg := c.Config()
	running, names := c.home.Running(), c.home.Names()
	out := management.ComputersTraffic{Since: t.Since, Hours: trafficHours, Computers: []management.ComputerTraffic{}}
	at := map[string]int{}
	add := func(id string, requests []management.ComputerRequest) {
		hourly := t.Hours[id]
		if hourly == nil {
			hourly = make([]int64, trafficHours)
		}
		computer := management.ComputerTraffic{Computer: id, Name: names[id], Hourly: hourly, Uses: []management.ComputerUse{}, Running: requests}
		for _, n := range hourly {
			computer.Requests += n
		}
		at[id] = len(out.Computers)
		out.Computers = append(out.Computers, computer)
	}
	here, _ := c.runningHere(0)
	add("", here)
	for id := range names {
		add(id, c.withLentAccounts(append([]management.ComputerRequest{}, running[id]...)))
	}
	slices.SortFunc(out.Computers[1:], func(a, b management.ComputerTraffic) int {
		return cmp.Or(cmp.Compare(names[a.Computer], names[b.Computer]), cmp.Compare(a.Computer, b.Computer))
	})
	for i, computer := range out.Computers {
		at[computer.Computer] = i
	}
	for _, u := range t.Uses {
		i, listed := at[u.Device]
		if !listed {
			continue
		}
		out.Computers[i].Uses = append(out.Computers[i].Uses, management.ComputerUse{Provider: u.Provider, Account: u.Account, KeyID: u.KeyID,
			Label: cmp.Or(cfg.KeyLabel(u.KeyID), t.Labels[u.KeyID]), Requests: u.Requests, Failed: u.Failed})
	}
	return out
}

func (c *Core) computersForDevices() management.HomeComputers {
	self := c.node.Status()
	version, _, _ := buildinfo.Get()
	all := []management.HomeComputer{{ID: self.CoreID, Name: self.Name, OS: self.OS, Version: version, Home: true, Online: true}}
	traffic := c.computersTraffic()
	byID := map[string]management.ComputerTraffic{self.CoreID: traffic.Computers[0]}
	for _, t := range traffic.Computers[1:] {
		byID[t.Computer] = t
	}
	l, err := c.home.List()
	if err != nil {
		log.Printf("link: this home cannot tell a device about its other computers: %v", err)
	}
	for _, d := range l.Devices {
		all = append(all, management.HomeComputer{ID: d.ID, Name: d.Name, OS: d.OS, Version: d.Version, Online: d.Online, Since: d.Since, LastSeen: d.LastSeen, LinkedAt: d.LinkedAt})
	}
	for i := range all {
		all[i].Traffic = byID[all[i].ID]
	}
	return management.HomeComputers{Since: traffic.Since, Hours: traffic.Hours, Computers: all}
}
