package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPiecesPrintsShapesSuggestionsAndEscapesTerminal(t *testing.T) {
	var gotQuery url.Values
	reply := `{"slot":"home.card","pieces":[` +
		`{"package":"acme/guard","id":"blocked","title":"Blocked","shape":"stat","source":"counter","data":{"value":12,"unit":"keys","label":"today","delta":3}},` +
		`{"package":"acme/quota","id":"pool","title":"Pool","shape":"meters","source":"quota.pool","data":{"items":[{"label":"5 hours","used_percent":42},{"label":"tokens","used":50,"limit":100,"unit":"k"}]}},` +
		`{"package":"acme/alerts","id":"recent","title":"Recent","shape":"list","source":"program","data":{"items":[{"title":"Low quota","badge":"warn"},{"title":"Recovered"}]}},` +
		`{"package":"acme/chart","id":"trend","title":"Trend","shape":"chart","source":"counter","data":{"kind":"bar","unit":"reqs","series":[{"label":"matched","points":[[1700000000,1],[1700003600,2]]}]}},` +
		`{"package":"acme/trace","id":"tags","title":"Tags","shape":"annotations","source":"program","data":{"items":[{"label":"tier","value":"pro"}]},"stale":true,"error":{"code":"timeout","message":"slow"}},` +
		`{"package":"acme/broken","id":"bad","title":"Bad","shape":"stat","source":"program","bad":"value must be set"},` +
		`{"package":"acme/down","id":"err","title":"Down","shape":"stat","source":"program","error":{"code":"crashed","message":"program exited"}}` +
		`],"suggestions":[{"id":"pluxy/secret-guard","version":"1.0.0","title":"Secret guard","summary":"Scans prompts"}],"more":2,"suggestions_error":"registry offline"}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)

	out, errOut, code := runWithTerminals(srv, false, false, nil, "pieces", "home.card", "--package", "acme/guard")
	if code != exitOK {
		t.Fatalf("pieces: exit %d, out %q, err %q", code, out, errOut)
	}
	if gotQuery.Get("slot") != "home.card" || gotQuery.Get("package") != "acme/guard" {
		t.Errorf("query = %v", gotQuery)
	}
	mustContain(t, "pieces", out,
		"12 keys today (+3)",
		"Average usage by account", "5 hours 42% used, tokens 50/100 k",
		"2 items: Low quota [warn]",
		"bar: matched (2 pts)",
		"tier=pro (stale: slow)",
		"bad: value must be set",
		"error: program exited",
		"suggested packages:",
		"pluxy/secret-guard",
		"and 2 more",
	)
	if !strings.Contains(errOut, "suggestions could not be read: registry offline") {
		t.Errorf("stderr = %q, want suggestions_error", errOut)
	}

	out, errOut, code = runWithTerminals(srv, false, false, nil, "pieces", "account.detail", "--account", "acc_1", "--request", "20261202093000-0123456789abcdef", "--json")
	if code != exitOK || errOut != "" || !strings.Contains(out, `"slot":"home.card"`) {
		t.Fatalf("pieces --json: exit %d, out %q, err %q", code, out, errOut)
	}
	if gotQuery.Get("slot") != "account.detail" || gotQuery.Get("account") != "acc_1" || gotQuery.Get("request") != "20261202093000-0123456789abcdef" {
		t.Errorf("query = %v", gotQuery)
	}

	foreignReply := `{"slot":"home.card","pieces":[{"package":"acme/x","id":"p1","title":` + mustJSONString(t, foreignSample) + `,"shape":"stat","data":{"value":1,"label":` + mustJSONString(t, foreignSample) + `}}]}`
	foreignSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(foreignReply))
	}))
	t.Cleanup(foreignSrv.Close)
	out, _, code = runWithTerminalsTTY(foreignSrv, true, true, false, nil, "pieces", "home.card")
	if code != exitOK {
		t.Fatalf("pieces terminal: exit %d", code)
	}
	assertNoRawControls(t, "stdout", out)

	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"slot":"tray","pieces":[],"suggestions":[]}`))
	}))
	t.Cleanup(emptySrv.Close)
	out, errOut, code = runWithTerminals(emptySrv, false, false, nil, "pieces", "tray")
	if code != exitOK || errOut != "" || !strings.Contains(out, "no pieces for tray") {
		t.Errorf("empty pieces: exit %d, out %q, err %q", code, out, errOut)
	}

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("slot") == "bad" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(apiError("invalid_request", "slot must be one of home.card")))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(apiError("not_found", `no account "acc_missing"`)))
	}))
	t.Cleanup(errSrv.Close)
	if _, _, code := runWithTerminals(errSrv, false, false, nil, "pieces", "bad"); code != exitUsage {
		t.Errorf("bad slot: exit %d, want %d", code, exitUsage)
	}
	if _, errOut, code := runWithTerminals(errSrv, false, false, nil, "pieces", "account.detail", "--account", "acc_missing"); code != exitNotFound || !strings.Contains(errOut, "pluxy account list") {
		t.Errorf("missing account: exit %d, err %q, want exit %d with hint", code, errOut, exitNotFound)
	}
}
