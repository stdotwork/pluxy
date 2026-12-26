package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/toolenv"
	"github.com/stdotwork/pluxy/management"
)

type listenEnv struct {
	c    *Core
	h    http.Handler
	ln   *fakeListeners
	path string
	addr string
}

func openFakeListeners(t *testing.T) (*fakeListeners, string) {
	t.Helper()
	l := newFakeListeners(t, "")
	addr := l.reserve(t, "127.0.0.1")
	l.addrs = []string{addr}
	return l, addr
}

func startListenEnv(t *testing.T, configure func(addr string) string) *listenEnv {
	t.Helper()
	ln, addr := openFakeListeners(t)
	cfg := fmt.Sprintf(`{"listen":%q,"client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`, addr)
	if configure != nil {
		cfg = configure(addr)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, cfg)
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	e := &listenEnv{c: c, h: c.Management(), ln: ln, path: path, addr: addr}
	c.SetListeners(e.ln)
	c.SetCanRestart(true)
	c.SetListenAddr(addr)
	return e
}

func (e *listenEnv) settings(t *testing.T) management.Settings {
	t.Helper()
	rec := manageCall(t, e.h, http.MethodGet, "/settings", "")
	var s management.Settings
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
		t.Fatalf("GET /settings = %d %s", rec.Code, rec.Body)
	}
	return s
}

func (e *listenEnv) status(t *testing.T) management.Status {
	t.Helper()
	rec := manageCall(t, e.h, http.MethodGet, "/status", "")
	var s management.Status
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
		t.Fatalf("GET /status = %d %s", rec.Code, rec.Body)
	}
	return s
}

func TestStatusSaysWhetherPluxyStartsWithTheComputer(t *testing.T) {
	e := startListenEnv(t, nil)
	if body := manageCall(t, e.h, http.MethodGet, "/status", "").Body.String(); strings.Contains(body, "starts_with_computer") || strings.Contains(body, "service_command") {
		t.Errorf("before core knows: %s", body)
	}
	e.c.SetStartsWithComputer(false, "pluxy stop && pluxy service install", nil)
	if st := e.status(t); st.StartsWithComputer == nil || *st.StartsWithComputer || st.ServiceCommand != "pluxy stop && pluxy service install" {
		t.Errorf("started by hand: %+v %q", st.StartsWithComputer, st.ServiceCommand)
	}
	e.c.SetStartsWithComputer(true, "", nil)
	if st := e.status(t); st.StartsWithComputer == nil || !*st.StartsWithComputer || st.ServiceCommand != "" {
		t.Errorf("run by the service: %+v %q", st.StartsWithComputer, st.ServiceCommand)
	}
}

func TestStartWithTheComputerIsSwitchedOverTheAPI(t *testing.T) {
	e := startListenEnv(t, nil)
	put := func(body string) (int, string) {
		rec := manageCall(t, e.h, http.MethodPut, "/start-with-computer", body)
		return rec.Code, rec.Body.String()
	}
	e.c.SetStartsWithComputer(false, "", nil)
	if code, body := put(`{"on":true}`); code != http.StatusConflict || e.status(t).CanStartWith {
		t.Errorf("a pluxy that cannot change it: %d %s", code, body)
	}
	var asked []bool
	e.c.SetStartsWithComputer(false, "", func(_ context.Context, on bool) error {
		asked = append(asked, on)
		if !on {
			return errors.New("no service manager")
		}
		return nil
	})
	if code, body := put(`{"on":true}`); code != http.StatusOK || !e.status(t).CanStartWith {
		t.Errorf("turning it on: %d %s", code, body)
	}
	if code, body := put(`{"on":false}`); code != http.StatusUnprocessableEntity || !strings.Contains(body, "no service manager") {
		t.Errorf("a refusal: %d %s", code, body)
	}
	if !slices.Equal(asked, []bool{true, false}) {
		t.Errorf("asked %v", asked)
	}
}

func (e *listenEnv) setListen(t *testing.T, addr string) (int, string) {
	t.Helper()
	rec := manageCall(t, e.h, http.MethodPatch, "/settings", fmt.Sprintf(`{"listen":%q}`, addr))
	return rec.Code, rec.Body.String()
}

func TestListenChangeAppliesWithoutARestartWhereCoreOwnsItsListener(t *testing.T) {
	e := startListenEnv(t, nil)
	next := e.ln.reserve(t, "127.0.0.1")

	if code, body := e.setListen(t, next); code != http.StatusOK {
		t.Fatalf("PATCH listen = %d %s", code, body)
	}
	s := e.settings(t)
	if s.Listen != next || s.ListenAfterRestart != "" {
		t.Errorf("settings: listen %q, after restart %q; want %q now and nothing waiting", s.Listen, s.ListenAfterRestart, next)
	}
	if st := e.status(t); st.Listen != next || st.ListenAfterRestart != "" || !st.CanRestart {
		t.Errorf("status: listen %q, after restart %q, can restart %v", st.Listen, st.ListenAfterRestart, st.CanRestart)
	}
	if got := e.ln.Addrs(); !slices.Equal(got, []string{next}) {
		t.Errorf("core answers on %v, want only %s", got, next)
	}
	if e.ln.holds(e.addr) {
		t.Errorf("the old address %s is still held after the change", e.addr)
	}
	if b, _ := os.ReadFile(e.path); !strings.Contains(string(b), `"listen":"`+next+`"`) && !strings.Contains(string(b), `"listen": "`+next+`"`) {
		t.Errorf("the file does not hold the new address:\n%s", b)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get("http://" + next)
	if err != nil {
		t.Fatalf("nothing answers on the new address: %v", err)
	}
	resp.Body.Close()

	again := e.ln.reserve(t, "127.0.0.1")
	if code, body := e.setListen(t, again); code != http.StatusOK {
		t.Fatalf("second PATCH listen = %d %s", code, body)
	}
	if got := e.ln.Addrs(); !slices.Equal(got, []string{again}) {
		t.Errorf("after a second change core answers on %v, want only %s", got, again)
	}
}

func TestSettingsKeepApplyingAfterAListenChangeToAnotherHost(t *testing.T) {
	e := startListenEnv(t, nil)
	next := e.ln.reserve(t, "0.0.0.0")
	if code, body := e.setListen(t, next); code != http.StatusOK {
		t.Fatalf("PATCH listen = %d %s", code, body)
	}
	rec := manageCall(t, e.h, http.MethodPatch, "/settings", `{"packages":{"update_check":true}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH after the listen change = %d %s", rec.Code, rec.Body)
	}
	if s := e.settings(t); s.Listen != next || !s.Packages.UpdateCheck {
		t.Errorf("settings: listen %q, packages.update_check %v; want %q and true", s.Listen, s.Packages.UpdateCheck, next)
	}
	var doc management.Config
	if rec := manageCall(t, e.h, http.MethodGet, "/config", ""); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
		t.Fatalf("GET /config = %d %s", rec.Code, rec.Body)
	}
	content, _ := json.Marshal(map[string]string{"content": doc.Content})
	if rec := manageCall(t, e.h, http.MethodPost, "/config/validate", string(content)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"valid":true`) {
		t.Errorf("validating the file as it is = %d %s", rec.Code, rec.Body)
	}
}

func TestListenChangeWaitsForARestartWhereCoreCannotRebind(t *testing.T) {
	t.Run("same port, other host, where the system cannot swap", func(t *testing.T) {
		e := startListenEnv(t, nil)
		e.ln.noSwap = errors.ErrUnsupported
		want := "0.0.0.0:" + portOf(e.addr)
		if code, body := e.setListen(t, want); code != http.StatusOK {
			t.Fatalf("PATCH listen = %d %s", code, body)
		}
		s := e.settings(t)
		if s.Listen != e.addr || s.ListenAfterRestart != want || !s.CanRestart {
			t.Errorf("settings: listen %q, after restart %q, can restart %v", s.Listen, s.ListenAfterRestart, s.CanRestart)
		}
		if len(e.ln.listened()) != 0 {
			t.Errorf("core opened %v for a change it cannot apply live", e.ln.listened())
		}
	})
	t.Run("a listener another program handed over", func(t *testing.T) {
		e := startListenEnv(t, nil)
		e.c.SetInheritedListen(true)
		e.c.SetCanRestart(false)
		next := freeLoopbackAddr(t)
		if code, body := e.setListen(t, next); code != http.StatusOK {
			t.Fatalf("PATCH listen = %d %s", code, body)
		}
		s := e.settings(t)
		if s.Listen != e.addr || s.ListenAfterRestart != next {
			t.Errorf("settings: listen %q, after restart %q; want %q and %q", s.Listen, s.ListenAfterRestart, e.addr, next)
		}
		if st := e.status(t); st.Listen != e.addr || st.ListenAfterRestart != next || st.CanRestart {
			t.Errorf("status: listen %q, after restart %q, can restart %v; want %q, %q, false", st.Listen, st.ListenAfterRestart, st.CanRestart, e.addr, next)
		}
		if len(e.ln.listened()) != 0 {
			t.Errorf("core opened %v on an inherited listener", e.ln.listened())
		}
	})
}

func TestListenChangeToAnotherHostOnTheSamePortAppliesLive(t *testing.T) {
	e := startListenEnv(t, nil)
	port := portOf(e.addr)
	for _, want := range []string{"0.0.0.0:" + port, "127.0.0.1:" + port} {
		if code, body := e.setListen(t, want); code != http.StatusOK {
			t.Fatalf("PATCH listen %s = %d %s", want, code, body)
		}
		if s := e.settings(t); s.Listen != want || s.ListenAfterRestart != "" {
			t.Errorf("settings: listen %q, after restart %q; want %q now", s.Listen, s.ListenAfterRestart, want)
		}
		if got := e.ln.Addrs(); len(got) != 1 || !sameAddress(got[0], want) {
			t.Errorf("core answers on %v, want only %s", got, want)
		}
	}
}

func TestListenChangeOnTheSamePortThatFailsKeepsTheOldAddress(t *testing.T) {
	t.Run("the new address is taken", func(t *testing.T) {
		e := startListenEnv(t, nil)
		e.ln.refuse = errors.New("address already in use")
		if code, body := e.setListen(t, "0.0.0.0:"+portOf(e.addr)); code != http.StatusConflict || !strings.Contains(body, "cannot listen on") {
			t.Fatalf("PATCH listen = %d %s, want 409", code, body)
		}
		if s := e.settings(t); s.Listen != e.addr || s.ListenAfterRestart != "" {
			t.Errorf("settings: listen %q, after restart %q", s.Listen, s.ListenAfterRestart)
		}
	})
	t.Run("the file write is refused", func(t *testing.T) {
		e := startListenEnv(t, nil)
		body := fmt.Sprintf(`{"listen":"0.0.0.0:%s","base_hash":"not-the-file"}`, portOf(e.addr))
		if rec := manageCall(t, e.h, http.MethodPatch, "/settings", body); rec.Code != http.StatusConflict {
			t.Fatalf("PATCH with a stale hash = %d %s, want 409", rec.Code, rec.Body)
		}
		if got := e.ln.Addrs(); !slices.Equal(got, []string{e.addr}) {
			t.Errorf("core answers on %v, want only %s", got, e.addr)
		}
	})
}

func TestListenChangeToAPortAnotherProgramHoldsIsRefusedAndChangesNothing(t *testing.T) {
	e := startListenEnv(t, nil)
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	before, _ := os.ReadFile(e.path)
	code, body := e.setListen(t, held.Addr().String())
	if code != http.StatusConflict || !strings.Contains(body, "cannot listen on") {
		t.Fatalf("PATCH listen on a held port = %d %s, want 409 conflict", code, body)
	}
	after, _ := os.ReadFile(e.path)
	if string(before) != string(after) {
		t.Errorf("the file changed:\n%s", after)
	}
	if s := e.settings(t); s.Listen != e.addr || s.ListenAfterRestart != "" {
		t.Errorf("settings: listen %q, after restart %q", s.Listen, s.ListenAfterRestart)
	}
}

func TestListenChangeThatTheFileWriteRefusesLeavesNothingOpen(t *testing.T) {
	e := startListenEnv(t, nil)
	next := e.ln.reserve(t, "127.0.0.1")
	rec := manageCall(t, e.h, http.MethodPatch, "/settings", fmt.Sprintf(`{"listen":%q,"base_hash":"not-the-file"}`, next))
	if rec.Code != http.StatusConflict {
		t.Fatalf("PATCH with a stale hash = %d %s, want 409", rec.Code, rec.Body)
	}
	if got := e.ln.Addrs(); !slices.Equal(got, []string{e.addr}) {
		t.Errorf("core answers on %v, want only %s", got, e.addr)
	}
	if e.c.takenAddress(next) {
		t.Errorf("%s is still marked as taken", next)
	}
	if s := e.settings(t); s.Listen != e.addr || s.ListenAfterRestart != "" {
		t.Errorf("settings: listen %q, after restart %q", s.Listen, s.ListenAfterRestart)
	}
}

func TestListenChangeReportsToolsThatStillPointAtTheOldAddress(t *testing.T) {
	home := connectHome(t)
	ln, addr := openFakeListeners(t)
	writeTestFile(t, filepath.Join(home, ".config", "opencode", "opencode.json"),
		`{"provider": {"pluxy": {"npm": "@ai-sdk/openai-compatible", "options": {"baseURL": "http://`+addr+`/v1", "apiKey": "k"}, "models": {"m": {"name": "m"}}}}, "model": "pluxy/m"}`)
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, fmt.Sprintf(`{"listen":%q,"client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`, addr))
	writeTestFile(t, filepath.Join(StateDir(path), setupFileName), `{"format": 0, "first_run": false, "scanned_at": "2026-11-20T00:00:00Z", "found": {"clients": [{"id": "opencode", "name": "OpenCode", "installed": true, "config": "~/.config/opencode/opencode.jsonc", "state": "`+management.ClientStateConfigured+`"}], "sign_ins": [], "imports": [], "core": {"listen": "`+addr+`", "reachable_from_network": false}}}`)
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	installClientTools(t, c.Management(), "opencode")
	t.Setenv("PATH", t.TempDir())
	e := &listenEnv{c: c, h: c.Management(), ln: ln, path: path, addr: addr}
	c.SetListeners(e.ln)
	c.SetListenAddr(addr)

	if s := e.settings(t); len(s.StaleClients) != 0 {
		t.Fatalf("before the change %v point at an old address", s.StaleClients)
	}
	next := e.ln.reserve(t, "127.0.0.1")
	if code, body := e.setListen(t, next); code != http.StatusOK {
		t.Fatalf("PATCH listen = %d %s", code, body)
	}
	var stale []string
	for _, c := range e.settings(t).StaleClients {
		stale = append(stale, c.ID)
	}
	if !slices.Equal(stale, []string{"opencode"}) {
		t.Errorf("tools still pointing at the old address: %v, want [opencode]", stale)
	}
}

func TestRestartAsksForARestartOnlyWhereCoreCanBeRestarted(t *testing.T) {
	e := startListenEnv(t, nil)
	e.c.SetCanRestart(false)
	if rec := manageCall(t, e.h, http.MethodPost, "/restart", ""); rec.Code != http.StatusConflict {
		t.Fatalf("POST /restart on a core another program runs = %d %s, want 409", rec.Code, rec.Body)
	}
	select {
	case <-e.c.RestartAsked():
		t.Fatal("a refused restart was still asked for")
	default:
	}

	e.c.SetCanRestart(true)
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	e.c.SetInheritedListen(true)
	if code, _ := e.setListen(t, held.Addr().String()); code != http.StatusOK {
		t.Fatalf("PATCH listen = %d", code)
	}
	if rec := manageCall(t, e.h, http.MethodPost, "/restart", ""); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "cannot listen on") {
		t.Fatalf("POST /restart onto a held port = %d %s, want 422 refused", rec.Code, rec.Body)
	}

	free := "127.0.0.1:0"
	if code, _ := e.setListen(t, free); code != http.StatusOK {
		t.Fatalf("PATCH listen = %d", code)
	}
	rec := manageCall(t, e.h, http.MethodPost, "/restart", "")
	var reply management.RestartReply
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || !reply.Restarting || reply.Listen != free {
		t.Fatalf("POST /restart = %d %s, want 202 restarting on %s", rec.Code, rec.Body, free)
	}
	select {
	case <-e.c.RestartAsked():
	case <-time.After(time.Second):
		t.Fatal("core did not ask for a restart")
	}
}

func TestListenChangeReportsT3CodeAndConnectingAgainFollowsTheAddress(t *testing.T) {
	home := setTestHome(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("T3CODE_HOME", filepath.Join(home, "t3"))
	if err := os.MkdirAll(filepath.Join(home, "t3", "userdata"), 0o755); err != nil {
		t.Fatal(err)
	}
	e := startListenEnv(t, nil)
	if _, err := e.c.ConnectT3Code(nil); err != nil {
		t.Fatal(err)
	}
	stale := func() []management.StaleClient { return e.settings(t).StaleClients }
	if got := stale(); len(got) != 0 {
		t.Fatalf("right after connecting, stale = %+v", got)
	}

	next := e.ln.reserve(t, "127.0.0.1")
	if code, body := e.setListen(t, next); code != http.StatusOK {
		t.Fatalf("PATCH listen = %d %s", code, body)
	}
	got := stale()
	if len(got) != 1 || got[0].ID != t3CodeTool || !got[0].QuotaSource || !got[0].CanConnect {
		t.Fatalf("after the change stale = %+v, want T3 Code as a quota source that can be connected", got)
	}
	read, err := readT3CodeSource(t3CodeSettingsPath(toolenv.New(nil)))
	if err != nil || read == nil || strings.Contains(read.URL, next) {
		t.Fatalf("T3 Code's source = %+v, %v; want the old address", read, err)
	}

	rec := manageCall(t, e.h, http.MethodPost, "/setup/quota-source/t3code/connect", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("connect T3 Code = %d %s", rec.Code, rec.Body)
	}
	read, err = readT3CodeSource(t3CodeSettingsPath(toolenv.New(nil)))
	if err != nil || read == nil || !strings.Contains(read.URL, next) {
		t.Fatalf("T3 Code's source = %+v, %v; want the new address %s", read, err, next)
	}
	if got := stale(); len(got) != 0 {
		t.Errorf("after connecting again stale = %+v", got)
	}
}

func TestSetupReportsTheActiveListenerForOtherComputers(t *testing.T) {
	e := startListenEnv(t, nil)
	for _, tc := range []struct {
		wanted, bound, shown string
		network              bool
	}{
		{"0.0.0.0:0", "[::]:35000", "0.0.0.0:35000", true},
		{"127.0.0.1:0", "127.0.0.1:35001", "127.0.0.1:35001", false},
	} {
		e.c.SetListenWanted(tc.wanted)
		e.c.SetListenAddr(tc.bound)
		rec := manageCall(t, e.h, http.MethodGet, "/setup", "")
		var reply management.Setup
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
			t.Fatalf("GET /setup returned %d", rec.Code)
		}
		if core := reply.Found.Core; core.Listen != tc.shown || core.ReachableFromNetwork != tc.network {
			t.Errorf("bound %s, setup shows %q, network %t, want %q, network %t", tc.bound, core.Listen, core.ReachableFromNetwork, tc.shown, tc.network)
		}
	}
}

func TestPagesAddressAfterAListenMoveFollowsOnlyWhenTheConfigLeavesItOut(t *testing.T) {
	e := startListenEnv(t, nil)
	moved := "0.0.0.0:" + strings.TrimPrefix(freeLoopbackAddr(t), "127.0.0.1:")
	running := e.c.Config().ExtensionPages.Listen
	if running == "" {
		t.Fatal("the running config has no extension_pages.listen")
	}
	document := func(pages string) string {
		if pages == "" {
			return fmt.Sprintf(`{"listen":%q,"client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`, moved)
		}
		return fmt.Sprintf(`{"listen":%q,"extension_pages":%s,"client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`, moved, pages)
	}
	cases := []struct {
		name    string
		pages   string
		want    string
		refused bool
	}{
		{name: "omitted keeps the running pages address", want: running},
		{name: "explicit value at the new host needs a restart", pages: `{"listen":"0.0.0.0:0"}`, refused: true},
		{name: "explicit value at the running address stays valid", pages: fmt.Sprintf(`{"listen":%q}`, running), want: running},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content, _ := json.Marshal(map[string]string{"content": document(tc.pages)})
			rec := manageCall(t, e.h, http.MethodPost, "/config/validate", string(content))
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /config/validate = %d %s", rec.Code, rec.Body)
			}
			if got := strings.Contains(rec.Body.String(), `"valid":false`); got != tc.refused {
				t.Errorf("validate refused = %v, want %v: %s", got, tc.refused, rec.Body)
			}

			snap, err := e.c.prepare(e.c.cur.Load().revision+1, "hash", []byte(document(tc.pages)), e.c.cur.Load(), packages.State{}, nil)
			if tc.refused {
				if err == nil || !strings.Contains(err.Error(), "extension_pages.listen") {
					t.Errorf("prepare error = %v, want the extension_pages.listen restart error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("prepare: %v", err)
			}
			if got := snap.Config.ExtensionPages.Listen; got != tc.want {
				t.Errorf("prepared extension_pages.listen = %q, want %q", got, tc.want)
			}
		})
	}
}
