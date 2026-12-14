package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestAccountQuotaWithNothingToReportIsNotAFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/management/accounts/key/quota":
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"error":{"code":"unsupported","message":"an API key has no plan usage to report"}}`))
		case "/v0/management/accounts/off/quota":
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":{"code":"conflict","message":"account \"off\" is turned off and has no usage reading kept; turn it on (pluxy account enable off) to read its usage"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nothing here"}}`))
		}
	}))
	defer srv.Close()
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		}
		code := runCLI(args, &out, &errOut, env)
		return out.String(), errOut.String(), code
	}
	out, errOut, code := run("account", "quota", "key")
	if code != 0 || out != "no usage to report: an API key has no plan usage to report\n" || errOut != "" {
		t.Errorf("account quota key: %d %q %q, want exit 0 and the plain line", code, out, errOut)
	}
	out, errOut, code = run("account", "quota", "key", "--json")
	if code != 0 || out != `{"message":"an API key has no plan usage to report","quota":null}`+"\n" || errOut != "" {
		t.Errorf("account quota key --json: %d %q %q, want exit 0 and the object", code, out, errOut)
	}
	out, errOut, code = run("account", "quota", "off")
	if code != 1 || out != "" || !strings.Contains(errOut, "is turned off") || !strings.Contains(errOut, "pluxy account enable off") {
		t.Errorf("account quota off: %d %q %q, want exit 1 and how to turn it on", code, out, errOut)
	}
}

func TestQuotaAmountWordsMoneyAndCreditsLikeThePanel(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		name string
		l    protocol.QuotaLimit
		want string
	}{
		{"credits left", protocol.QuotaLimit{Unit: "credits", Remaining: f(12.5)}, "12.5 credits left"},
		{"dollars left", protocol.QuotaLimit{Unit: "usd", Remaining: f(25)}, "$25.00 left"},
		{"dollars used of a limit", protocol.QuotaLimit{Unit: "usd", Used: f(5), Limit: f(30), Remaining: f(25)}, "$5.00 / $30.00 · $25.00 left"},
		{"credits used of a limit", protocol.QuotaLimit{Unit: "credits", Used: f(5), Limit: f(30)}, "5 / 30 credits"},
	} {
		if got := quotaAmount(c.l); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
