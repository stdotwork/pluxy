package main

import (
	"net/http"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/management"
)

func runLinkUpdates(x *invocation) error {
	if x.args[0] != "allow" && x.args[0] != "deny" {
		return usageError{"choose allow or deny"}
	}
	var s management.LinkStatus
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &s); err != nil {
		return err
	}
	if s.State != management.LinkLinked || s.Home == nil {
		return usageError{"this computer is not linked to a home"}
	}
	req := management.UpdatePermission{HomeID: s.Home.CoreID, Allow: x.args[0] == "allow"}
	var reply management.LinkStatus
	return x.call(http.MethodPut, "/link/updates", nil, req, &reply, func() { printUpdatePermission(x, reply.Update) })
}

func printUpdateStatus(x *invocation, u *management.DeviceUpdate, installed string) {
	if u != nil && u.State == "local" {
		if newer, ok := host.CompareVersions(u.Latest, installed); !ok || newer <= 0 {
			return
		}
	}
	printUpdatePermission(x, u)
}

func printUpdatePermission(x *invocation, u *management.DeviceUpdate) {
	if u == nil {
		return
	}
	if u.State == "local" {
		x.printf("update pluxy on that computer the way it was installed\n")
		return
	}
	if !u.Allowed {
		x.printf("updates from home are off\n")
		return
	}
	x.printf("updates from home are on (%s)\n", x.cell(u.State))
}

func runDeviceUpdate(x *invocation) error {
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil {
		return err
	}
	d, err := findDevice(r, x.args[0])
	if err != nil {
		return err
	}
	return x.call(http.MethodPost, management.DevicePath(d.ID)+"/update", nil, nil, nil, func() {
		x.printf("asked %s to update pluxy. Check progress with pluxy device show %s\n", x.cell(d.Name), d.ID)
	})
}
