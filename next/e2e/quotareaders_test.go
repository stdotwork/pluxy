package e2e

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/quota-readers/quotareaderstest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func TestQuotaReadersShowTheQuotaOfServicesPluxyDoesNotRoute(t *testing.T) {
	srv := quotareaderstest.New(t)
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "quota-readers")
	base, env := secretGuardCore(t, filepath.Join(out, "bundled", "index.json"), nil)

	r := runCLIAgreeing(t, env, "ext", "install", "pluxy/quota-readers")
	if r.code != 0 || !strings.Contains(r.stdout, "pluxy/quota-readers ") {
		t.Fatalf("installing Quota from other services from a packed registry: %s", r)
	}
	var pkgs struct {
		Packages []struct {
			ID    string   `json:"id"`
			Title string   `json:"title"`
			Kinds []string `json:"kinds"`
		} `json:"packages"`
	}
	if code := manage(t, base, http.MethodGet, "/packages", nil, &pkgs); code != http.StatusOK {
		t.Fatalf("GET /packages: %d", code)
	}
	i := slices.IndexFunc(pkgs.Packages, func(p struct {
		ID    string   `json:"id"`
		Title string   `json:"title"`
		Kinds []string `json:"kinds"`
	}) bool {
		return p.ID == "pluxy/quota-readers"
	})
	if i < 0 || pkgs.Packages[i].Title != "Quota from other services" || !slices.Equal(pkgs.Packages[i].Kinds, []string{"quota_reader"}) {
		t.Fatalf("GET /packages = %+v, want pluxy/quota-readers titled Quota from other services as a quota_reader", pkgs.Packages)
	}

	for _, tc := range []struct {
		service, label, key, model string
		limits                     map[string]float64
	}{
		{"ollama", "Ollama Cloud", srv.Key(), "ollama-model", map[string]float64{"included_credit": 72.5, "purchased_credit": 25}},
		{"zai", "Z.ai", srv.Key(), "zai-model", map[string]float64{"five_hour": 42, "monthly_mcp": 10}},
	} {
		id := tc.service + "-1"
		var started mgmt.LoginReply
		if code := manage(t, base, http.MethodPost, "/accounts", map[string]any{
			"id": id, "extension": "pluxy/quota-readers", "method": tc.service, "input": map[string]string{"api_key": tc.key},
			"models": []string{tc.model}, "settings": map[string]string{"base_url": srv.URL},
		}, &started); code != http.StatusAccepted {
			t.Fatalf("POST /accounts for %s: %d %+v", tc.service, code, started)
		}
		a := waitListedAccount(t, base, id)
		if !a.QuotaOnly || a.Extension != "pluxy/quota-readers" || a.Label != tc.label {
			t.Errorf("%s is listed as %+v, want a quota_only account of pluxy/quota-readers labelled %q", id, a, tc.label)
		}

		var q mgmt.QuotaReply
		if code := manage(t, base, http.MethodGet, "/accounts/"+id+"/quota", nil, &q); code != http.StatusOK || q.Quota == nil {
			t.Fatalf("GET /accounts/%s/quota: %d %+v", id, code, q)
		}
		got := map[string]float64{}
		for _, l := range q.Quota.Limits {
			switch {
			case l.UsedPercent != nil && tc.service == "zai":
				got[l.ID] = *l.UsedPercent
			case l.Remaining != nil:
				got[l.ID] = *l.Remaining
			}
		}
		if len(got) != len(tc.limits) {
			t.Errorf("%s quota limits = %+v, want %v", id, q.Quota.Limits, tc.limits)
		}
		for limit, want := range tc.limits {
			if got[limit] != want {
				t.Errorf("%s limit %s = %v, want %v (limits %+v)", id, limit, got[limit], want, q.Quota.Limits)
			}
		}

		if code, body := ask(t, base, tc.model); code != http.StatusNotFound || !strings.Contains(body, `no account serves model \"`+tc.model+`\"`) {
			t.Errorf("a request for %s: %d %s, want 404 as for an unknown model", tc.model, code, body)
		}
	}

	reqs := srv.Requests()
	if len(reqs) == 0 {
		t.Fatal("the services were never asked for a balance")
	}
	for _, rq := range reqs {
		if rq.Method != http.MethodGet || rq.Path != "/api/balance" && rq.Path != "/api/monitor/usage/quota/limit" {
			t.Errorf("the services got %s %s, want only the quota reads", rq.Method, rq.Path)
		}
	}
}
