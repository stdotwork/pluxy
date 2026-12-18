package e2e

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mgmt "github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/quotereader/quotereadertest"
)

func TestQuotaReadersShowTheQuotaOfServicesPluxyDoesNotRoute(t *testing.T) {
	t.Parallel()
	srv := quotereadertest.New(t)
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-extensions", "ollama-quota,zai-quota")
	base, env := secretGuardCore(t, filepath.Join(out, "bundled", "index.json"), nil)

	var pkgs struct {
		Packages []struct {
			ID    string   `json:"id"`
			Title string   `json:"title"`
			Kinds []string `json:"kinds"`
		} `json:"packages"`
	}
	for _, tc := range []struct{ id, title string }{{"pluxy/ollama-quota", "Ollama Cloud"}, {"pluxy/zai-quota", "Z.ai"}} {
		r := runCLIAgreeing(t, env, "ext", "install", tc.id)
		if r.code != 0 || !strings.Contains(r.stdout, tc.id+" ") {
			t.Fatalf("installing %s from a packed registry: %s", tc.title, r)
		}
		if code := manage(t, base, http.MethodGet, "/packages", nil, &pkgs); code != http.StatusOK {
			t.Fatalf("GET /packages: %d", code)
		}
		i := slices.IndexFunc(pkgs.Packages, func(p struct {
			ID    string   `json:"id"`
			Title string   `json:"title"`
			Kinds []string `json:"kinds"`
		}) bool {
			return p.ID == tc.id
		})
		if i < 0 || pkgs.Packages[i].Title != tc.title || !slices.Equal(pkgs.Packages[i].Kinds, []string{"quota_reader"}) {
			t.Fatalf("GET /packages = %+v, want %s titled %s as a quota_reader", pkgs.Packages, tc.id, tc.title)
		}
	}

	for _, tc := range []struct {
		service, extension, label, key, model string
		limits                                map[string]float64
	}{
		{"ollama", "pluxy/ollama-quota", "Ollama Cloud", srv.Key(), "ollama-model", map[string]float64{"included_credit": 72.5, "purchased_credit": 25}},
		{"zai", "pluxy/zai-quota", "Z.ai", srv.Key(), "zai-model", map[string]float64{"five_hour": 42, "monthly_mcp": 10}},
	} {
		id := tc.service + "-1"
		var started mgmt.LoginReply
		if code := manage(t, base, http.MethodPost, "/accounts", map[string]any{
			"id": id, "extension": tc.extension, "method": "api_key", "input": map[string]string{"api_key": tc.key},
			"models": []string{tc.model}, "settings": map[string]string{"base_url": srv.URL},
		}, &started); code != http.StatusAccepted {
			t.Fatalf("POST /accounts for %s: %d %+v", tc.service, code, started)
		}
		a := waitListedAccount(t, base, id)
		if !a.QuotaOnly || a.Extension != tc.extension || a.Label != tc.label {
			t.Errorf("%s is listed as %+v, want a quota_only account of %s labelled %q", id, a, tc.extension, tc.label)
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
