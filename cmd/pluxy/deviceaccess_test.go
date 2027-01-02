package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestDeviceDetailShowsSavedAccess(t *testing.T) {
	o := &overview{}
	o.keep([]management.Account{{ID: "a1", Name: "Design"}})
	for _, tc := range []struct {
		accounts, keys         *[]string
		wantAccounts, wantKeys string
	}{
		{nil, &[]string{}, "all, including future accounts", "none"},
		{&[]string{}, nil, "none", "all, including future"},
		{&[]string{"a1"}, &[]string{"build", "editor"}, "only Design", "only build, editor"},
	} {
		d := management.Device{Name: "The studio computer on the far side of the office", Group: "Touring", LimitedTo: tc.accounts, ClientKeyIDs: tc.keys}
		for _, width := range []int{40, 120} {
			lines := o.deviceDetail(d, width)
			for _, l := range lines {
				if l.width() > width {
					t.Errorf("line wider than %d columns: %q", width, l.plain())
				}
			}
			got := strings.Join(strings.Fields(plainLines(lines)), " ")
			mustContain(t, "device details", got, d.Name+" offline", "Group Touring", "Accounts "+tc.wantAccounts, "Tool keys "+tc.wantKeys, "leaves the group", "pluxy device group --help", "pluxy device accounts --help")
			if strings.Contains(got, "device accounts "+quoteArg(d.Name)+" all") {
				t.Errorf("suggested granting all accounts: %s", got)
			}
		}
	}
}

func TestDeviceAccountsLeavingGroup(t *testing.T) {
	const devices = `{"devices":[{"id":"a","name":"laptop","group":"Touring","limited_to":["design"],"client_key_ids":["editor"],"access_revision":"seen"}]}`
	const saved = `{"device":{"id":"a","name":"laptop","online":true,"client_key_ids":["editor"]},"keys":[]}`
	for _, tc := range []struct {
		name, answer, flag string
		tty, prompt, save  bool
	}{
		{"default", "\n", "", true, true, false},
		{"decline", "no\n", "", true, true, false},
		{"confirm", "yes\n", "", true, true, true},
		{"preconfirmed", "", "--yes", true, false, true},
		{"json", "", "--json", true, false, true},
		{"script", "", "", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := fakeConfigCore(t, map[string]string{"GET /devices": devices, "PATCH /devices/a": saved})
			args := []string{"device", "accounts", "laptop", "all"}
			if tc.flag != "" {
				args = append(args, tc.flag)
			}
			out, errOut, code := runWithTerminalsTTY(srv, tc.tty, tc.tty, tc.tty, strings.NewReader(tc.answer), args...)
			if code != exitOK {
				t.Fatalf("exit %d: %s%s", code, out, errOut)
			}
			if tc.prompt {
				mustContain(t, "confirmation", errOut, "laptop", "Touring", "future accounts", "editor", "[y/N]")
			} else if errOut != "" {
				t.Errorf("unexpected prompt: %s", errOut)
			}
			got := calls()
			if !tc.save {
				if len(got) != 1 || got[0].method != "GET" || out != "" {
					t.Errorf("cancelled: calls %+v, output %q", got, out)
				}
				return
			}
			if len(got) != 2 || got[1].method != "PATCH" || got[1].body != `{"limited_to":null,"access_revision":"seen"}` {
				t.Errorf("unexpected calls: %+v", got)
			}
			if tc.flag == "--json" {
				if strings.TrimSpace(out) != saved {
					t.Errorf("changed JSON: %s", out)
				}
			} else {
				mustContain(t, "saved", out, "left", "Touring", "tool keys", "editor", "future accounts")
			}
		})
	}
}
