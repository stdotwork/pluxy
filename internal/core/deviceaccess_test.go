package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestDeviceAccessDraftCannotUndoGroupAssignment(t *testing.T) {
	setTestHome(t)
	home := startLinkCore(t)
	askToLink(t, home, startLinkCore(t))()
	askToLink(t, home, startLinkCore(t))()
	list := devicesOf(t, home).Devices
	target := "/devices/" + list[0].ID
	patch := func(body string, want int) management.Device {
		t.Helper()
		rec := manageCall(t, home.Management(), http.MethodPatch, target, body)
		if rec.Code != want || want == 409 && errorCodeOf(t, rec) != "conflict" {
			t.Fatalf("patch: %d %s, want %d", rec.Code, rec.Body, want)
		}
		var reply management.DeviceLimited
		if want == 200 && (json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Device.AccessRevision == "") {
			t.Fatalf("missing device revision: %s", rec.Body)
		}
		return reply.Device
	}
	allow := func(d management.Device) string {
		return fmt.Sprintf(`{"limited_to":null,"access_revision":%q}`, d.AccessRevision)
	}

	for _, body := range []string{
		`{"access_revision":null,"limited_to":[]}`,
		`{"access_revision":"","limited_to":[]}`,
		`{"access_revision":1,"limited_to":[]}`,
		`{"access_revision":"seen","name":"desk"}`,
	} {
		patch(body, 400)
	}
	renamed := patch(fmt.Sprintf(`{"name":%q}`, list[0].ID), 200)
	patch(allow(list[0]), 409)
	none := patch(`{"limited_to":[]}`, 200)
	patch(allow(renamed), 409)
	group := func(keys string) {
		t.Helper()
		body := fmt.Sprintf(`{"name":"Research","devices":[%q,%q],"limited_to":[],%s}`, list[0].ID, list[1].ID, keys)
		if rec := manageCall(t, home.Management(), http.MethodPut, "/devices/group", body); rec.Code != 200 {
			t.Fatalf("group: %d %s", rec.Code, rec.Body)
		}
	}
	group(`"all_client_keys":true`)
	patch(allow(none), 409)
	before := devicesOf(t, home).Devices[0]
	group(`"client_key_ids":[]`)
	patch(allow(before), 409)
	patch(allow(none), 409)
	members := devicesOf(t, home).Devices
	for _, d := range members {
		if d.Group != "Research" || d.LimitedTo == nil || len(*d.LimitedTo) != 0 || d.ClientKeyIDs == nil || len(*d.ClientKeyIDs) != 0 {
			t.Fatalf("got %+v, want Research with no accounts or home tool keys", d)
		}
	}
	patch(allow(members[1]), 409)
	changed := patch(allow(members[0]), 200)
	if changed.Group != "" || changed.LimitedTo != nil || changed.ClientKeyIDs == nil || len(*changed.ClientKeyIDs) != 0 {
		t.Fatalf("fresh write should leave Research and allow all accounts but no tool keys: %+v", changed)
	}
}
