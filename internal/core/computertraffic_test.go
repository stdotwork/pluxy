package core

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestTheHomeCountsEachComputersRequestsUnderTheNameItGaveIt(t *testing.T) {
	devices := `{"devices":[{"id":"` + laptopID + `","name":"laptop","token_sha256":"00","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"}]}`
	c := startCoreIn(t, t.TempDir(), map[string]string{devicesFile: devices})
	h := c.Management()
	for _, account := range []string{"work", "work", "play"} {
		sent := sharedUsage{Timestamp: time.Now().UTC(), Model: "m", Provider: "pluxy/claude", Account: account, KeyID: "k1", Label: "Codex"}
		if _, err := c.takeDeviceUsage(laptopID, "laptop", []json.RawMessage{sharedRecord(t, sent)}); err != nil {
			t.Fatal(err)
		}
	}

	for body, want := range map[string]int{
		`{"name":"Attic"}`:                        http.StatusOK,
		`{"name":"  "}`:                           http.StatusBadRequest,
		`{"name":"a","limited_to":null}`:          http.StatusBadRequest,
		`{"name":"` + c.node.Status().Name + `"}`: http.StatusConflict,
	} {
		if r := manageCall(t, h, http.MethodPatch, "/devices/"+laptopID, body); r.Code != want {
			t.Errorf("PATCH %s = %d (%s), want %d", body, r.Code, r.Body, want)
		}
	}

	var sum management.UsageReply
	r := manageCall(t, h, http.MethodGet, "/usage", "")
	if json.Unmarshal(r.Body.Bytes(), &sum) != nil || len(sum.Devices) != 1 || sum.Devices[0].Label != "Attic" {
		t.Errorf("GET /usage lists %+v, want the one device, Attic", sum.Devices)
	}

	var traffic management.ComputersTraffic
	r = manageCall(t, h, http.MethodGet, "/devices/traffic", "")
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &traffic) != nil {
		t.Fatalf("GET /devices/traffic = %d (%s)", r.Code, r.Body)
	}
	if len(traffic.Computers) != 2 || traffic.Computers[0].Computer != "" || traffic.Computers[0].Requests != 0 {
		t.Fatalf("the computers are %+v, want this pluxy with no requests, then the laptop", traffic.Computers)
	}
	laptop := traffic.Computers[1]
	if laptop.Computer != laptopID || laptop.Requests != 3 || laptop.Hourly[len(laptop.Hourly)-1] != 3 || len(laptop.Hourly) != traffic.Hours {
		t.Errorf("the laptop is %+v, want 3 requests in the last hour", laptop)
	}
	if len(laptop.Uses) != 2 || laptop.Uses[0] != (management.ComputerUse{Provider: "pluxy/claude", Account: "work", KeyID: "k1", Label: "Codex", Requests: 2}) {
		t.Errorf("the laptop uses %+v, want work twice and play once", laptop.Uses)
	}
}
