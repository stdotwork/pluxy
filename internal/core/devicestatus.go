package core

import (
	"github.com/stdotwork/pluxy/management"
)

func (c *Core) reportAccountStatus(seen map[string]accountSeen) {
	if c.node == nil {
		return
	}
	accounts := make([]management.DeviceAccount, 0, len(seen))
	for id, a := range seen {
		accounts = append(accounts, management.DeviceAccount{ID: id, HomeAccountID: a.homeID, Name: a.name, Label: a.label, Extension: a.provider,
			Source: a.source, State: a.state, Reason: a.reason, Disabled: a.disabled})
	}
	c.node.SetAccountStatus(accounts)
}

func (c *Core) reportPackageStatus(seen map[string]packageSeen) {
	if c.node == nil {
		return
	}
	packages := make([]management.DevicePackage, 0, len(seen))
	for id, p := range seen {
		packages = append(packages, management.DevicePackage{ID: id, Version: p.version, State: p.state, Error: p.err})
	}
	c.node.SetPackageStatus(packages)
}
