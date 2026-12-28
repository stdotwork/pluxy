package main

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

func runDeviceGroup(x *invocation) error {
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil {
		return err
	}
	group := management.DeviceGroup{Name: x.args[0], Devices: []string{}, LimitedTo: chosenLimit(x.args[2]).LimitedTo}
	if r.GroupRevisions != nil {
		group.GroupRevision = new(r.GroupRevisions[group.Name])
	}
	if r.GroupAccessRevisions {
		group.AccessRevisions = make(map[string]string)
	}
	if v := x.opts.groupKeys; v != "" {
		group.AllClientKeys = v == "all"
		group.ClientKeyIDs = chosenLimit(v).LimitedTo
	}
	if x.args[1] != "-" {
		for _, name := range strings.Split(x.args[1], ",") {
			d, err := findDevice(r, strings.TrimSpace(name))
			if err != nil {
				return err
			}
			group.Devices = append(group.Devices, d.ID)
			if group.AccessRevisions != nil {
				group.AccessRevisions[d.ID] = d.AccessRevision
			}
		}
	}
	var result management.GroupResult
	return x.call(http.MethodPut, "/devices/group", nil, group, &result, func() {
		for _, change := range result.Changed {
			d := change.Device
			if d.Group == "" {
				x.printf("%s left the group and kept its account and tool key choices\n", x.cell(d.Name))
				continue
			}
			x.printf("%s: %s\n", x.cell(group.Name), deviceGets(x, d))
			printDeviceKeys(x, d)
			for _, key := range change.Keys {
				x.printf("replace the key for %s at the provider: %s\n", x.cell(key.ID), x.cell(key.Why))
			}
		}
	})
}

func printDeviceKeys(x *invocation, d management.Device) {
	if d.ClientKeyIDs == nil {
		return
	}
	if len(*d.ClientKeyIDs) == 0 {
		x.printf("no tool keys from home\n")
		return
	}
	x.printf("tool keys from home: %s\n", x.cell(strings.Join(*d.ClientKeyIDs, ", ")))
}

func approvalAccess(ids *[]string) string {
	switch {
	case ids == nil:
		return "all, including future additions"
	case len(*ids) == 0:
		return "none, including future additions"
	default:
		return "only " + strings.Join(*ids, ", ") + " (new ones stay off)"
	}
}

func (x *invocation) approvalGroup(r management.DevicesReply, q management.LinkRequest) (string, error) {
	name := x.opts.approveGroup
	for _, g := range r.ApprovalGroups {
		if g.Name != name || g.Revision == "" {
			continue
		}
		if !x.opts.yes {
			x.eprintf("%s (match %s) will join %s and follow its changes.\n", x.errCell(q.Name), x.errCell(q.Match), x.errCell(name))
			if q.Replaces != "" {
				x.eprintf("Approval unlinks %s.\n", x.errCell(q.Replaces))
			}
			x.eprintf("Accounts from home: %s\nTool keys from home: %s\n", x.errCell(approvalAccess(g.LimitedTo)), x.errCell(approvalAccess(g.ClientKeyIDs)))
			if !x.prompts() {
				return "", usageError{"approve with --group on a terminal, or add --yes to accept the group's current choices"}
			}
			if !confirm(x.stdin, x.stderr, "Approve? [y/N]: ") {
				x.eprintf("The request is still waiting.\n")
				return "", nil
			}
		}
		return g.Revision, nil
	}
	for _, d := range r.Devices {
		if d.Group == name {
			return "", fmt.Errorf("this home does not offer group approval. Update it and try again")
		}
	}
	return "", fmt.Errorf("no computer group named %q. Run pluxy device list to check", name)
}

func approvalGroupHint(r management.DevicesReply) string {
	var names []string
	for _, g := range r.ApprovalGroups {
		names = append(names, g.Name)
	}
	if len(names) == 0 {
		return ""
	}
	return "Add --group <name> to review a group's accounts and tool keys: " + joinNames(names)
}
