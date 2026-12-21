package main

import (
	"bytes"
	"github.com/stdotwork/pluxy/internal/route"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func routeServer(t *testing.T, bodies map[string]string) (run func(args ...string) (string, string, int), queries func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.RawQuery)
		mu.Unlock()
		body, ok := bodies[r.URL.Query().Get("model")]
		if !ok || r.URL.Query().Get("account") == "nobody" {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"no account \"nobody\": pluxy account list shows them"}}`))
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	run = func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(args, &out, &errOut, func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		})
		return out.String(), errOut.String(), code
	}
	queries = func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
	return run, queries
}

func localTime(t *testing.T, s string) string {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at.Local().Format(time.DateTime)
}

func squeeze(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.Join(lines, "\n")
}

const routeReply = `{"model":"opus","strategy":"round-robin","decided_by":"acme/pacer","affinity":true,"tries_at_most":2,
"order":[
{"id":"a1","name":"Work Max","account":"acc_1","provider":"pluxy/claude","model":"claude-opus-4-7","pick":"round-robin","via":{"alias":"claude-opus-4-7"},"quota":{"label":"5-hour","left_percent":30,"read_at":"2026-11-20T08:00:00Z"}},
{"id":"a2","name":"Home","account":"acc_2","provider":"pluxy/claude","model":"claude-opus-4-7","pick":"only-free","via":{"prefix":"team"},"check":true},
{"id":"a3","account":"acc_3","provider":"pluxy/claude","model":"claude-opus-4-7","pick":"backup","extension":{"state":"crashed","until":"2026-11-20T09:00:00Z","why":"exit 2"}}],
"left_out":[
{"id":"b1","name":"Spare","account":"acc_4","provider":"pluxy/claude","state":"cooling","until":"2026-11-20T10:00:00Z","reason":"paused","why":"claude failed 3 times in a row (status 500): paused"},
{"id":"b2","name":"Old","account":"acc_5","provider":"pluxy/claude","state":"ok","reason":"excluded","why":"excluded_models has \"claude-*\"","rule":"claude-*"},
{"id":"n1","name":"Codex","account":"acc_6","provider":"pluxy/codex","state":"ok","reason":"not_offered","why":"does not offer this model"}],
"providers_off":[{"provider":"pluxy/gemini","state":"turned_off","accounts":["g1","g2"]},{"provider":"pluxy/xai","state":"not_installed","accounts":["x1"]},{"provider":"pluxy/kimi","state":"not_running","accounts":["k1"]}]}`

func TestRouteOutput(t *testing.T) {
	run, queries := routeServer(t, map[string]string{"opus": routeReply})
	out, errOut, code := run("route", "opus")
	want := "acme/pacer picks among the first group when the request arrives; without it pluxy uses this order\n" +
		"\n" +
		"TRY NAME PROVIDER MODEL WHY QUOTA NOTE\n" +
		"1 Work Max pluxy/claude claude-opus-4-7 (alias) takes turns 30% of 5-hour left -\n" +
		"2 Home pluxy/claude claude-opus-4-7 (via prefix team/) takes turns - on trial\n" +
		"3 a3 pluxy/claude claude-opus-4-7 backup - provider crashed until " + localTime(t, "2026-11-20T09:00:00Z") + ": tries it and moves on\n" +
		"a request stops after 2 tries (routing.max_attempts)\n" +
		"a conversation already under way stays on its account\n" +
		"\n" +
		"left out:\n" +
		"NAME PROVIDER REASON UNTIL DETAIL\n" +
		"Spare pluxy/claude provider paused " + localTime(t, "2026-11-20T10:00:00Z") + " claude failed 3 times in a row (status 500): paused\n" +
		"Old pluxy/claude excluded - excluded_models has \"claude-*\"\n" +
		"Codex does not offer opus\n" +
		"\n" +
		"2 accounts of pluxy/gemini are not considered: the provider is turned off\n" +
		"1 account of pluxy/xai is not considered: the provider is not installed\n" +
		"1 account of pluxy/kimi is not considered: the provider is not running\n"
	if code != exitOK || errOut != "" || squeeze(out) != want {
		t.Errorf("route opus: code=%d err=%q\ngot:\n%s\nwant (spacing squeezed):\n%s", code, errOut, out, want)
	}
	if got := queries(); !slices.Equal(got, []string{"model=opus"}) {
		t.Errorf("queries %q, want no account without --account", got)
	}
	if out, errOut, code := run("route", "opus", "--json"); code != exitOK || errOut != "" || out != routeReply {
		t.Errorf("route opus --json: code=%d err=%q, want the body unchanged:\n%s", code, errOut, out)
	}
}

func TestRouteNamedAccount(t *testing.T) {
	run, queries := routeServer(t, map[string]string{"opus": `{"model":"opus","account":"acc_1","strategy":"soonest-reset","affinity":false,
"order":[{"id":"a1","name":"Work","account":"acc_1","provider":"p","model":"opus","pick":"pinned","rank":{}}],
"left_out":[{"id":"a2","name":"Home","account":"acc_2","provider":"p","state":"ok","reason":"not_pinned","why":"the request names account acc_1","rule":"acc_1"}]}`})
	out, errOut, code := run("route", "opus", "--account", "acc_1")
	want := "the request names account acc_1, so no other account is tried\n" +
		"\n" +
		"TRY NAME PROVIDER MODEL WHY QUOTA RESET\n" +
		"1 Work p opus pinned - none known\n" +
		"\n" +
		"left out:\n" +
		"NAME PROVIDER REASON UNTIL DETAIL\n" +
		"Home p not the named account - the request names account acc_1\n"
	if code != exitOK || errOut != "" || squeeze(out) != want {
		t.Errorf("route --account: code=%d err=%q out:\n%s", code, errOut, out)
	}
	if got := queries(); !slices.Equal(got, []string{"account=acc_1&model=opus"}) {
		t.Errorf("queries %q", got)
	}
	if out, errOut, code := run("route", "opus", "--account", "nobody"); code != exitNotFound || out != "" || !strings.Contains(errOut, `no account "nobody"`) {
		t.Errorf("route --account nobody: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestRouteAccountsThatDoNotOfferTheModel(t *testing.T) {
	miss := func(names ...string) string {
		var parts []string
		for _, n := range names {
			parts = append(parts, `{"id":"`+n+`","name":"`+n+`","account":"acc","provider":"p","state":"ok","reason":"not_offered"}`)
		}
		return strings.Join(parts, ",")
	}
	served := `"order":[{"id":"s","account":"acc_s","provider":"p","model":"m","pick":"only"}],`
	run, _ := routeServer(t, map[string]string{
		"two":     `{"model":"two",` + served + `"left_out":[` + miss("A", "B") + `]}`,
		"three":   `{"model":"three",` + served + `"left_out":[` + miss("A", "B", "C") + `]}`,
		"four":    `{"model":"four",` + served + `"left_out":[` + miss("A", "B", "C", "D") + `]}`,
		"nobody":  `{"model":"nobody","order":[],"left_out":[` + miss("A", "B") + `]}`,
		"off":     `{"model":"off","order":[],"left_out":[],"providers_off":[{"provider":"p/q","state":"turned_off","accounts":["z"]}]}`,
		"chained": `{"model":"chained","chain":[{"model":"x"},{"model":"y"}],"order":[],"left_out":[` + miss("A") + `]}`,
		"virtual": `{"model":"virtual","virtual":"acme/auto","order":[],"left_out":[]}`,
		"stepped": `{"model":"stepped","chain":[{"model":"x"}],"order":[{"id":"s","account":"acc_s","provider":"p","model":"x","step":1,"pick":"only"}],"left_out":[{"id":"w","account":"acc_w","provider":"p","state":"ok","reason":"weight_zero","step":1}]}`,
		"once":    `{"model":"once",` + served + `"tries_at_most":1,"left_out":[]}`,
	})
	for model, line := range map[string]string{
		"two":   "left out:\nA and B do not offer two\n",
		"three": "left out:\nA, B and C do not offer three\n",
		"four":  "left out:\n4 accounts do not offer four\n",
	} {
		if out, errOut, code := run("route", model); code != exitOK || errOut != "" || !strings.HasSuffix(out, line) || strings.Contains(out, "REASON") {
			t.Errorf("route %s: code=%d err=%q out:\n%s", model, code, errOut, out)
		}
	}
	if out, errOut, code := run("route", "nobody"); code != exitNotFound || out != "" || !strings.Contains(errOut, "no account serves nobody. See pluxy model list.") {
		t.Errorf("route nobody: code=%d out=%q err=%q", code, out, errOut)
	}
	if out, errOut, code := run("route", "off"); code != exitNotFound || out != "\n1 account of p/q is not considered: the provider is turned off\n" || !strings.Contains(errOut, "no account serves off") {
		t.Errorf("route off: code=%d out=%q err=%q", code, out, errOut)
	}
	for model, reply := range map[string]string{
		"nobody": `{"model":"nobody","order":[],"left_out":[` + miss("A", "B") + `]}`,
		"off":    `{"model":"off","order":[],"left_out":[],"providers_off":[{"provider":"p/q","state":"turned_off","accounts":["z"]}]}`,
	} {
		wantErr := `{"error":{"code":"not_found","message":"no account serves ` + model + `. See pluxy model list."}}` + "\n"
		if out, errOut, code := run("route", model, "--json"); code != exitNotFound || out != reply || errOut != wantErr {
			t.Errorf("route %s --json: code=%d out=%q err=%q, want the reply on stdout and %q on stderr", model, code, out, errOut, wantErr)
		}
	}
	if out, _, code := run("route", "chained"); code != exitOK || squeeze(out) != "chain chained: x -> y\n\nno account would be tried for chained\n\nleft out:\nA does not offer a model of chain chained\n" {
		t.Errorf("route chained: code=%d out:\n%s", code, out)
	}
	if out, _, code := run("route", "virtual"); code != exitOK || out != "virtual is a virtual model: acme/auto chooses the real model for each request when it arrives\n" {
		t.Errorf("route virtual: code=%d out=%q", code, out)
	}
	want := "chain stepped: x\n\nSTEP TRY NAME PROVIDER MODEL WHY QUOTA\n1 1 s p x only account -\n\nleft out:\nSTEP NAME PROVIDER REASON UNTIL DETAIL\n1 w p weight 0 - -\n"
	if out, _, code := run("route", "stepped"); code != exitOK || squeeze(out) != want {
		t.Errorf("route stepped: code=%d out:\n%s", code, out)
	}
	if out, _, code := run("route", "once"); code != exitOK || !strings.HasSuffix(out, "a request stops after 1 try (routing.max_attempts)\n") {
		t.Errorf("route once: code=%d out:\n%s", code, out)
	}
}

func TestRouteNamesTheProviderOfAnAccountWhoseNameIsShared(t *testing.T) {
	run, _ := routeServer(t, map[string]string{"heavy": `{"model":"heavy","session":"s1","affinity":true,
"bound":{"id":"c1","name":"sam@example.com","account":"acc_c1","model":"heavy","expires":"2026-11-20T09:00:00Z"},
"order":[{"id":"c1","name":"sam@example.com","account":"acc_c1","provider":"pluxy/codex","model":"heavy","pick":"only"}],
"left_out":[
{"id":"x1","name":"sam@example.com","account":"acc_x1","provider":"pluxy/xai","state":"ok","reason":"not_offered"},
{"id":"x2","name":"pat@example.com","account":"acc_x2","provider":"pluxy/xai","state":"ok","reason":"not_offered"},
{"id":"x3","name":"pat@example.com","account":"acc_x3","provider":"pluxy/xai","state":"ok","reason":"not_offered"}]}`,
		"pinned": `{"model":"pinned","session":"s2","affinity":true,
"session_pin":{"id":"c1","name":"sam@example.com","account":"acc_c1","expires":"2026-11-20T09:00:00Z","applies":true},
"order":[{"id":"c1","name":"sam@example.com","account":"acc_c1","provider":"pluxy/codex","model":"pinned","pick":"pinned"}],
"left_out":[{"id":"x1","name":"sam@example.com","account":"acc_x1","provider":"pluxy/xai","state":"ok","reason":"not_offered"}]}`})
	out, errOut, code := run("route", "heavy", "--session", "s1")
	want := "session s1 is bound to sam@example.com (pluxy/codex) (heavy) until " + localTime(t, "2026-11-20T09:00:00Z") + ", so it is tried first\n" +
		"\n" +
		"TRY NAME PROVIDER MODEL WHY QUOTA\n" +
		"1 sam@example.com pluxy/codex heavy only account -\n" +
		"\n" +
		"left out:\n" +
		"sam@example.com (pluxy/xai), pat@example.com (x2) and pat@example.com (x3) do not offer heavy\n"
	if code != exitOK || errOut != "" || squeeze(out) != want {
		t.Errorf("route heavy: code=%d err=%q\ngot:\n%s\nwant (spacing squeezed):\n%s", code, errOut, out, want)
	}
	pinned := "session s2 is pinned to sam@example.com (pluxy/codex) until " + localTime(t, "2026-11-20T09:00:00Z") + ", so no other account is tried\n"
	if out, errOut, code := run("route", "pinned", "--session", "s2"); code != exitOK || errOut != "" || !strings.HasPrefix(out, pinned) || !strings.Contains(out, "sam@example.com (pluxy/xai) does not offer pinned\n") {
		t.Errorf("route pinned: code=%d err=%q out:\n%s", code, errOut, out)
	}
}

func TestRouteNamesTheKindOrTheProviderThatServesTheModel(t *testing.T) {
	run, _ := routeServer(t, map[string]string{"m": `{"model":"m","order":[{"id":"s","name":"Sub","account":"acc_s","provider":"pluxy/claude","model":"m","pick":"only"}],
"left_out":[
{"id":"k","name":"Key","account":"acc_k","provider":"pluxy/claude","state":"ok","reason":"other_pool","why":"this model goes to pluxy/claude subscription accounts","rule":"pluxy/claude oauth"},
{"id":"x","name":"Other","account":"acc_x","provider":"pluxy/codex","state":"ok","reason":"other_pool","why":"this model goes to pluxy/claude subscription accounts","rule":"pluxy/claude oauth"}]}`})
	out, errOut, code := run("route", "m")
	want := "left out:\n" +
		"NAME PROVIDER REASON UNTIL DETAIL\n" +
		"Key pluxy/claude other kind of access - this model goes to pluxy/claude subscription accounts\n" +
		"Other pluxy/codex other provider - this model goes to pluxy/claude subscription accounts\n"
	if code != exitOK || errOut != "" || !strings.HasSuffix(squeeze(out), want) {
		t.Errorf("route m: code=%d err=%q out:\n%s\nwant the end (spacing squeezed):\n%s", code, errOut, out, want)
	}
}

func TestRouteSessionPackageOrderAndVirtualModel(t *testing.T) {
	run, queries := routeServer(t, map[string]string{
		"opus": `{"model":"opus","session":"conv-1","strategy":"round-robin","decided_by":"acme/pace/weekly","affinity":true,
"bound":{"id":"a2","name":"Home","account":"acc_2","model":"claude-opus-4-7","expires":"2026-11-20T09:00:00Z"},
"order":[{"id":"a2","name":"Home","account":"acc_2","provider":"p","model":"opus","pick":"session"},
{"id":"a3","name":"Spare","account":"acc_3","provider":"p","model":"opus","pick":"acme/pace/weekly"},
{"id":"a1","name":"Work","account":"acc_1","provider":"p","model":"opus","pick":"only-free"}],"left_out":[]}`,
		"sonnet": `{"model":"sonnet","session":"conv-2","strategy":"round-robin","affinity":true,
"bound":{"id":"a2","name":"Home","account":"acc_2","model":"sonnet","expires":"2026-11-20T09:00:00Z"},
"order":[{"id":"a1","name":"Work","account":"acc_1","provider":"p","model":"sonnet","pick":"only"}],"left_out":[]}`,
		"auto": `{"model":"auto","virtual":"acme/auto/auto","chain":[{"model":"fast"},{"model":"strong"}],"strategy":"round-robin","affinity":false,
"order":[{"id":"f","account":"acc_f","provider":"p","model":"fast","step":1,"pick":"only"},{"id":"s","account":"acc_s","provider":"p","model":"strong","step":2,"pick":"only"}],"left_out":[]}`,
		"older": `{"model":"older","session":"conv-3","virtual":"acme/auto/auto","strategy":"round-robin","affinity":true,
"bound":{"id":"s","name":"Strong","account":"acc_s","model":"strong","expires":"2026-11-20T09:00:00Z"},"order":[],"left_out":[]}`,
		"fell": `{"model":"fell","virtual":"acme/auto/auto","fallback":true,"chain":[{"model":"fast"}],"strategy":"round-robin","affinity":false,
"order":[{"id":"f","account":"acc_f","provider":"p","model":"fast","step":1,"pick":"only"}],"left_out":[]}`,
	})
	out, errOut, code := run("route", "opus", "--session", "conv-1")
	want := "acme/pace/weekly ordered the first group when asked now; it is asked again when the request arrives\n" +
		"session conv-1 is bound to Home (claude-opus-4-7) until " + localTime(t, "2026-11-20T09:00:00Z") + ", so it is tried first\n" +
		"\n" +
		"TRY NAME PROVIDER MODEL WHY QUOTA\n" +
		"1 Home p opus session -\n" +
		"2 Spare p opus acme/pace/weekly -\n" +
		"3 Work p opus takes turns -\n"
	if code != exitOK || errOut != "" || squeeze(out) != want {
		t.Errorf("route --session: code=%d err=%q\ngot:\n%s\nwant (spacing squeezed):\n%s", code, errOut, out, want)
	}
	if got := queries(); !slices.Equal(got, []string{"model=opus&session=conv-1"}) {
		t.Errorf("queries %q", got)
	}
	if out, _, _ := run("route", "sonnet", "--session", "conv-2"); !strings.Contains(out, "session conv-2 is bound to Home (sonnet) until "+localTime(t, "2026-11-20T09:00:00Z")+", which cannot take the request now\n") {
		t.Errorf("route sonnet --session: %s", out)
	}
	if out, _, code := run("route", "auto"); code != exitOK || !strings.HasPrefix(squeeze(out), "auto is a virtual model: asked now, acme/auto/auto would try fast -> strong\n\nSTEP TRY NAME") {
		t.Errorf("route auto: code=%d out:\n%s", code, out)
	}
	wantOlder := "older is a virtual model: acme/auto/auto chooses the real model for each request when it arrives\n" +
		"session conv-3 is bound to Strong (strong) until " + localTime(t, "2026-11-20T09:00:00Z") + "\n"
	if out, _, code := run("route", "older", "--session", "conv-3"); code != exitOK || out != wantOlder {
		t.Errorf("route older --session: code=%d out:\n%s", code, out)
	}
	if out, _, code := run("route", "fell"); code != exitOK || !strings.HasPrefix(out, "fell is a virtual model: acme/auto/auto gave no model an account serves, or could not be asked now, so a request goes to its fallback model fast\n") {
		t.Errorf("route fell: code=%d out:\n%s", code, out)
	}
}

func TestRouteSaysWhyASessionPinDoesNotApply(t *testing.T) {
	pin := `"session":"s1","session_pin":{"id":"alpha-2","name":"alpha-2","account":"acc_2","expires":"2026-11-20T09:00:00Z","applies":false},"strategy":"round-robin","affinity":true,"left_out":[]`
	run, _ := routeServer(t, map[string]string{
		"fake-model":  `{"model":"fake-model",` + pin + `,"order":[{"id":"local-1","account":"acc_1","provider":"test/local","model":"fake-model","pick":"only"}]}`,
		"alpha-model": `{"model":"alpha-model",` + pin + `,"order":[{"id":"beta-1","account":"acc_3","provider":"test/beta","model":"alpha-model","pick":"only"}],"providers_off":[{"provider":"test/alpha","state":"turned_off","accounts":["alpha-1","alpha-2"]}]}`,
	})
	for model, want := range map[string]string{
		"fake-model":  "session s1 is pinned to alpha-2, which does not serve fake-model, so the pin does not apply to it\n",
		"alpha-model": "session s1 is pinned to alpha-2, whose provider is turned off, so the pin does not apply to it\n",
	} {
		if out, errOut, code := run("route", model, "--session", "s1"); code != exitOK || errOut != "" || !strings.HasPrefix(out, want) {
			t.Errorf("route %s --session s1: code=%d err=%q out:\n%s\nwant it to start with %q", model, code, errOut, out, want)
		}
	}
}

func TestRouteQuotaShowsAWholePercent(t *testing.T) {
	for _, c := range []struct {
		left float64
		want string
	}{
		{57.5, "58% of Weekly limit left"},
		{0.3, "1% of Weekly limit left"},
		{0, "0% of Weekly limit left"},
		{100, "100% of Weekly limit left"},
	} {
		if got := routeQuota(&route.PlanQuota{Label: "Weekly limit", LeftPercent: c.left}); got != c.want {
			t.Errorf("routeQuota(%v) = %q, want %q", c.left, got, c.want)
		}
	}
}
