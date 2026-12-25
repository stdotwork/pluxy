package core

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

var clientFileEvery = 15 * time.Second

type fileStamp struct {
	known bool
	at    time.Time
	size  int64
}

func shownFile(shown string) (string, error) {
	for _, name := range []string{"USERPROFILE", "LOCALAPPDATA"} {
		if rest, ok := strings.CutPrefix(shown, "%"+name+"%"); ok {
			return os.Getenv(name) + rest, nil
		}
	}
	return server.ExpandHome(shown)
}

func stampOf(path string) fileStamp {
	full, err := shownFile(path)
	if err != nil {
		return fileStamp{known: true}
	}
	info, err := os.Stat(full)
	if err != nil {
		return fileStamp{known: true}
	}
	return fileStamp{known: true, at: info.ModTime(), size: info.Size()}
}

func (c *Core) watchClientFiles() {
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		if c.setup.connectedUnscanned() {
			c.setup.triggerScan()
		}
		tick := time.NewTicker(clientFileEvery)
		defer tick.Stop()
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-tick.C:
				c.checkClientFiles(c.bgCtx)
			}
		}
	}()
}

func (m *setupManager) connectedUnscanned() bool {
	m.mu.Lock()
	scanned := m.scannedAt != nil
	m.mu.Unlock()
	return !scanned && slices.ContainsFunc(clientSpecs, func(s clientProbeSpec) bool { return m.hasRecord(s.id) })
}

func (c *Core) checkClientFiles(ctx context.Context) {
	if !c.setup.toolsMu.TryLock() {
		return
	}
	defer c.setup.toolsMu.Unlock()
	_, _, _, found := c.setup.snapshot()
	c.setup.markConnect(found.Clients)
	for _, was := range found.Clients {
		if !was.ConnectedByPluxy || was.Config == "" {
			continue
		}
		stamp := stampOf(was.Config)
		if c.setup.stamps[was.ID] == stamp {
			continue
		}
		listen, tlsEnable := c.setupCoreTarget()
		c.setup.refreshClient(ctx, was.ID, userHomeDir(), coreAddress(listen, tlsEnable))
		_, _, _, now := c.setup.snapshot()
		c.setup.markConnect(now.Clients)
		for _, is := range now.Clients {
			if is.ID != was.ID || is.State == management.ClientStateUnchecked {
				continue
			}
			c.setup.stamps[is.ID] = stamp
			if is.State != was.State {
				c.publishClientChanged(is)
			}
		}
	}
}
