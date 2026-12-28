package main

import (
	"bytes"
	"context"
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

const (
	askedHome    = `"home":{"core_id":"h","name":"server","address":"http://192.168.1.20:7589"}`
	otherHome    = `"home":{"core_id":"o","name":"attic","address":"http://192.168.1.30:7589"}`
	waitingHere  = `{"state":"waiting","match":"amber-otter-maple",` + askedHome + `}`
	waitingAgain = `{"state":"waiting","match":"cedar-finch-stone",` + askedHome + `}`
	waitingOther = `{"state":"waiting","match":"cedar-finch-stone",` + otherHome + `}`
	linkedHere   = `{"state":"linked","match":"amber-otter-maple","linked_at":"2026-12-24T15:12:27Z","connection":"online",` + askedHome + `}`
	linkedAgain  = `{"state":"linked","match":"cedar-finch-stone","linked_at":"2026-12-24T15:12:40Z","connection":"online",` + askedHome + `}`
	linkedByCode = `{"state":"linked","linked_at":"2026-12-24T15:12:40Z","connection":"online",` + askedHome + `}`
	linkedOther  = `{"state":"linked","match":"cedar-finch-stone","linked_at":"2026-12-24T15:12:40Z","connection":"online",` + otherHome + `}`
	homesFound   = `{"homes":[{"name":"server","machine":"server","address":"http://192.168.1.20:7589","link":"open","method_label":"Tailscale"}],"online":1,"checked":1}`
	chosenOne    = `{"id":"mine","source":"login","name":"me@example.test","only_here":true,"created_at":"2026-12-24T15:12:27Z","version":1,"sign_in":"5a01"}`
	olderOne     = `{"id":"mine","source":"login","name":"me@example.test","created_at":"2026-12-24T15:12:27Z","version":1}`
)

func ok(body string) cannedReply { return cannedReply{http.StatusOK, body} }

func setupAt(url, typed string) (*setupWalk, *bytes.Buffer) {
	var errOut bytes.Buffer
	x := &invocation{ctx: context.Background(), client: &management.Client{URL: url, Key: "k"}, stdout: io.Discard, stderr: &errOut, tty: true}
	w := &setupWalk{x: x, in: newWalkInput(x.ctx, strings.NewReader(typed), nil)}
	x.ask = w.ask
	return w, &errOut
}

func changesAnything(call string) bool {
	return strings.HasPrefix(call, "PATCH ") || strings.HasPrefix(call, "DELETE ") || strings.HasSuffix(call, "/move-to-home")
}

func TestARequestReplacedWhileItWaitsGivesNoAccount(t *testing.T) {
	shortLinkWaits(t)
	for name, tc := range map[string]struct{ now, says string }{
		"another home's request waits":    {waitingOther, "this pluxy waits for attic (http://192.168.1.30:7589) now"},
		"linked to another home":          {linkedOther, "this pluxy is linked to attic (http://192.168.1.30:7589) now; to link to the first one instead, run pluxy unlink, then pluxy link http://192.168.1.20:7589"},
		"a later request to that home":    {waitingAgain, "a later request to that home waits now, with match phrase cedar-finch-stone"},
		"linked there by a later request": {linkedAgain, "a later request linked this pluxy to that home; pluxy link http://192.168.1.20:7589 --move-accounts"},
		"linked there by a join code":     {linkedByCode, "a later request linked this pluxy to that home"},
	} {
		for core, account := range map[string]string{"this core": chosenOne, "an older core": olderOne} {
			t.Run(name+" on "+core, func(t *testing.T) {
				replies := func() map[string][]cannedReply {
					return map[string][]cannedReply{"POST /link": {{http.StatusAccepted, waitingHere}}, "GET /link": {ok(waitingHere), ok(tc.now)}, "GET /accounts": {listed(account)},
						"GET /link/homes": {ok(homesFound)}}
				}
				srv, calls := scriptedCore(t, replies())
				out, errOut, code := runLogs(srv, false, "link", "192.168.1.20", "--move-accounts", "mine")
				if code != exitChange || slices.ContainsFunc(calls(), changesAnything) || !strings.Contains(errOut, tc.says) || strings.Contains(out, "linked to") {
					t.Errorf("pluxy link: exit %d after %v, want %d, nothing changed and %q:\n%s%s", code, calls(), exitChange, tc.says, out, errOut)
				}
				srv, calls = scriptedCore(t, replies())
				w, asked := setupAt(srv.URL, "\ny\nall\n")
				if err := w.linkStep(); err == nil || !strings.Contains(err.Error(), tc.says) || slices.ContainsFunc(calls(), changesAnything) || strings.Contains(asked.String(), "Which ones") {
					t.Errorf("setup: %v after %v, want it stopped and nothing changed:\n%s", err, calls(), asked)
				}
			})
		}
	}
}

func TestAnAnsweredRequestIsTheOneAsked(t *testing.T) {
	shortLinkWaits(t)
	for name, tc := range map[string]struct {
		now  string
		code int
		says string
	}{
		"approved":                      {linkedHere, exitOK, "linked to your home, server"},
		"declined":                      {`{"state":"none","ended":{"why":"declined","message":"the home declined the link request",` + askedHome + `}}`, exitChange, "the home declined the link request"},
		"another home declined another": {`{"state":"none","ended":{"why":"declined","message":"the home declined the link request",` + otherHome + `}}`, exitFailed, "the link request ended"},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := scriptedCore(t, map[string][]cannedReply{"POST /link": {{http.StatusAccepted, waitingHere}}, "GET /link": {ok(waitingHere), ok(tc.now)}, "GET /accounts": {listed()}})
			out, errOut, code := runLogs(srv, false, "link", "192.168.1.20")
			if code != tc.code || !strings.Contains(out+errOut, tc.says) {
				t.Errorf("exit %d, want %d saying %q:\n%s%s", code, tc.code, tc.says, out, errOut)
			}
		})
	}
}

func TestStoppingWithdrawsOnlyTheRequestOfThisCommand(t *testing.T) {
	const own = "DELETE /link/requests/amber-otter-maple"
	notFound := cannedReply{http.StatusNotFound, apiError("not_found", "no such link request")}
	failed := cannedReply{http.StatusInternalServerError, apiError("internal", "it broke")}
	for name, tc := range map[string]struct {
		withdraw cannedReply
		now      string
		says     string
	}{
		"it waits":                            {ok(`{"state":"none"}`), waitingHere, "the link request was withdrawn"},
		"it waits on an older core":           {notFound, waitingHere, "still waits, and that home can still approve it: the core here is older than this command and can only withdraw whichever request waits; pluxy link status shows it, and while its match phrase is amber-otter-maple, pluxy unlink withdraws it"},
		"withdrawing it fails":                {failed, waitingHere, "whether the link request still waits is not known"},
		"another home's request waits":        {notFound, waitingOther, "a later one, to attic (http://192.168.1.30:7589), was left waiting"},
		"a later request to that home":        {notFound, waitingAgain, "a later one, to server (http://192.168.1.20:7589), was left waiting"},
		"it was approved":                     {notFound, linkedHere, "had approved the request already"},
		"linked to another home":              {notFound, linkedOther, "the later link to attic (http://192.168.1.30:7589) was left as it is"},
		"linked there by a later request":     {notFound, linkedAgain, "the later link to server (http://192.168.1.20:7589) was left as it is"},
		"nothing waits and nothing is linked": {notFound, `{"state":"none"}`, "the link request had ended already"},
	} {
		t.Run(name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{"POST /link": {{http.StatusAccepted, waitingHere}}, "GET /link": {ok(tc.now)}, own: {tc.withdraw}, "DELETE /link": {ok(`{"state":"none"}`)}})
			ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer stop()
			x := &invocation{ctx: ctx, client: &management.Client{URL: srv.URL, Key: "k"}, stdout: io.Discard, stderr: io.Discard}
			err := linkTo(x, "192.168.1.20")
			if err == nil || !strings.Contains(err.Error(), tc.says) || slices.Contains(calls(), "DELETE /link") || !slices.Contains(calls(), own) {
				t.Errorf("stopped with %v after %v, want %q and no request but its own withdrawn", err, calls(), tc.says)
			}
		})
	}
}

func TestTheAccountsAskedAboutAreTheOnesSent(t *testing.T) {
	shortLinkWaits(t)
	const replaced = `{"id":"mine","source":"login","name":"you@example.test","only_here":true,"created_at":"2026-12-24T15:12:40Z","version":1,"sign_in":"77ff"}`
	for core, tc := range map[string]struct{ status, then, account, sent string }{
		"this core": {`"accounts_here":[{"id":"mine","name":"me@example.test","sign_in":"5a01","only_here":true,"going":false}]`, `"accounts_here":[{"id":"mine","name":"you@example.test","sign_in":"77ff","only_here":true,"going":false}]`, replaced, `"sign_in":"77ff"`},
	} {
		t.Run(core, func(t *testing.T) {
			saying := func(accounts string) cannedReply {
				return ok(strings.TrimSuffix(linkedHere, "}") + "," + accounts + "}")
			}
			for _, how := range []string{"pluxy link", "setup"} {
				canned, _ := scriptedCore(t, map[string][]cannedReply{"POST /link": {{http.StatusAccepted, waitingHere}}, "GET /link": {saying(tc.status), saying(tc.then)}, "GET /accounts": {listed(tc.account)},
					"GET /link/homes": {ok(homesFound)}, "PATCH /accounts/mine": {ok(`{}`)}})
				var mu sync.Mutex
				var sent []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodPatch {
						b, _ := io.ReadAll(r.Body)
						mu.Lock()
						sent = append(sent, string(b))
						mu.Unlock()
					}
					canned.Config.Handler.ServeHTTP(w, r)
				}))
				defer srv.Close()
				w, errOut := setupAt(srv.URL, "\ny\nall\n")
				if how == "setup" {
					_ = w.linkStep()
				} else {
					w, errOut = setupAt(srv.URL, "all\n")
					_ = linkTo(w.x, "192.168.1.20")
				}
				mu.Lock()
				if shown := errOut.String(); !strings.Contains(shown, "1. you@example.test (mine)") || strings.Contains(shown, "me@example.test") {
					t.Errorf("%s asked about another account than the one there:\n%s", how, shown)
				}
				if len(sent) == 0 || !strings.Contains(sent[len(sent)-1], tc.sent) {
					t.Errorf("%s sent %q, want the account it showed (%s)", how, sent, tc.sent)
				}
				mu.Unlock()
			}
		})
	}
}

func TestAnAccountChosenBeforeTheLinkWasReplacedIsNotSent(t *testing.T) {
	shortLinkWaits(t)
	for name, tc := range map[string]struct{ account, now, says string }{
		"that home again":                  {chosenOne, linkedAgain, "was unlinked and linked to that home again after it was chosen"},
		"another home":                     {chosenOne, linkedOther, "the link to your home ended"},
		"that home again on an older core": {olderOne, linkedAgain, errOlder.Error()},
		"another home on an older core":    {olderOne, linkedOther, "the link to your home ended"},
	} {
		t.Run(name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{"POST /link": {{http.StatusAccepted, waitingHere}}, "GET /link": {ok(linkedHere), ok(tc.now)}, "GET /accounts": {listed(tc.account)}})
			_, errOut, code := runLogs(srv, false, "link", "192.168.1.20", "--move-accounts", "mine")
			if code != exitChange || slices.ContainsFunc(calls(), changesAnything) || !strings.Contains(errOut, tc.says) {
				t.Errorf("exit %d after %v, want %d and nothing sent, saying %q:\n%s", code, calls(), exitChange, tc.says, errOut)
			}
		})
	}
}

func TestSetupStopsIfTheLinkChangesWhileChoosingAccounts(t *testing.T) {
	shortLinkWaits(t)
	for name, now := range map[string]string{
		"unlinked":                      `{"state":"none"}`,
		"another home":                  linkedOther,
		"another link to the same home": linkedAgain,
	} {
		for _, choice := range []string{"all", "none"} {
			t.Run(name+"/"+choice, func(t *testing.T) {
				srv, calls := scriptedCore(t, map[string][]cannedReply{
					"GET /link/homes": {ok(homesFound)},
					"POST /link":      {{http.StatusAccepted, waitingHere}},
					"GET /link":       {ok(linkedHere), ok(now)},
					"GET /accounts":   {listed(chosenOne)},
				})
				w, _ := setupAt(srv.URL, "\ny\n"+choice+"\n")
				err := w.linkStep()
				if err == nil || exitCode(err, false) != exitChange || !strings.Contains(err.Error(), "link") || slices.ContainsFunc(calls(), changesAnything) {
					t.Fatalf("setup returned %v after %v, want it stopped with no account sent", err, calls())
				}
			})
		}
	}
}

func TestSetupStopsWhenApprovalIsUncertain(t *testing.T) {
	shortLinkWaits(t)
	unavailable := cannedReply{http.StatusServiceUnavailable, apiError("unavailable", "try again")}
	for name, tc := range map[string]struct{ poll, now cannedReply }{
		"still waiting":  {unavailable, ok(waitingHere)},
		"already linked": {ok(`{"state":"wait`), ok(linkedHere)},
		"unknown":        {unavailable, unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			srv, calls := scriptedCore(t, map[string][]cannedReply{
				"GET /setup": {ok(`{"first_run":true}`)}, "GET /status": {ok(`{}`)},
				"GET /devices": {ok(`{}`)}, "GET /accounts": {listed()},
				"GET /link":  {ok(`{"state":"none"}`), tc.poll, tc.now},
				"POST /link": {{http.StatusAccepted, waitingHere}},
			})
			w, asked := setupAt(srv.URL, "2\nhttp://192.168.1.20:7589\nback\n\n")
			var out bytes.Buffer
			w.x.stdout = &out
			err := w.run()
			if err == nil || strings.Count(asked.String(), "Join code or address") != 1 || slices.ContainsFunc(calls(), changesAnything) {
				t.Fatalf("setup returned %v after %v\n%s%s", err, calls(), out.String(), asked.String())
			}
			wantAll(t, "error", err.Error(), "pluxy link status", "pluxy unlink")
			wantNone(t, "stdout", out.String(), "Nothing linked", "1/5 Found", "1/2 Tools")
		})
	}
}
