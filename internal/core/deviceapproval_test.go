package core

import (
	"fmt"
	"net/http"
	"testing"
)

func TestApprovalRejectsAChangedOrMissingGroupWithoutAnswering(t *testing.T) {
	setTestHome(t)
	home := startLinkCore(t)
	askToLink(t, home, startLinkCore(t))()
	member := devicesOf(t, home).Devices[0].ID
	save := func(members, accounts, keys string) {
		t.Helper()
		body := fmt.Sprintf(`{"name":"Studio","devices":[%s],"limited_to":%s,%s}`, members, accounts, keys)
		if rec := manageCall(t, home.Management(), http.MethodPut, "/devices/group", body); rec.Code != 200 {
			t.Fatalf("group: %d %s", rec.Code, rec.Body)
		}
	}
	member = fmt.Sprintf("%q", member)
	const none = `"client_key_ids":[]`
	const all = `"all_client_keys":true`
	save(member, "[]", none)
	askToLink(t, home, startLinkCore(t))
	req := devicesOf(t, home).Requests[0]
	preview := func() string {
		t.Helper()
		groups := devicesOf(t, home).ApprovalGroups
		if len(groups) != 1 || groups[0].Revision == "" || groups[0].Name != "Studio" {
			t.Fatalf("group preview: %+v", groups)
		}
		return fmt.Sprintf(`{"group_revision":%q}`, groups[0].Revision)
	}
	approve := func(body string, status int) {
		t.Helper()
		rec := manageCall(t, home.Management(), http.MethodPost, "/devices/requests/"+req.ID+"/approve", body)
		if rec.Code != status {
			t.Fatalf("approve %s: %d %s, want %d", body, rec.Code, rec.Body, status)
		}
		if status != 200 {
			l := devicesOf(t, home)
			if len(l.Devices) != 1 || len(l.Requests) != 1 || l.Requests[0].ID != req.ID {
				t.Fatal("refusal answered or linked the device")
			}
		}
	}
	before := preview()
	for _, body := range []string{`{"group_revision":null}`, `{"group_revision":""}`, `{"group_revision":1}`, before[:len(before)-1] + `,"limited_to":null}`} {
		approve(body, 400)
	}
	save(member, "null", none)
	approve(before, 409)
	before = preview()
	save(member, "null", all)
	approve(before, 409)
	before = preview()
	save("", "null", all)
	approve(before, 409)
	save(member, "[]", none)
	approve(preview(), 200)
	l := devicesOf(t, home)
	if len(l.Devices) != 2 || len(l.Requests) != 0 {
		t.Fatalf("after approval: %+v", l)
	}
	for _, d := range l.Devices {
		if d.Group != "Studio" || d.LimitedTo == nil || len(*d.LimitedTo) != 0 || d.ClientKeyIDs == nil || len(*d.ClientKeyIDs) != 0 {
			t.Fatalf("got %+v, want Studio with no accounts or home tool keys", d)
		}
	}
}

func TestGroupDraftCannotUndoApproval(t *testing.T) {
	setTestHome(t)
	home := startLinkCore(t)
	askToLink(t, home, startLinkCore(t))()
	first := devicesOf(t, home).Devices[0].ID
	save := func(revision, members string, want int) {
		t.Helper()
		body := fmt.Sprintf(`{"name":"Studio","group_revision":%q,"devices":[%s],"limited_to":[]}`, revision, members)
		if rec := manageCall(t, home.Management(), http.MethodPut, "/devices/group", body); rec.Code != want {
			t.Fatalf("save group: %d %s, want %d", rec.Code, rec.Body, want)
		}
	}
	onlyFirst := fmt.Sprintf("%q", first)
	save("", onlyFirst, 200)
	askToLink(t, home, startLinkCore(t))
	list := devicesOf(t, home)
	revision := list.ApprovalGroups[0].Revision
	approve := fmt.Sprintf(`{"group_revision":%q}`, revision)
	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/requests/"+list.Requests[0].ID+"/approve", approve); rec.Code != 200 {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	save(revision, onlyFirst, 409)
	save(revision, "", 409)
	after := devicesOf(t, home)
	if len(after.Devices) != 2 || after.Devices[0].Group != "Studio" || after.Devices[1].Group != "Studio" {
		t.Fatal("saving an old draft lost a member")
	}
	save("", onlyFirst, 409)
	save(after.GroupRevisions["Studio"], onlyFirst, 200)
	save(after.GroupRevisions["Studio"], "", 409)
	save(devicesOf(t, home).GroupRevisions["Studio"], "", 200)
}
