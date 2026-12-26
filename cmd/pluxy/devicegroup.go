package main

import (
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
