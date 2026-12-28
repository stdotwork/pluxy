package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDeviceAccountsChoosesWhatADeviceGets(t *testing.T) {
	const devices = `{"linking":{"open":false},"devices":[{"id":"dev1","name":"laptop"}],"requests":[],"accounts":[]}`
	const limited = `{"device":{"id":"dev1","name":"laptop","online":false,"limited_to":["claude-work"]},` +
		`"keys":[{"id":"openai-1","name":"private key","extension":"pluxy/openai-compatible","why":"an API key does not expire"}]}`
	for _, c := range []struct {
		choice, sent, reply string
		says                []string
	}{
		{"claude-work,codex-work", `{"limited_to":["claude-work","codex-work"]}`, limited,
			[]string{"laptop gets only claude-work", "offline now", "openai-1", "an API key does not expire"}},
		{"none", `{"limited_to":[]}`, `{"device":{"id":"dev1","name":"laptop","online":true,"limited_to":[]},"keys":[]}`, []string{"laptop gets no accounts"}},
		{"all", `{"limited_to":null}`, `{"device":{"id":"dev1","name":"laptop","online":true},"keys":[]}`, []string{"laptop gets every account"}},
	} {
		srv, calls := fakeConfigCore(t, map[string]string{"GET /devices": devices, "PATCH /devices/dev1": c.reply})
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
		}
		var out, errOut bytes.Buffer
		if code := runCLI([]string{"device", "accounts", "laptop", c.choice}, &out, &errOut, env); code != 0 {
			t.Fatalf("%s: exit %d\n%s%s", c.choice, code, &out, &errOut)
		}
		all := calls()
		if last := all[len(all)-1]; last.method != "PATCH" || last.body != c.sent {
			t.Errorf("%s sends %s %s, want PATCH %s", c.choice, last.method, last.body, c.sent)
		}
		for _, want := range c.says {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: the output lacks %q:\n%s", c.choice, want, &out)
			}
		}
	}
}

func TestEmptyDeviceAccountsNeverOpensOrApproves(t *testing.T) {
	for _, args := range [][]string{
		{"add", "--accounts="}, {"add", "--accounts=,"}, {"add", "--accounts=work, "},
		{"approve", "desk", "--accounts", ""}, {"approve", "desk", "--accounts=  "},
	} {
		srv, calls := fakeConfigCore(t, map[string]string{
			"GET /devices":                      `{"requests":[{"id":"r1","name":"desk","limited_to":null}]}`,
			"POST /devices/requests/r1/approve": `{"device":{"id":"c1","name":"desk"}}`,
			"POST /devices/linking":             windowReply, "POST /devices/codes": codeFor("1"),
		})
		_, errOut, code := runLogs(srv, false, append([]string{"device"}, args...)...)
		if code != 2 || !strings.Contains(errOut, "all, none or account IDs") || len(calls()) != 0 {
			t.Errorf("device %q: exit %d, %d calls, %s", args, code, len(calls()), errOut)
		}
	}
}

func TestDeviceApprovalShowsAndRespectsTheChoice(t *testing.T) {
	const old = `{"requests":[{"id":"r1","name":"desk","match":"amber-otter-maple"}]}`
	const current = `{"requests":[{"id":"r1","name":"desk","match":"amber-otter-maple","limited_to":null}]}`
	const replaced = `{"requests":[{"id":"r1","name":"desk","match":"amber-otter-maple","replaces":"studio","limited_to":["work"]}]}`
	const all = `{"device":{"id":"c1","name":"desk","match":"amber-otter-maple"}}`
	for _, c := range []struct{ devices, choice, sent, reply, says string }{
		{old, "", "", all, "desk is linked"},
		{current, "none", `{"limited_to":[]}`, `{"device":{"id":"c1","name":"desk","limited_to":[]}}`, "desk gets no accounts"},
		{replaced, "", "", `{"device":{"id":"c1","name":"desk","limited_to":["work"]}}`, "desk gets only work"},
		{replaced, "all", `{"limited_to":null}`, all, "desk gets every account this pluxy lends"},
	} {
		srv, calls := fakeConfigCore(t, map[string]string{"GET /devices": c.devices, "POST /devices/requests/r1/approve": c.reply})
		args := []string{"device", "approve", "amber-otter-maple"}
		if c.choice != "" {
			args = append(args, "--accounts", c.choice)
		}
		out, errOut, code := runLogs(srv, false, args...)
		if got := calls(); code != 0 || len(got) != 2 || got[1].method != "POST" || got[1].body != c.sent || !strings.Contains(out, c.says) {
			t.Errorf("%v: exit %d, calls %+v, %s%s", args, code, got, out, errOut)
		}
	}
	srv, calls := fakeConfigCore(t, map[string]string{"GET /devices": old, "POST /devices/requests/r1/approve": all})
	if _, errOut, code := runLogs(srv, false, "device", "approve", "desk", "--accounts", "work"); code != 1 || !strings.Contains(errOut, "nothing was approved") || len(calls()) != 1 {
		t.Errorf("unconfirmed support for account choices: exit %d, %d calls, %s", code, len(calls()), errOut)
	}
}

func TestDeviceApprovalPinsTheGroupItShows(t *testing.T) {
	const old = `{"requests":[{"id":"r1","name":"desk","limited_to":null}],"devices":[{"name":"other","group":"Studio"}]}`
	const current = `{"requests":[{"id":"r1","name":"desk","limited_to":null}],"approval_groups":[{"name":"Studio","revision":"seen","limited_to":["work"],"client_key_ids":["build"]}]}`
	for _, c := range []struct {
		devices string
		args    []string
		code    int
		want    string
	}{
		{current, []string{"--group", "Studio", "--yes"}, 0, "Studio"},
		{current, []string{"--group", "Studio"}, 2, "--yes"},
		{current, []string{"--group", "Studio", "--accounts", "none"}, 2, "either"},
		{current, []string{"--group="}, 2, "group name"},
		{old, []string{"--group", "Studio", "--yes"}, 1, "Update"},
		{current, []string{"--group", "missing", "--yes"}, 1, "missing"},
	} {
		srv, calls := fakeConfigCore(t, map[string]string{"GET /devices": c.devices, "POST /devices/requests/r1/approve": `{"device":{"name":"desk","group":"Studio","limited_to":["work"],"client_key_ids":["build"]}}`})
		out, errOut, code := runLogs(srv, false, append([]string{"device", "approve", "desk"}, c.args...)...)
		got := calls()
		if code != c.code || !strings.Contains(out+errOut, c.want) || code != 0 && len(got) > 1 {
			t.Errorf("%v: exit %d, calls %+v, %s%s", c.args, code, got, out, errOut)
		}
		if code == 0 && (len(got) != 2 || got[1].body != `{"group_revision":"seen"}` || !strings.Contains(out, "work") || !strings.Contains(out, "build")) {
			t.Errorf("group approval: %+v, %s", got, out)
		}
	}
}

func TestDeviceAccountsStopsIfTheChosenDeviceChanged(t *testing.T) {
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + mgmt + "/devices":
			w.Write([]byte(`{"devices":[{"id":"desk","name":"desk","access_revision":"other"},{"id":"dev1","name":"laptop","access_revision":"seen"}]}`))
		case "PATCH " + mgmt + "/devices/dev1":
			body, _ := io.ReadAll(r.Body)
			if writes.Add(1) != 1 || string(body) != `{"limited_to":null,"access_revision":"seen"}` {
				t.Errorf("unexpected write: %s", body)
			}
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(apiError("conflict", "this computer or its access changed")))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	out, errOut, code := runLogs(srv, false, "device", "accounts", "laptop", "all")
	if code != exitChange || out != "" || !strings.Contains(errOut, "this computer or its access changed") {
		t.Fatalf("device accounts: exit %d, %s%s", code, out, errOut)
	}
}

func TestDeviceGroupUsesRevisionsOfferedByTheHome(t *testing.T) {
	const devices = `"devices":[{"id":"a","name":"desk","group":"work","access_revision":"desk-seen"},{"id":"b","name":"laptop","access_revision":"laptop-seen"},{"id":"c","name":"other","access_revision":"other"}]`
	for _, c := range []struct{ offers, want string }{
		{`"group_access_revisions":true,"group_revisions":{"work":"seen"},`, `"access_revisions":{"a":"desk-seen","b":"laptop-seen"},"group_revision":"seen",`},
		{`"group_revisions":{"work":"seen"},`, `"group_revision":"seen",`},
		{"", ""},
	} {
		srv, calls := fakeConfigCore(t, map[string]string{
			"GET /devices": "{" + c.offers + devices + "}", "PUT /devices/group": `{"changed":[]}`,
		})
		_, errOut, code := runLogs(srv, false, "device", "group", "work", "desk,laptop", "all")
		want := "{" + c.want + `"name":"work","devices":["a","b"],"limited_to":null}`
		if got := calls(); code != 0 || len(got) != 2 || got[1].body != want {
			t.Errorf("device group: exit %d, calls %+v, %s, want PUT %s", code, got, errOut, want)
		}
	}
}
