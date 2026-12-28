package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/manage"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const ManagementPrefix = server.ManagementPrefix + "/"

func (c *Core) newManagement() *server.Management {
	m := server.NewManagement(c.Config, c.creds, c.state)
	m.SafeMode = c.opts.SafeMode
	m.Check = c.checks.result
	m.TurnedOff = c.off.when
	m.TurnOff = c.setConfigAccountOff
	m.ConfigFileOnly = c.configAccountsFileOnly
	m.ConfigLock = &c.reloading
	m.EditConfigAccount = c.editConfigAccount
	m.ReadsOnlyQuota = c.readsOnlyQuota
	m.CheckCallerNames = c.checkCallerNames
	m.ProviderGap = c.lentProviders.gap
	m.Shape = c.shapeOf
	m.StaysHere = c.homeBound.staysHere
	m.SendHome = c.homeBound.retry
	m.Redactor = accountRedactor{c.redactor}
	m.Keys, m.LocalKey = c.keys, c.localKey
	return m
}

func (c *Core) Management() *server.Management {
	m := c.newManagement()
	m.AccountTags, m.ChangeTag = c.tags.get, c.tags.change
	m.AccountChanged = func(r *http.Request, before, after cred.Record) { c.accountChanged(m, r, before, after) }
	m.KeepPanelSessions(filepath.Join(StateDir(c.opts.ConfigPath), "panel-sessions.json"))
	manage.Register(m, c)
	c.handleSetup(m)
	c.handleTrust(m)
	c.handleUpdates(m)
	c.handleConnect(m)
	c.handleQuotaSource(m)
	c.handleSignIns(m)
	c.handleSetupImport(m)
	c.handleSetupSwitch(m)
	c.handleUI(m)
	c.handleAccounts(m)
	c.handleRoute(m)
	c.handleChains(m)
	c.handleOutages(m)
	c.handleConfig(m)
	c.handleConfigHistory(m)
	c.handleUsage(m)
	c.handleLogs(m)
	c.handleThemes(m)
	c.handleAppearance(m)
	c.handlePieces(m)
	c.handleGlance(m)
	c.handleAlerts(m)
	c.handleSpending(m)
	c.handleRequests(m)
	c.handleLink(m)
	c.handleNetwork(m)
	c.handleStop(m)
	c.handleSelfUpdate(m)
	c.served.Store(m)
	return m
}

func (c *Core) ServedModels(ctx context.Context) []route.ServedModel {
	s, release := c.acquire()
	defer release()
	return withoutNative(s.Router.ServedModels(ctx))
}

func (c *Core) modelsForTool(ctx context.Context, tool string) []route.ServedModel {
	caller, _, err := c.callerNamed(tool)
	if err != nil {
		caller = route.Caller{Tools: []string{tool}}
	}
	s, release := c.acquire()
	defer release()
	return withoutNative(s.Router.ServedModelsTo(ctx, caller))
}

func withoutNative(models []route.ServedModel) []route.ServedModel {
	for i := range models {
		models[i].Native = nil
	}
	return models
}

func (c *Core) RefreshModels(ctx context.Context, account string) (management.RefreshModelsReply, bool) {
	s, release := c.acquire()
	defer release()
	if account != "" {
		if _, ok := c.account(s, account); !ok {
			return management.RefreshModelsReply{}, false
		}
	}
	var accounts []management.RefreshAccountResult
	if !c.opts.SafeMode {
		accounts = s.Router.RefreshModels(ctx, account)
	}
	if accounts == nil {
		accounts = []management.RefreshAccountResult{}
	}
	return management.RefreshModelsReply{Models: withoutNative(s.Router.ServedModels(ctx)), Accounts: accounts}, true
}

type accountRedactor struct{ *configdoc.Redactor }

func (r accountRedactor) RestoreSettings(sent, current []byte) ([]byte, error) {
	b, err := r.Redactor.RestoreSettings(sent, current)
	switch {
	case errors.Is(err, configdoc.ErrStale):
		return nil, server.ErrStaleSecret
	case errors.Is(err, configdoc.ErrCopy):
		return nil, fmt.Errorf("%w: %s", server.ErrSecretCopy, strings.TrimPrefix(err.Error(), configdoc.ErrInvalid.Error()+": "))
	}
	return b, err
}
