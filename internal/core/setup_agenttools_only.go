package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func (c *Core) setAgentToolsOnly(ctx context.Context, id, name string, rec *toolRecord, on bool) (management.ClientConnection, error) {
	home := userHomeDir()
	listen, tlsEnable := c.setupCoreTarget()
	coreURL := coreAddress(listen, tlsEnable)
	var reply management.ClientConnection
	var err error
	switch {
	case on && rec != nil && rec.AgentTools != nil:
	case on:
		reply.Files, err = c.addAgentToolsOnly(ctx, id, name, home, coreURL, rec)
	default:
		reply.Files, err = c.dropAgentToolsOnly(ctx, id, name, home, rec)
	}
	if err != nil {
		return management.ClientConnection{}, err
	}
	if len(reply.Files) > 0 {
		log.Printf("setup: turned pluxy's agent tools %s for %s, which pluxy did not connect itself: %s", onOff(on), name, joinPaths(reply.Files))
	}
	c.setup.refreshClient(ctx, id, home, coreURL)
	reply.Client = c.clientNow(ctx, id, home, coreURL)
	if !on && rec.AddonInstalled {
		c.removeAddon(id)
	}
	c.publishClientChanged(reply.Client)
	return reply, nil
}

func (c *Core) addAgentToolsOnly(ctx context.Context, id, name, home, coreURL string, rec *toolRecord) ([]management.ClientConnectionFile, error) {
	_, had := c.cur.Load().pkgs[clientPackages[id]]
	prog, err := c.clientTool(ctx, id, name, home, true)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !had && !keep {
			c.removeAddon(id)
		}
	}()
	spec, _ := clientSpecByID(id)
	if _, state, _ := c.setup.inspectClient(ctx, spec, home, coreURL); state != stateConfigured {
		return nil, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("pluxy did not connect %s, and its settings are incomplete for this pluxy or point somewhere else, so it does not add its agent tools to it: connect it first (pluxy tool connect %s)", name, id)}
	}
	entry, files, err := c.applyAgentTools(ctx, prog, name)
	if err != nil {
		return nil, err
	}
	keep = true
	next := &toolRecord{Format: toolRecordAgentFormat, Tool: id, At: time.Now().UTC(),
		AddonInstalled: !had || rec != nil && rec.AddonInstalled, AgentTools: entry, AgentToolsOnly: true}
	if err := c.setup.saveRecord(id, next); err != nil {
		return nil, err
	}
	return files, nil
}

func (c *Core) dropAgentToolsOnly(ctx context.Context, id, name, home string, rec *toolRecord) ([]management.ClientConnectionFile, error) {
	var files []management.ClientConnectionFile
	if rec.AgentTools != nil {
		prog, err := c.addonProgram(ctx, id, name, home, false, takingAgentToolsOut)
		if errors.Is(err, errAddonNotInstalled) {
			return nil, &editError{http.StatusConflict, "conflict",
				fmt.Sprintf("%s, the add-on that added pluxy's agent tools to %s, is not installed: install it again (pluxy ext install %s)", clientPackages[id], name, clientPackages[id])}
		}
		if err != nil {
			return nil, err
		}
		if files, err = c.clearAgentTools(ctx, prog, name); err != nil {
			var refused *editError
			if errors.As(err, &refused) {
				return nil, &editError{refused.status, refused.code, agentToolsLeft(id, home, rec.AgentTools, err)}
			}
			return nil, err
		}
	}
	if err := c.setup.saveRecord(id, nil); err != nil {
		return nil, err
	}
	return files, nil
}
