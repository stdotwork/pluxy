package core

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestSwitchKeepsTheDisconnectedHomeUntilAnotherAccepts(t *testing.T) {
	home, device := disconnectedPair(t)
	other, consumer := startLinkCore(t), startLinkCore(t)
	address := serveLink(t, other)
	code := func(c *Core, at string) string {
		t.Helper()
		made, err := c.home.NewCode(1, 0, []string{at}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return made.Join
	}
	body := func(address string) string { return `{"address":"` + address + `","name":"Workshop"}` }
	used := code(other, address)
	if rec := manageCall(t, consumer.Management(), http.MethodPost, "/link", `{"address":"`+used+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("using the last spot = %d", rec.Code)
	}

	h := device.Management()
	if _, err := device.creds.PutLeased(home.CoreID(), cred.Record{ID: "work", Extension: "test/sign-in",
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: newKey(), ExpiresAt: time.Now().Add(time.Hour).Unix()}}); err != nil {
		t.Fatal(err)
	}
	if rec := manageCall(t, h, http.MethodPatch, "/accounts/work", `{"disabled":true}`); rec.Code != http.StatusOK {
		t.Fatalf("pause = %d %s", rec.Code, rec.Body)
	}
	for range 2 {
		device.node.SendUsage(func() json.RawMessage { return json.RawMessage(`{"model":"old"}`) })
	}
	before := linkOf(t, device)
	path := "/link/switch/" + before.SwitchRevision
	if !before.SwitchWithCode || before.SwitchRevision == "" {
		t.Fatal("disconnected link does not advertise switching by code")
	}
	fresh := code(other, address)
	for _, tc := range []struct {
		path, address string
		status        int
		want          string
	}{
		{path, used, 409, "code_ended"},
		{path, "pxj_bad", 400, "invalid_request"},
		{path, address, 400, "invalid_request"},
		{path, code(home, before.Home.Address), 409, "conflict"},
		{path, code(other, before.Home.Address), 502, "home_unreachable"},
		{"/link/switch/stale", fresh, 409, "conflict"},
	} {
		rec := manageCall(t, h, http.MethodPost, tc.path, body(tc.address))
		if rec.Code != tc.status || errorCodeOf(t, rec) != tc.want || strings.Contains(rec.Body.String(), tc.address) {
			t.Fatalf("switch = %d, want %d %s without the code", rec.Code, tc.status, tc.want)
		}
		s := linkOf(t, device)
		if s.Home == nil || s.Home.CoreID != home.CoreID() || s.SwitchRevision != before.SwitchRevision ||
			s.LinkedAt == nil || !s.LinkedAt.Equal(*before.LinkedAt) || s.UsagePending == nil || *s.UsagePending != 2 {
			t.Fatalf("refused switch changed the link or its usage: %+v", s)
		}
		if r, ok := device.creds.Record("work"); !ok || !r.Disabled || r.Home != home.CoreID() {
			t.Fatal("refused switch lost the account or its local pause")
		}
	}
	rec := manageCall(t, h, http.MethodPost, path, body(fresh))
	var s management.LinkStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil || s.State != management.LinkLinked ||
		s.Home == nil || s.Home.CoreID != other.CoreID() || s.Name != "Workshop" || s.UsagePending == nil || *s.UsagePending != 0 {
		t.Fatalf("switch with a fresh code = %d, link %+v", rec.Code, s)
	}
	if _, ok := device.creds.Record("work"); ok {
		t.Error("kept a lease from the old home")
	}
	waitFor(t, "online at the new home", func() bool {
		return linkOf(t, device).Connection == management.ConnectionOnline
	})
	if linkOf(t, device).SwitchWithCode {
		t.Fatal("an online link advertises switching")
	}
	if rec := manageCall(t, h, http.MethodPost, path, body(used)); rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" {
		t.Fatalf("repeated switch = %d, want conflict", rec.Code)
	}
}
