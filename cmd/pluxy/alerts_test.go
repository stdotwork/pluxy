package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAlertAndSpendingViews(t *testing.T) {
	replies := map[string]string{
		"alerts":   `{"revision":4,"rules":{"low":12,"spend":7.5,"requests":80,"login":true,"offline":["workstation"]},"connected":true,"failure":"Receiver unavailable"}`,
		"spending": `{"revision":7,"limits":[{"by":"account","id":"office","action":"stop","period":"day","spent":20.1,"usd":20,"reset":"2027-01-01T00:00:00Z"},{"by":"key","id":"tool","period":"month","action":"warn","spent":3,"usd":10,"reset":"2027-02-01T00:00:00Z"}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, replies[strings.TrimPrefix(r.URL.Path, "/v0/management/")])
	}))
	defer srv.Close()
	env := func(k string) string { return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k] }
	for name, want := range map[string][]string{
		"alerts":   {"12%", "$7.50", "80", "workstation", "Receiver unavailable"},
		"spending": {"office", "$20.10", "stopped", "tool", "$10.00", "$7.00", "warn"},
	} {
		for _, raw := range []bool{false, true} {
			args := []string{name}
			if raw {
				args = append(args, "--json")
			}
			var out, errOut strings.Builder
			if code := runCLI(args, &out, &errOut, env); code != 0 {
				t.Fatal(code, errOut.String())
			}
			if raw {
				if !json.Valid([]byte(out.String())) || strings.TrimSpace(out.String()) != replies[name] {
					t.Fatal(out.String())
				}
				continue
			}
			for _, word := range want {
				if !strings.Contains(out.String(), word) {
					t.Errorf("%s lacks %q: %s", name, word, out.String())
				}
			}
		}
	}
}
