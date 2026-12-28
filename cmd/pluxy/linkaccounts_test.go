package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
		if next[0].status == 0 {
			panic(http.ErrAbortHandler)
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

func matched(r cannedReply) cannedReply {
	r.body = strings.Replace(r.body, `"state":"linked"`, `"state":"linked","match":"amber-otter-maple"`, 1)
	return r
}

func shortLinkWaits(t *testing.T) {
	t.Helper()
	asked, wait, poll := linkWait, giveWait, givePoll
	linkWait, giveWait, givePoll = 5*time.Millisecond, 200*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { linkWait, giveWait, givePoll = asked, wait, poll })
}

func here(going, only bool, why string) management.AccountHere {
	return management.AccountHere{ID: "mine", Name: "me@example.test", OnlyHere: only, Going: &going, NotMoved: why}
}

func listed(accounts ...string) cannedReply {
	return cannedReply{http.StatusOK, `{"accounts":[` + strings.Join(accounts, ",") + `]}`}
}

func TestLinkReportsWhatBecameOfTheAccountsItGave(t *testing.T) {
	shortLinkWaits(t)
	const online, connecting = management.ConnectionOnline, management.ConnectionConnecting
	const (
		own       = `{"id":"mine","source":"login","name":"me@example.test","only_here":true,"created_at":"2026-12-24T15:12:27.331663551Z","sign_in":"5a01"}`
		again     = `{"id":"mine","source":"login","name":"me@example.test","only_here":true,"created_at":"2026-12-24T15:12:27.331663551Z","sign_in":"5a02"}`
		signedIn  = `{"id":"mine","source":"login","name":"me@example.test","only_here":true,"created_at":"2026-12-24T15:12:40.5Z","sign_in":"77ff"}`
		lent      = `{"id":"mine","source":"home","name":"me@example.test","created_at":"2026-12-24T15:12:27.331663551Z","sign_in":"5a01"}`
		lentAgain = `{"id":"mine","source":"home","name":"me@example.test","created_at":"2026-12-24T15:12:27.331663551Z","sign_in":"5a02"}`
		another   = `{"id":"mine","source":"home","name":"you@example.test","created_at":"2026-12-24T15:12:40.5Z","sign_in":"77ff"}`
		sameName  = `{"id":"mine","source":"home","name":"me@example.test","created_at":"2026-12-24T15:12:40.5Z","sign_in":"77ff"}`
		linked    = `{"state":"linked","name":"laptop","connection":"online","home":{"core_id":"h","name":"server"}`
		took      = linked + `,"accounts_moved":["mine"],"move_receipts":[{"id":"mine","sign_in":"5a01","home":"h"}]}`
		tookIDs   = linked + `,"accounts_moved":["mine"]}`
		tookThere = linked + `,"accounts_moved":["mine"],"move_receipts":[{"id":"mine","sign_in":"5a01","home":"h2"}]}`
		tookOther = linked + `,"accounts_moved":["mine"],"move_receipts":[{"id":"mine","sign_in":"77ff","home":"h"}]}`
		elsewhere = `{"state":"linked","name":"laptop","connection":"online","home":{"core_id":"h2","name":"other"}}`
	)
	mine, sent := here(false, true, ""), here(true, false, "it was sent to your home, which has not confirmed it yet")
	refused := here(false, false, "your home does not run extension pluxy/codex")
	patched := []cannedReply{{http.StatusOK, `{"account":{"id":"mine"}}`}}
	changed := []cannedReply{{http.StatusPreconditionFailed, apiError("conflict", "it changed since it was read")}}
	notFound := []cannedReply{{http.StatusNotFound, apiError("not_found", `no account "mine"`)}}
	for _, tc := range []struct {
		name     string
		patch    []cannedReply
		accounts []cannedReply
		link     []cannedReply
		code     int
		says     string
		never    string
	}{
		{"it went once the link was up", patched, []cannedReply{listed(own), listed(own), listed(own), listed(own), listed(lent)}, []cannedReply{linkedWith(connecting, refused), linkedWith(online, sent), linkedWith(online)}, exitOK, "your home has this account now: me@example.test (mine)", "stays"},
		{"your home keeps it under another ID", patched, []cannedReply{listed(own), listed(own), listed()}, []cannedReply{linkedWith(online, mine), {http.StatusOK, took}}, exitOK, "your home has this account now: me@example.test (mine)", "stays"},
		{"it is gone and your home never said it took it", patched, []cannedReply{listed(own), listed(own), listed()}, []cannedReply{linkedWith(online, sent), linkedWith(online)}, exitWaiting, "it is no longer on this computer, and your home has not confirmed that it has it", "your home has this"},
		{"it was deleted before it was asked for", notFound, []cannedReply{listed(own), listed(own), listed()}, []cannedReply{linkedWith(online, mine), linkedWith(online)}, exitWaiting, "it is no longer on this computer, and your home has not confirmed that it has it", "your home has this"},
		{"your home refused it", patched, []cannedReply{listed(own)}, []cannedReply{linkedWith(online, sent), linkedWith(online, refused)}, exitChange, "account me@example.test (mine) stays on this computer: your home does not run extension pluxy/codex", "your home has"},
		{"your home has not confirmed it", patched, []cannedReply{listed(own)}, []cannedReply{linkedWith(online, sent)}, exitWaiting, "account me@example.test (mine) is still on its way: it was sent to your home", "your home has this"},
		{"this pluxy refused to send it", []cannedReply{{http.StatusConflict, apiError("conflict", "account mine stays here")}}, []cannedReply{listed(own)}, []cannedReply{linkedWith(online, mine)}, exitChange, "stays on this computer: account mine stays here", "your home has"},
		{"the answer was lost but the account went", []cannedReply{{0, ""}}, []cannedReply{listed(own), listed(own), listed(own), listed(lent)}, []cannedReply{linkedWith(online, sent), linkedWith(online, sent), linkedWith(online)}, exitOK, "your home has this account now: me@example.test (mine)", "stays"},
		{"the request was lost", []cannedReply{{0, ""}}, []cannedReply{listed(own)}, []cannedReply{linkedWith(online, mine)}, exitChange, "stays on this computer: asking this pluxy to give it failed", "your home has"},
		{"the link ended meanwhile", patched, []cannedReply{listed(own)}, []cannedReply{linkedWith(online, mine), {http.StatusOK, `{"state":"none"}`}}, exitChange, "stays on this computer: the link to your home ended meanwhile", "this pluxy is linked"},
		{"the link ended with the account gone", patched, []cannedReply{listed(own), listed(own), listed()}, []cannedReply{linkedWith(online, mine), {http.StatusOK, `{"state":"none"}`}}, exitWaiting, "the link ended before your home confirmed that it has it", "this pluxy is linked"},
		{"another home took it", patched, []cannedReply{listed(own), listed(own), listed(lent)}, []cannedReply{linkedWith(online, mine), {http.StatusOK, elsewhere}}, exitWaiting, "the link ended before your home confirmed that it has it", "your home has this"},
		{"it is gone and your home lends another of its ID", patched, []cannedReply{listed(own), listed(own), listed(another)}, []cannedReply{linkedWith(online, mine), linkedWith(online)}, exitWaiting, "your home lends you@example.test (mine) to this computer under that ID, and nothing shows that it is the account chosen here", "your home has this"},
		{"it is gone and your home lends another of its ID and name", patched, []cannedReply{listed(own), listed(own), listed(sameName)}, []cannedReply{linkedWith(online, mine), linkedWith(online)}, exitWaiting, "nothing shows that it is the account chosen here", "your home has this"},
		{"it is gone and your home took a later one of its ID", patched, []cannedReply{listed(own), listed(own), listed()}, []cannedReply{linkedWith(online, mine), {http.StatusOK, tookOther}}, exitWaiting, "your home has not confirmed that it has it", "your home has this"},
		{"the core says only that an account of its ID went", patched, []cannedReply{listed(own), listed(own), listed()}, []cannedReply{linkedWith(online, mine), {http.StatusOK, tookIDs}}, exitWaiting, "your home has not confirmed that it has it", "your home has this"},
		{"the receipt is another home's", patched, []cannedReply{listed(own), listed(own), listed()}, []cannedReply{linkedWith(online, mine), {http.StatusOK, tookThere}}, exitWaiting, "your home has not confirmed that it has it", "your home has this"},
		{"it was signed in again just before it was sent", changed, []cannedReply{listed(own), listed(own), listed(again)}, []cannedReply{linkedWith(online, mine)}, exitChange, "it was signed in again here after it was chosen, so it was not sent", "your home has this"},
		{"it was signed in again after it was asked for", patched, []cannedReply{listed(own), listed(own), listed(lentAgain)}, []cannedReply{linkedWith(online, mine), linkedWith(online)}, exitWaiting, "nothing shows that it is the account chosen here", "your home has this"},
		{"it was signed in again and is still here", patched, []cannedReply{listed(own), listed(own), listed(again)}, []cannedReply{linkedWith(online, mine)}, exitWaiting, "your home has not confirmed that it has the sign-in it had then", "your home has this"},
		{"another took its ID just before it was sent", changed, []cannedReply{listed(own), listed(own), listed(signedIn)}, []cannedReply{linkedWith(online, mine)}, exitWaiting, "another account has its ID on this computer now", "may have sent"},
		{"another was signed in under its ID before it was sent", nil, []cannedReply{listed(own), listed(signedIn)}, []cannedReply{linkedWith(online, mine)}, exitWaiting, "another account has its ID on this computer now", "your home has this"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{"POST /link": {linkedWith(connecting, mine)}, "PATCH /accounts/mine": tc.patch, "GET /accounts": tc.accounts, "GET /link": tc.link})
			out, errOut, code := runLogs(srv, false, "link", "pxj_AAAA", "--move-accounts", "all")
			if code != tc.code || !strings.Contains(out+errOut, tc.says) || strings.Contains(out+errOut, tc.never) {
				t.Errorf("pluxy link exited %d, want %d, saying %q and never %q:\n%s%s", code, tc.code, tc.says, tc.never, out, errOut)
			}
			if asked := slices.Contains(calls(), "PATCH /accounts/mine"); asked != (tc.patch != nil) {
				t.Errorf("asked to send the account: %t, want %t", asked, tc.patch != nil)
			}
		})
	}
}

func TestAnAccountTheHomeAlreadyLendsIsNamedAndNotCalledGiven(t *testing.T) {
	shortLinkWaits(t)
	const lent = `{"id":"mine","source":"home","name":"you@example.test","created_at":"2026-12-24T15:12:27Z"}`
	took := cannedReply{http.StatusOK, `{"state":"linked","connection":"online","home":{"core_id":"h","name":"server"},"accounts_moved":["mine"]}`}
	for _, tc := range []struct {
		name     string
		accounts []cannedReply
		code     int
		says     string
	}{
		{"it still lends it", []cannedReply{listed(lent)}, exitOK, "your home already lends this computer you@example.test (mine)"},
		{"it stopped", []cannedReply{listed(lent), listed(lent), listed()}, exitWaiting, "your home has not confirmed that it has it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{"GET /accounts": tc.accounts, "POST /link": {took}, "GET /link": {took}})
			out, errOut, code := runLogs(srv, false, "link", "192.168.1.20", "--move-accounts", "mine")
			if code != tc.code || !strings.Contains(out+errOut, tc.says) || strings.Contains(out+errOut, "your home has this") || strings.Contains(out+errOut, "giving") {
				t.Errorf("exit %d, want %d saying %q and nothing given:\n%s%s", code, tc.code, tc.says, out, errOut)
			}
			if slices.Contains(calls(), "PATCH /accounts/mine") {
				t.Error("asked this pluxy to send its home's account")
			}
		})
	}
}

func TestTheAccountNamedIsTheOneThereWhenTheCommandStarted(t *testing.T) {
	shortLinkWaits(t)
	const own, later = `{"id":"mine","source":"login","name":"me@example.test","only_here":true,"created_at":"2026-12-24T15:12:27Z","sign_in":"5a01"}`, `{"id":"mine","source":"login","name":"you@example.test","only_here":true,"created_at":"2026-12-24T15:12:40Z","sign_in":"77ff"}`
	linked := linkedWith(management.ConnectionOnline, here(false, true, ""))
	srv, calls := scriptedCore(t, map[string][]cannedReply{"GET /accounts": {listed(own), listed(later)}, "POST /link": {linked}, "GET /link": {linked}})
	_, errOut, code := runLogs(srv, false, "link", "192.168.1.20", "--move-accounts", "mine")
	if code != exitWaiting || slices.Contains(calls(), "PATCH /accounts/mine") || !strings.Contains(errOut, "me@example.test (mine)") {
		t.Errorf("another account signed in under the ID while linking: exit %d after %v, want %d and nothing sent:\n%s", code, calls(), exitWaiting, errOut)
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
	mine, stays := here(false, true, ""), here(false, false, "it needs a new sign-in first")
	srv, calls := scriptedCore(t, map[string][]cannedReply{
		"GET /link/homes":      {{http.StatusOK, `{"homes":[{"name":"server","machine":"server","address":"http://192.168.1.20:7589","link":"open","method_label":"Tailscale"}],"online":1,"checked":1}`}},
		"POST /link":           {{http.StatusAccepted, `{"state":"waiting","match":"amber-otter-maple","home":{"core_id":"h","name":"server","address":"http://192.168.1.20:7589"}}`}},
		"PATCH /accounts/mine": {{http.StatusOK, `{}`}},
		"GET /accounts":        {listed(`{"id":"mine","source":"login","created_at":"2026-12-24T15:12:27Z","sign_in":"5a01"}`)},
		"GET /link":            {matched(linkedWith(management.ConnectionOnline, mine)), matched(linkedWith(management.ConnectionOnline, stays))},
	})
	var out, errOut bytes.Buffer
	x := &invocation{ctx: t.Context(), client: &management.Client{URL: srv.URL, Key: "k"}, stdout: &out, stderr: &errOut, tty: true}
	w := &setupWalk{x: x, in: newWalkInput(x.ctx, strings.NewReader("\ny\nall\n"), nil)}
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

const undecidedLinked = `{"state":"linked","core_id":"11728d886d4d13827d70425b6573cf67","name":"laptop","home":{"core_id":"fb25a6619703b205be487541bee625f3","name":"server","address":"http://127.0.0.1:34675","version":"dev"},"match":"candle-breeze-finch","linked_at":"2026-12-24T15:12:27Z","connection":"online","since":"2026-12-24T15:12:27Z","addresses":[{"url":"http://127.0.0.1:34675","given":true,"in_use":true}]}`

const (
	olderLinked   = `{"state":"linked","core_id":"3199f8b191781dca493d10b163137f40","name":"laptop","home":{"core_id":"fc14a6f12c1aad93fd039fe4595b8964","name":"server","address":"http://127.0.0.1:40067","version":"dev"},"match":"juniper-kettle-cider","linked_at":"2026-12-24T13:41:42Z","connection":"online","since":"2026-12-24T13:41:42Z"}`
	olderAccounts = `{"accounts":[
		{"id":"off","public_id":"acc_0a51c1d2","source":"login","extension":"example/oauth","kind":"oauth","state":"active","disabled":true,"name":"off@example.test","created_at":"2026-12-24T13:41:40Z","version":2,"refreshable":true,"health":{"state":"disabled"}},
		{"id":"two","public_id":"acc_84ef0ad5","source":"login","extension":"example/oauth","kind":"oauth","state":"active","name":"two@example.test","created_at":"2026-12-24T13:41:41Z","version":1,"refreshable":true,"health":{"state":"ok"}}]}`
	undecidedAccounts = `{"accounts":[
		{"id":"off","public_id":"acc_d91e4cb6","source":"login","extension":"example/oauth","kind":"oauth","state":"active","name":"off@example.test","created_at":"2026-12-24T15:12:27.331663551Z","version":1,"only_here":true,"refreshable":true,"health":{"state":"ok"}},
		{"id":"two","public_id":"acc_02a84e1e","source":"login","extension":"example/oauth","kind":"oauth","state":"active","name":"two@example.test","created_at":"2026-12-24T15:12:26.318609299Z","version":1,"only_here":true,"refreshable":true,"health":{"state":"ok"}}]}`
)

func TestACoreThatCannotCheckTheSignInIsGivenNoAccountToSend(t *testing.T) {
	shortLinkWaits(t)
	const stays, update = "cannot check that it sends the very sign-in chosen, to your home chosen, so nothing was sent", "update the core (pluxy update, or the desktop app for the core it runs), then pluxy link http://127.0.0.1:"
	listing := strings.TrimSuffix(undecidedLinked, "}") + `,"accounts_here":[{"id":"off","name":"off@example.test","only_here":true,"going":false},{"id":"two","name":"two@example.test","only_here":true,"going":false}]}`
	for core, c := range map[string]struct{ linked, accounts string }{
		"without only_here":            {olderLinked, olderAccounts},
		"without accounts_here":        {undecidedLinked, undecidedAccounts},
		"without a sign_in to compare": {listing, undecidedAccounts},
	} {
		for _, tc := range []struct {
			name  string
			args  []string
			code  int
			says  []string
			never string
		}{
			{"an ID", []string{"--move-accounts", "two"}, exitChange, []string{"account two@example.test (two) stays on this computer", stays, "1 account did not go to your home", update}, "giving"},
			{"all", []string{"--move-accounts", "all"}, exitChange, []string{"account two@example.test (two) stays", "account off@example.test (off) stays", stays, "2 accounts did not go to your home", update}, "giving"},
			{"JSON", []string{"--move-accounts", "two", "--json"}, exitChange, []string{`"state":"linked"`, `"code":"conflict"`, "two@example.test (two) stays on this computer", stays}, "giving"},
			{"no choice given", nil, exitOK, []string{"linked to your home, server", stays, "2 accounts stay on this computer only", update}, "run: "},
			{"none", []string{"--move-accounts", "none"}, exitOK, []string{"linked to your home, server"}, "account"},
		} {
			t.Run(core+", "+tc.name, func(t *testing.T) {
				srv, calls := scriptedCore(t, map[string][]cannedReply{"POST /link": {ok(c.linked)}, "GET /link": {ok(c.linked)}, "GET /accounts": {ok(c.accounts)}})
				out, errOut, code := runLogs(srv, false, append([]string{"link", "pxj_AAAA"}, tc.args...)...)
				if code != tc.code || strings.Contains(out+errOut, tc.never) || slices.ContainsFunc(calls(), changesAnything) {
					t.Errorf("exit %d after %v, want %d, nothing changed and never %q:\n%s%s", code, calls(), tc.code, tc.never, out, errOut)
				}
				mustContain(t, "pluxy link", out+errOut, tc.says...)
			})
		}
		t.Run(core+", on a terminal and in setup", func(t *testing.T) {
			for how, link := range map[string]func(*setupWalk) error{
				"pluxy link": func(w *setupWalk) error { return linkTo(w.x, "pxj_AAAA") },
				"setup":      (*setupWalk).linkStep,
			} {
				srv, calls := scriptedCore(t, map[string][]cannedReply{"POST /link": {{http.StatusAccepted, strings.Replace(c.linked, `"linked"`, `"waiting"`, 1)}}, "GET /link": {ok(c.linked)}, "GET /accounts": {ok(c.accounts)}, "GET /link/homes": {ok(homesFound)}})
				w, errOut := setupAt(srv.URL, "\ny\nall\n")
				if err := link(w); err != nil || strings.Contains(errOut.String(), "Which ones") || slices.ContainsFunc(calls(), changesAnything) {
					t.Errorf("%s: %v after %v, want it linked with no question it could not keep to:\n%s", how, err, calls(), errOut)
				}
				mustContain(t, how, errOut.String(), stays, "2 accounts stay on this computer only", update)
			}
		})
	}
}

func TestAnAccountAnOlderCoreSentAlreadyIsReportedAsItIs(t *testing.T) {
	shortLinkWaits(t)
	const moving = `{"id":"two","source":"login","name":"two@example.test","created_at":"2026-12-24T13:41:41Z","moving":{"home":"fb25a6619703b205be487541bee625f3"}}`
	const lent = `{"id":"two","source":"home","name":"two@example.test","created_at":"2026-12-24T13:41:41Z"}`
	const another = `{"id":"two","source":"home","name":"two@example.test","created_at":"2026-12-24T13:42:00Z"}`
	for name, tc := range map[string]struct {
		accounts []cannedReply
		code     int
		says     string
	}{
		"on its way":             {[]cannedReply{listed(moving)}, exitWaiting, "is still on its way"},
		"it went":                {[]cannedReply{listed(moving), listed(moving), listed(moving), listed(lent)}, exitOK, "your home has this account now: two@example.test (two)"},
		"another is lent":        {[]cannedReply{listed(moving), listed(moving), listed(moving), listed(another)}, exitWaiting, "nothing shows that it is the account chosen here"},
		"lent before it started": {[]cannedReply{listed(lent)}, exitOK, "your home already lends this computer two@example.test (two)"},
	} {
		t.Run(name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{"POST /link": {ok(undecidedLinked)}, "GET /link": {ok(undecidedLinked)}, "GET /accounts": tc.accounts})
			out, errOut, code := runLogs(srv, false, "link", "pxj_AAAA", "--move-accounts", "two")
			if code != tc.code || !strings.Contains(out+errOut, tc.says) || slices.ContainsFunc(calls(), changesAnything) {
				t.Errorf("exit %d after %v, want %d saying %q and nothing changed:\n%s%s", code, calls(), tc.code, tc.says, out, errOut)
			}
		})
	}
}

func TestLinkingAgainOnAnOlderCoreSaysWhatEachAccountNeeds(t *testing.T) {
	const refused = "this pluxy is already linked to a home; pluxy unlink first"
	const own, moving, lent = `{"id":"own","source":"login","name":"own@example.test"}`, `{"id":"sent","source":"login","name":"sent@example.test","moving":{"home":"fc14a6f12c1aad93fd039fe4595b8964"}}`, `{"id":"lent","source":"home","name":"lent@example.test"}`
	for choice, says := range map[string][]string{
		"own":  {"account own@example.test (own) stays on this computer", "update the core (pluxy update, or the desktop app for the core it runs), then run this command again"},
		"sent": {"account sent@example.test (sent) is on its way to that home already, and finishes by itself"},
		"lent": {"that home already lends lent@example.test (lent) to this computer"},
		"all":  {"account own@example.test (own) stays on this computer", "account sent@example.test (sent) is on its way"},
	} {
		t.Run(choice, func(t *testing.T) {
			srv, _ := scriptedCore(t, map[string][]cannedReply{"POST /link": {{http.StatusConflict, apiError("conflict", refused)}}, "GET /link": {{http.StatusOK, olderLinked}}, "GET /accounts": {listed(own, moving, lent)}})
			_, errOut, code := runLogs(srv, false, "link", "192.168.1.20", "--move-accounts", choice)
			if code != exitChange || strings.Contains(errOut, "unlink first") || strings.Contains(errOut, "move-to-home") {
				t.Errorf("linking again on an older core: exit %d:\n%s", code, errOut)
			}
			mustContain(t, "pluxy link", errOut, says...)
		})
	}
	srv, _ := scriptedCore(t, map[string][]cannedReply{"POST /link": {{http.StatusConflict, apiError("conflict", refused)}}, "GET /link": {{http.StatusOK, undecidedLinked}}, "GET /accounts": {listed(own, moving, lent)}})
	if _, errOut, code := runLogs(srv, false, "link", "192.168.1.20", "--move-accounts", "all"); code != exitChange || !strings.Contains(errOut, refused) {
		t.Errorf("a core that takes its home's new address refused another's: exit %d, want its own reason:\n%s", code, errOut)
	}
}

func TestStoppingWhileAnAccountIsOnItsWaySaysTheLinkStays(t *testing.T) {
	sent := here(true, false, "it was sent to your home")
	srv, _ := scriptedCore(t, map[string][]cannedReply{"GET /accounts": {listed(`{"id":"mine","source":"login","created_at":"2026-12-24T15:12:27Z","sign_in":"5a01"}`)}, "PATCH /accounts/mine": {{http.StatusOK, `{}`}}, "GET /link": {linkedWith(management.ConnectionOnline, sent)}})
	ctx, stop := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, stop)
	x := &invocation{ctx: ctx, client: &management.Client{URL: srv.URL, Key: "k"}, stdout: io.Discard, stderr: io.Discard, opts: opts{moveAccounts: "all"}}
	began := time.Now()
	err := x.settleAccounts(management.LinkStatus{State: management.LinkLinked, Home: &management.LinkHome{CoreID: "h"}, AccountsHere: []management.AccountHere{sent}}, nil)
	if err == nil || !strings.Contains(err.Error(), "stopped waiting: this pluxy is linked") || time.Since(began) > giveWait/2 {
		t.Errorf("stopped while an account was on its way: %v after %s", err, time.Since(began))
	}
}
