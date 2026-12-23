package core

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestADeviceHearsTheAddressItsHomeWillHaveAfterARestart(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	home.SetListenAddr("192.168.7.7:7589")
	linkCores(t, home, device)
	knows := func(address string) bool {
		return slices.ContainsFunc(linkOf(t, device).Addresses, func(a management.LinkAddress) bool { return a.URL == address })
	}
	waitFor(t, "the device knows the address its home listens at", func() bool { return knows("http://192.168.7.7:7589") })
	if err := os.WriteFile(home.opts.ConfigPath, []byte(strings.Replace(managementTestConfig, "127.0.0.1:0", "192.168.7.7:7999", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := home.Reload("test"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the device knows the address its home will listen at", func() bool { return knows("http://192.168.7.7:7999") })
	if !knows("http://192.168.7.7:7589") {
		t.Error("the device dropped the address its home still listens at")
	}
}

func TestPostLinkOnALinkedDeviceTakesItsHomesNewAddress(t *testing.T) {
	setTestHome(t)
	home, other, device := startLinkCore(t), startLinkCore(t), startLinkCore(t)
	linkCores(t, home, device)
	moved := serveLink(t, home)
	rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+moved+`"}`)
	if rec.Code != http.StatusOK || linkOf(t, device).State != management.LinkLinked {
		t.Fatalf("POST /link with the home's new address = %d %s, want 200 and the link kept", rec.Code, rec.Body)
	}
	if len(devicesOf(t, home).Requests) != 0 {
		t.Error("the home was asked to approve the device again")
	}
	if rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+serveLink(t, other)+`"}`); rec.Code != http.StatusConflict {
		t.Errorf("POST /link with another pluxy's address = %d %s, want 409", rec.Code, rec.Body)
	}
}

func TestAJoinCodeIsMadeListedUsedAndRevokedOverTheAPI(t *testing.T) {
	setTestHome(t)
	home, device, second := startLinkCore(t), startLinkCore(t), startLinkCore(t)
	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/codes", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"not_reachable"`) {
		t.Errorf("a join code on a pluxy no other computer reaches = %d %s, want 409 not_reachable", rec.Code, rec.Body)
	}
	for _, body := range []string{`{"seconds":-1}`, `{"computers":-1}`, `{"computers":1001}`, `{"seconds":2592001}`, `{"address":"ftp://x"}`} {
		if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/codes", body); rec.Code < 400 || rec.Code == http.StatusInternalServerError {
			t.Errorf("POST /devices/codes %s = %d %s, want it refused", body, rec.Code, rec.Body)
		}
	}
	rec := manageCall(t, home.Management(), http.MethodPost, "/devices/codes", `{"computers":2,"address":"`+serveLink(t, home)+`"}`)
	var made management.JoinCodeReply
	if err := json.Unmarshal(rec.Body.Bytes(), &made); rec.Code != http.StatusOK || err != nil || made.Code.Computers != 2 || made.Code.ExpiresAt.Sub(made.Code.CreatedAt) != time.Hour {
		t.Fatalf("POST /devices/codes = %d %s, want a code for two computers that lasts an hour", rec.Code, rec.Body)
	}
	if rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+made.Join+`"}`); rec.Code != http.StatusOK || linkOf(t, device).State != management.LinkLinked {
		t.Fatalf("POST /link with the code = %d %s, want 200 and linked", rec.Code, rec.Body)
	}
	l := devicesOf(t, home)
	if len(l.Devices) != 1 || l.Devices[0].Code != made.Code.ID || len(l.Codes) != 1 || l.Codes[0].Joined != 1 || len(l.Requests) != 0 {
		t.Fatalf("GET /devices = %+v, want the device with its code, and the code with one joined", l)
	}
	if list := manageCall(t, home.Management(), http.MethodGet, "/devices", ""); strings.Contains(list.Body.String(), "pxj_") {
		t.Error("GET /devices gives the join code away")
	}
	if rec := manageCall(t, home.Management(), http.MethodDelete, management.JoinCodePath(made.Code.ID), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE the code = %d %s", rec.Code, rec.Body)
	}
	if rec := manageCall(t, home.Management(), http.MethodDelete, management.JoinCodePath(made.Code.ID), ""); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE it again = %d %s, want 404", rec.Code, rec.Body)
	}
	rec = manageCall(t, second.Management(), http.MethodPost, "/link", `{"address":"`+made.Join+`"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code_ended"`) || strings.Contains(rec.Body.String(), "pxj_") {
		t.Errorf("POST /link with the revoked code = %d %s, want 409 code_ended without the code", rec.Code, rec.Body)
	}
	if rec := manageCall(t, device.Management(), http.MethodPost, "/devices/codes", `{"address":"http://10.0.0.5"}`); rec.Code != http.StatusConflict {
		t.Errorf("a join code on a linked device = %d %s, want 409", rec.Code, rec.Body)
	}
}
