package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestPickingTheAccountsAHomeGets(t *testing.T) {
	here := []management.AccountHere{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	for answer, want := range map[string]string{"": "", "none": "", "N": "", "all": "a b c", "yes": "a b c", "1,3": "a c", "3 1": "a c", "2, 2": "b",
		"4": "again", "0": "again", "b": "again", "1-3": "again"} {
		picked, ok := pickAccounts(answer, here)
		got := make([]string, 0, len(picked))
		for _, a := range picked {
			got = append(got, a.ID)
		}
		if !ok {
			got = []string{"again"}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("answering %q picks %v, want %q", answer, got, want)
		}
	}
}

type cannedReply struct {
	status int
	body   string
}

func scriptedCore(t *testing.T, replies map[string][]cannedReply) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		call := r.Method + " " + strings.TrimPrefix(r.URL.Path, mgmt)
		calls = append(calls, call)
		next, ok := replies[call]
		if !ok {
			next = []cannedReply{{http.StatusNotFound, apiError("not_found", "no management route at "+r.URL.Path)}}
		}
		if len(next) > 1 {
			replies[call] = next[1:]
		}
		w.WriteHeader(next[0].status)
		_, _ = w.Write([]byte(next[0].body))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

func linkedWith(connection string, here ...management.AccountHere) cannedReply {
	b, _ := json.Marshal(management.LinkStatus{State: management.LinkLinked, Name: "laptop", Connection: connection,
		Home: &management.LinkHome{CoreID: "h", Name: "server", Address: "http://192.168.1.20:7589"}, AccountsHere: here})
	return cannedReply{http.StatusOK, string(b)}
}

func shortLinkWaits(t *testing.T) {
	t.Helper()
	asked, wait, poll := linkWait, giveWait, givePoll
	linkWait, giveWait, givePoll = 5*time.Millisecond, 200*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { linkWait, giveWait, givePoll = asked, wait, poll })
}

func TestLinkReportsWhatBecameOfTheAccountsItGave(t *testing.T) {
	shortLinkWaits(t)
	const online, connecting = management.ConnectionOnline, management.ConnectionConnecting
	mine := management.AccountHere{ID: "mine", Name: "me@example.test", OnlyHere: true}
	sent := management.AccountHere{ID: "mine", Name: "me@example.test", Going: true, NotMoved: "it was sent to your home, which has not confirmed it yet"}
	refused := management.AccountHere{ID: "mine", Name: "me@example.test", NotMoved: "the home does not run extension pluxy/codex"}
	patched := []cannedReply{{http.StatusOK, `{"account":{"id":"mine"}}`}}
	for _, tc := range []struct {
		name  string
		patch []cannedReply
		link  []cannedReply
		code  int
		says  string
		never string
	}{
		{"it went once the link was up", patched, []cannedReply{linkedWith(connecting, refused), linkedWith(online, sent), linkedWith(online)}, exitOK, "your home has this account now: me@example.test (mine)", "stays"},
		{"the home refused it", patched, []cannedReply{linkedWith(online, sent), linkedWith(online, refused)}, exitChange, "account me@example.test (mine) stays on this computer: the home does not run extension pluxy/codex", "your home has"},
		{"the home has not confirmed it", patched, []cannedReply{linkedWith(online, sent)}, exitWaiting, "account me@example.test (mine) is still on its way: it was sent to your home", "your home has this"},
		{"this pluxy refused to send it", []cannedReply{{http.StatusConflict, apiError("conflict", "account mine stays here")}}, []cannedReply{linkedWith(online, mine)}, exitChange, "stays on this computer: account mine stays here", "your home has"},
		{"the link ended meanwhile", patched, []cannedReply{{http.StatusOK, `{"state":"none"}`}}, exitChange, "stays on this computer: the link to your home ended meanwhile", "your home has"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := scriptedCore(t, map[string][]cannedReply{"POST /link": {linkedWith(connecting, mine)}, "PATCH /accounts/mine": tc.patch, "GET /link": tc.link})
			out, errOut, code := runLogs(srv, false, "link", "pxj_AAAA", "--move-accounts", "all")
			if code != tc.code || !strings.Contains(out+errOut, tc.says) || strings.Contains(out+errOut, tc.never) {
				t.Errorf("pluxy link exited %d, want %d, saying %q and never %q:\n%s%s", code, tc.code, tc.says, tc.never, out, errOut)
			}
		})
	}
}

func TestLinkTakesNoAccountChoiceItWouldDrop(t *testing.T) {
	srv, calls := scriptedCore(t, nil)
	if _, errOut, code := runLogs(srv, false, "link", "--move-accounts", "all"); code != exitUsage || !strings.Contains(errOut, "--move-accounts needs your home's address") || len(calls()) != 0 {
		t.Errorf("--move-accounts without an address or a terminal: exit %d after %v:\n%s", code, calls(), errOut)
	}
}

func TestSetupGoesOnOnceLinkedWhenAnAccountStays(t *testing.T) {
	shortLinkWaits(t)
	mine := management.AccountHere{ID: "mine", Name: "me@example.test", OnlyHere: true}
	stays := management.AccountHere{ID: "mine", Name: "me@example.test", NotMoved: "it needs a new sign-in first"}
	srv, calls := scriptedCore(t, map[string][]cannedReply{
		"GET /link/homes":      {{http.StatusOK, `{"homes":[{"name":"server","machine":"server","address":"http://192.168.1.20:7589","link":"open","method_label":"Tailscale"}],"online":1,"checked":1}`}},
		"POST /link":           {{http.StatusAccepted, `{"state":"waiting","match":"amber-otter-maple","home":{"core_id":"h","name":"server","address":"http://192.168.1.20:7589"}}`}},
		"PATCH /accounts/mine": {{http.StatusOK, `{}`}},
		"GET /link":            {linkedWith(management.ConnectionOnline, mine), linkedWith(management.ConnectionOnline, stays)},
	})
	var out, errOut bytes.Buffer
	x := &invocation{ctx: t.Context(), client: &management.Client{URL: srv.URL, Key: "k"}, stdout: &out, stderr: &errOut, tty: true}
	w := &setupWalk{x: x, in: newWalkInput(x.ctx, strings.NewReader("y\nall\n"), nil)}
	x.ask = w.ask
	if err := w.linkStep(); err != nil {
		t.Fatalf("the link step: %v, want setup to go on, as the link is made", err)
	}
	if !strings.Contains(errOut.String(), "stays on this computer: it needs a new sign-in first") {
		t.Errorf("setup does not say why the account stays:\n%s", errOut.String())
	}
	if n := len(slices.DeleteFunc(calls(), func(c string) bool { return c != "POST /link" })); n != 1 {
		t.Errorf("setup linked %d times, want once", n)
	}
}
