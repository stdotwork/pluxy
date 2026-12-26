package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	windowReply = `{` + addReplyBase + `,"addresses":[{"url":"http://10.77.0.1:7589","kind":"home"}],"reachable":true}`
	codeReply   = `{"code":{"id":"3f9a1c07","created_at":"2026-12-15T10:00:00Z","expires_at":"2026-12-15T10:10:00Z","computers":%,"joined":0},"join":"pxj_AAAA"}`
)

func codeFor(computers string) string { return strings.Replace(codeReply, "%", computers, 1) }

func TestDeviceAddPrintsAJoinCodeAndTheWayWithoutOne(t *testing.T) {
	srv, calls := fakeConfigCore(t, map[string]string{"POST /devices/linking": windowReply, "POST /devices/codes": codeFor("1")})
	out, errOut, code := runLogs(srv, false, "device", "add", "--for", "20m")
	if code != 0 || errOut != "" {
		t.Fatalf("device add: %d %q %q", code, out, errOut)
	}
	mustContain(t, "device add", out, "pluxy link pxj_AAAA\n", "links 1 computer until", "treat it like a password", "pluxy device code revoke 3f9a1c07",
		"without the code", "pluxy link http://10.77.0.1:7589", "pluxy device approve <match>")
	if got := calls(); len(got) != 2 || got[0].body != `{"seconds":1200}` || got[1].body != `{"seconds":1200}` && got[1].body != `{"computers":1,"seconds":1200}` {
		t.Errorf("device add sent %+v", got)
	}
}

func TestDeviceAddForManyMakesOnlyACode(t *testing.T) {
	srv, calls := fakeConfigCore(t, map[string]string{"POST /devices/linking": windowReply, "POST /devices/codes": codeFor("30")})
	out, errOut, code := runLogs(srv, false, "device", "add", "--computers", "30", "--for", "12h", "--address", "https://pluxy.example.com")
	if code != 0 || errOut != "" || strings.Contains(out, "approve") && !strings.Contains(out, "no approval") {
		t.Fatalf("device add --computers 30: %d %q %q", code, out, errOut)
	}
	mustContain(t, "device add --computers 30", out, "pluxy link pxj_AAAA\n", "links 30 computers until")
	if got := calls(); len(got) != 1 || got[0].path != "/devices/codes" || got[0].body != `{"computers":30,"seconds":43200,"address":"https://pluxy.example.com"}` {
		t.Errorf("device add --computers 30 sent %+v, want only the code asked for", got)
	}
	for _, args := range [][]string{{"--computers", "0"}, {"--for", "-1m"}} {
		if _, _, code := runLogs(srv, false, append([]string{"device", "add"}, args...)...); code != 2 {
			t.Errorf("device add %v exits %d, want 2", args, code)
		}
	}
}

func TestDeviceAddForChosenAccounts(t *testing.T) {
	limited := func(accounts string) string {
		return strings.Replace(codeFor("1"), `"joined":0`, `"joined":0,"limited_to":`+accounts, 1)
	}
	for _, c := range []struct{ accounts, sent, reply, says string }{
		{"work,play", `["work","play"]`, limited(`["play","work"]`), "a computer it links gets only play and work\n"},
		{"none", `[]`, limited(`[]`), "a computer it links gets no accounts\n"},
	} {
		srv, calls := fakeConfigCore(t, map[string]string{"POST /devices/linking": windowReply, "POST /devices/codes": c.reply})
		out, errOut, code := runLogs(srv, false, "device", "add", "--accounts", c.accounts)
		if code != 0 || errOut != "" {
			t.Fatalf("device add --accounts %s: %d %q %q", c.accounts, code, out, errOut)
		}
		mustContain(t, "device add --accounts "+c.accounts, out, c.says, "pluxy device approve <match> --accounts "+c.accounts+"\n")
		if got := calls(); len(got) != 2 || got[1].body != `{"computers":1,"limited_to":`+c.sent+`}` {
			t.Errorf("device add --accounts %s sent %+v", c.accounts, got)
		}
	}
}

func TestDeviceAddEndsACodeThatGivesMoreThanItWasAskedFor(t *testing.T) {
	srv, calls := fakeConfigCore(t, map[string]string{"POST /devices/linking": windowReply, "POST /devices/codes": codeFor("1"), "DELETE /devices/codes/3f9a1c07": ""})
	out, errOut, code := runLogs(srv, false, "device", "add", "--accounts", "work")
	if code == 0 || strings.Contains(out, "pxj_") || !strings.Contains(errOut, "older than join codes for chosen accounts") {
		t.Fatalf("device add --accounts on a pluxy that ignores them: %d %q %q", code, out, errOut)
	}
	if strings.Contains(errOut, "device approve") {
		t.Errorf("suggests choosing accounts on a home that may ignore the choice: %s", errOut)
	}
	if got := calls(); len(got) != 3 || got[2].method != http.MethodDelete || got[2].path != "/devices/codes/3f9a1c07" {
		t.Errorf("device add sent %+v, want the code for every account ended", got)
	}
}

func TestDeviceAddJSONHoldsTheCodeAndTheAddresses(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"POST /devices/linking": windowReply, "POST /devices/codes": codeFor("1")})
	out, errOut, code := runLogs(srv, false, "device", "add", "--json")
	if code != 0 || errOut != "" {
		t.Fatalf("device add --json: %d %q %q", code, out, errOut)
	}
	mustContain(t, "device add --json", out, `"open":true`, `"join":"pxj_AAAA"`, `"id":"3f9a1c07"`, `"addresses":[{"url":"http://10.77.0.1:7589","kind":"home"}]`)
}

func TestDeviceAddOnAnOlderPluxyStillTakesRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != mgmt+"/devices/linking" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			w.Write([]byte(apiError("method_not_allowed", r.URL.Path+" takes DELETE, not POST")))
			return
		}
		w.Write([]byte(windowReply))
	}))
	defer srv.Close()
	out, errOut, code := runLogs(srv, false, "device", "add")
	if code != 0 || errOut != "" || strings.Contains(out, "join code") || !strings.Contains(out, "pluxy link http://10.77.0.1:7589") {
		t.Errorf("device add on a core without join codes: %d %q %q", code, out, errOut)
	}
	if _, errOut, code := runLogs(srv, false, "device", "add", "--computers", "2"); code != 1 || !strings.Contains(errOut, "older than join codes") {
		t.Errorf("device add --computers 2 on a core without join codes: %d %q, want an error that says so", code, errOut)
	}
	if _, errOut, code := runLogs(srv, false, "device", "add", "--accounts", "none"); code != 1 || strings.Contains(errOut, "pluxy device add") {
		t.Errorf("device add --accounts none must not suggest starting over without the limit: %d %q", code, errOut)
	}
}

func TestDeviceListShowsCodesAndWhoJoinedWithWhich(t *testing.T) {
	const reply = `{"linking":{"open":false},"requests":[],"accounts":[],
		"codes":[{"id":"3f9a1c07","created_at":"2026-12-15T10:00:00Z","expires_at":"2026-12-15T10:10:00Z","computers":30,"joined":1}],
		"devices":[{"id":"0123456789abcdef0123456789abcdef","name":"runner-1","os":"linux","version":"1","match":"","code":"3f9a1c07","linked_at":"2026-12-15T10:01:00Z","online":true}]}`
	srv, _ := fakeConfigCore(t, map[string]string{"GET /devices": reply})
	out, errOut, code := runLogs(srv, false, "device", "list")
	if code != 0 || errOut != "" {
		t.Fatalf("device list: %d %q %q", code, out, errOut)
	}
	mustContain(t, "device list", out, "join code 3f9a1c07 links computers until", "1 of 30 joined", "pluxy device code revoke 3f9a1c07", "JOIN CODE")
	if rows := strings.Split(strings.TrimSpace(out), "\n"); !strings.HasSuffix(strings.TrimSpace(rows[len(rows)-1]), "3f9a1c07") {
		t.Errorf("the device's row does not end with its code:\n%s", out)
	}
}

func runLinkStdin(srv *httptest.Server, stdin string, args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}, false)
	return out.String(), errOut.String(), code
}

func TestLinkReadsAJoinCodeFromStandardInput(t *testing.T) {
	const linked = `{"state":"linked","core_id":"a","name":"n","home":{"core_id":"h","name":"server-x","address":"http://10.77.0.1:7589"}}`
	srv, calls := fakeConfigCore(t, map[string]string{"POST /link": linked, "GET /accounts": `{"accounts":[]}`})
	out, errOut, code := runLinkStdin(srv, "pxj_AAAA\n", "link", "-")
	if code != 0 || errOut != "" || !strings.Contains(out, "linked to your home, server-x") || strings.Contains(out, "pxj_") {
		t.Errorf("link - with a code: %d %q %q", code, out, errOut)
	}
	if got := calls(); len(got) != 2 || !strings.Contains(got[0].body, `"address":"pxj_AAAA"`) {
		t.Errorf("link - sent %+v", got)
	}
	if _, errOut, code := runLinkStdin(srv, "", "link", "-"); code != 2 || !strings.Contains(errOut, "had none") {
		t.Errorf("link - with nothing on standard input: %d %q", code, errOut)
	}
}
