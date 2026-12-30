package main

import (
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

const switchedByCode = `{"state":"linked","name":"laptop","connection":"connecting",` + otherHome + `}`
const switchable = `{"state":"linked","name":"laptop","connection":"offline","switch_revision":"first","switch_with_code":true,"usage_pending":2,` + askedHome + `}`

func TestLinkSwitchAsksBeforeReplacingTheDisconnectedHome(t *testing.T) {
	for _, answer := range []string{"", "no", "yes"} {
		srv, calls := fakeConfigCore(t, map[string]string{"GET /link": switchable, "POST /link/switch/first": switchedByCode})
		in := strings.NewReader("pxj_AAAA\n" + answer + "\n")
		out, errOut, code := runWithTerminalsTTY(srv, false, false, true, in, "link", "switch", "-")
		got := calls()
		if code != exitOK || strings.Contains(out+errOut, "pxj_AAAA") {
			t.Fatalf("answer %q: exit %d, out %q, err %q", answer, code, out, errOut)
		}
		mustContain(t, "prompt", errOut, "server", "accounts", "tool keys", "usage", "2 records", "[y/N]")
		if answer != "yes" {
			if len(got) != 1 || got[0].method != "GET" || out != "" {
				t.Errorf("answer %q: %d calls, output %q", answer, len(got), out)
			}
			continue
		}
		if len(got) != 2 || got[0].method != "GET" || got[0].path != "/link" || got[1].method != "POST" || got[1].path != "/link/switch/first" || got[1].body != `{"address":"pxj_AAAA"}` {
			t.Fatalf("want a status check and one switch with the supplied code, got %d calls", len(got))
		}
		mustContain(t, "result", out, "attic", "tool keys", "usage", "stay")
	}
}

func TestLinkSwitchRequiresConsentAndSupport(t *testing.T) {
	for _, tc := range []struct {
		name, status, input, want string
		yes                       bool
	}{
		{"no consent", switchable, "pxj_AAAA\nyes", "--yes", false},
		{"no link", `{"state":"none"}`, "pxj_AAAA", "pluxy link -", true},
		{"online", strings.Replace(switchable, "offline", "online", 1), "pxj_AAAA", "online", true},
		{"older core", strings.Replace(switchable, `"switch_with_code":true,`, "", 1), "pxj_AAAA", "update", true},
		{"no revision", strings.Replace(switchable, `"switch_revision":"first",`, "", 1), "pxj_AAAA", "pluxy link status", true},
		{"address", switchable, "http://192.168.1.30:7589", "join code", true},
		{"empty", switchable, "", "join code", true},
		{"different command", switchable, "pluxy link switch pxj_AAAA", "join code", true},
		{"extra flag", switchable, "pluxy link pxj_AAAA --yes", "join code", true},
		{"expansion", switchable, "pluxy link pxj_AAAA$(echo bad)", "join code", true},
		{"second command", switchable, "pxj_AAAA; echo bad", "join code", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{"GET /link": {ok(tc.status)}})
			args := []string{"link", "switch", "-"}
			if tc.yes {
				args = append(args, "--yes")
			}
			out, errOut, code := runLinkStdin(srv, tc.input, args...)
			if code == exitOK || out != "" || !strings.Contains(errOut, tc.want) || strings.Contains(errOut, "pxj_AAAA") || !slices.Equal(calls(), []string{"GET /link"}) {
				t.Errorf("exit %d after %v: %q %q", code, calls(), out, errOut)
			}
		})
	}
}

func TestLinkSwitchNeverUnlinksOrRetries(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply cannedReply
		code  int
	}{
		{"reconnected", cannedReply{http.StatusConflict, apiError("conflict", "the connection to your home changed")}, exitChange},
		{"used", cannedReply{http.StatusConflict, apiError("code_ended", "your home says: this join code linked every computer it was made for: make another on your home with pluxy device add")}, exitChange},
		{"refused connection", cannedReply{http.StatusBadGateway, apiError("home_not_running", "your home is not running")}, exitFailed},
		{"lost reply", cannedReply{}, exitUnreachable},
		{"missing home", ok(`{"state":"linked"}`), exitFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{"GET /link": {ok(switchable)}, "POST /link/switch/first": {tc.reply}})
			out, errOut, code := runLogs(srv, false, "link", "switch", "pxj_AAAA", "--yes")
			if tc.name == "refused connection" {
				mustContain(t, tc.name, errOut, "new home", "still linked to your old home")
			}
			if tc.name == "used" {
				mustContain(t, "used code", errOut, "join code", "pluxy device add --accounts", "new home")
				if strings.Count(errOut, "pluxy device add") != 1 {
					t.Errorf("expected one instruction to make a new code, got %q", errOut)
				}
			}
			if code != tc.code || out != "" || !strings.Contains(errOut, "pluxy link status") || strings.Contains(errOut, "pxj_AAAA") || !slices.Equal(calls(), []string{"GET /link", "POST /link/switch/first"}) {
				t.Errorf("exit %d after %v: %q %q", code, calls(), out, errOut)
			}
		})
	}
}

func TestLinkSwitchJSON(t *testing.T) {
	srv, _ := fakeConfigCore(t, map[string]string{"GET /link": switchable, "POST /link/switch/first": switchedByCode})
	out, errOut, code := runLinkStdin(srv, "pxj_AAAA\n", "link", "switch", "-", "--yes", "--json")
	if code != exitOK || strings.TrimSpace(out) != switchedByCode || errOut != "" {
		t.Errorf("exit %d, out %q, err %q", code, out, errOut)
	}
}

func TestLinkSwitchKeepsCodesOutOfUsageErrors(t *testing.T) {
	srv, calls := fakeConfigCore(t, nil)
	for _, args := range [][]string{
		{"link", "switch", "-", "pxj_AAAA"},
		{"link", "switch", "-", "--yes=pxj_AAAA"},
		{"link", "--json", "switch", "pxj_AAAA"},
		{"link", "--no-wait=pxj_AAAA"},
	} {
		_, errOut, code := runLogs(srv, false, args...)
		if code != exitUsage || strings.Contains(errOut, "pxj_AAAA") || len(calls()) != 0 {
			t.Errorf("unexpected argument: exit %d, err %q", code, errOut)
		}
	}
	for _, args := range [][]string{{"link", "switch", "pxj_AAAA"}, {"link", "pxj_AAAA"}} {
		cmd, pos := find(args)
		if strings.Contains(showJSONCommand(cmd, pos), "pxj_AAAA") {
			t.Error("a suggested command would repeat the code")
		}
	}
}

func TestLinkStatusOffersSwitchOnlyWhenSupported(t *testing.T) {
	for _, status := range []string{switchable, strings.Replace(switchable, "true", "false", 1), linkedHere} {
		srv, _ := fakeConfigCore(t, map[string]string{"GET /link": status})
		for _, terminal := range []bool{false, true} {
			if terminal {
				onTerminal(t, 80)
			}
			out, errOut, code := runLogs(srv, terminal, "link", "status")
			if code != exitOK || errOut != "" || strings.Contains(out, "pluxy link switch -") != (status == switchable) {
				t.Errorf("terminal %t, exit %d, out %q, err %q", terminal, code, out, errOut)
			}
		}
	}
}

func TestLinkSwitchRefusesToReadACodeWithoutPrivacy(t *testing.T) {
	srv, calls := scriptedCore(t, map[string][]cannedReply{"GET /link": {ok(switchable)}})
	fakeNoEcho(t, func(*os.File) (func() error, error) { return nil, errors.New("cannot hide") })
	reader := &countingReader{r: strings.NewReader("pxj_AAAA\nyes\n")}
	in := terminalStdin{Reader: reader, term: os.Stdin}
	_, errOut, code := runWithTerminalsTTY(srv, false, false, true, in, "link", "switch", "-")
	if code != exitUsage || reader.n.Load() != 0 || !strings.Contains(errOut, "cannot hide") || !slices.Equal(calls(), []string{"GET /link"}) {
		t.Errorf("exit %d after %v, read %d bytes: %q", code, calls(), reader.n.Load(), errOut)
	}
}

func TestLinkConflictUsesTheCurrentLinksCapabilities(t *testing.T) {
	older := strings.Replace(switchable, `"switch_with_code":true,`, "", 1)
	for _, tc := range []struct{ name, target, link, want string }{
		{"old code", "pxj_AAAA", older, "update the core"},
		{"old address", "http://192.168.1.30:7589", older, "update the core"},
		{"new code", "pxj_AAAA", switchable, "pluxy link switch -"},
		{"reconnected", "pxj_AAAA", linkedHere, "online"},
		{"standalone", "http://192.168.1.30:7589", `{"state":"none"}`, "address is this pluxy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			why := "already linked; run pluxy unlink first"
			if tc.name == "standalone" {
				why = "that address is this pluxy"
			}
			srv, calls := scriptedCore(t, map[string][]cannedReply{
				"POST /link": {{http.StatusConflict, apiError("conflict", why)}},
				"GET /link":  {ok(tc.link)},
			})
			out, errOut, code := runLogs(srv, false, "link", tc.target)
			if code != exitChange || out != "" || strings.Contains(errOut, "pluxy unlink") || strings.Contains(errOut, "pxj_AAAA") || !slices.Equal(calls(), []string{"POST /link", "GET /link"}) {
				t.Errorf("exit %d after %v: %q %q", code, calls(), out, errOut)
			}
			mustContain(t, "link refused", errOut, tc.want)
		})
	}
}

func TestLinkSwitchMissingFieldSuggestsReadingStatus(t *testing.T) {
	srv, calls := scriptedCore(t, map[string][]cannedReply{"GET /link": {ok(switchable)}, "POST /link/switch/first": {ok(switchedByCode)}})
	out, errOut, code := runLinkStdin(srv, "pxj_AAAA\n", "link", "switch", "-", "--yes", "--json", "--fields", "home.address.url")
	if code != exitUsage || out != "" || !strings.Contains(errOut, "pluxy link status --json") || strings.Contains(errOut, "pluxy link switch") || strings.Contains(errOut, "pxj_AAAA") || !slices.Equal(calls(), []string{"GET /link", "POST /link/switch/first"}) {
		t.Errorf("exit %d after %v: %q %q", code, calls(), out, errOut)
	}
}

func TestLinkSwitchAcceptsThePrintedCommandAsInput(t *testing.T) {
	srv, calls := fakeConfigCore(t, map[string]string{"GET /link": switchable, "POST /link/switch/first": switchedByCode})
	out, errOut, code := runLinkStdin(srv, "pluxy link pxj_A-z_01\r\n", "link", "switch", "-", "--yes")
	got := calls()
	if code != exitOK || !strings.Contains(out, "attic") || strings.Contains(out+errOut, "pxj_A-z_01") || len(got) != 2 || got[1].body != `{"address":"pxj_A-z_01"}` {
		t.Errorf("exit %d after %d calls: %q %q", code, len(got), out, errOut)
	}
}
