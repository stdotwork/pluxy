package legacy_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/legacy"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/server"
)

func TestPoolsArePoolsAndChainsCrossProviders(t *testing.T) {
	res, err := legacy.ImportConfig([]byte(`
access: {api-keys: [fake-client-key]}
openai-compatibility:
  - name: compat
    base-url: https://compat.example.com/v1
    api-key-entries: [{api-key: fake-1}, {api-key: fake-2}]
    models:
      - {name: deepseek-v3.1, alias: fast}
      - {name: glm-5, alias: fast}
      - {name: claude-sonnet-4}
      - {name: fast, alias: other}
      - {name: kimi-k2.5, alias: other}
claude-api-key:
  - api-key: fake-3
    models: [{name: claude-sonnet-4}, {name: claude-only}]
`), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	res.Config["management_key"] = "fake-management-key"
	b, err := json.Marshal(res.Config)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := server.ParseConfig(b, filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("the imported config is refused: %v\n%s", err, b)
	}
	if _, ok := cfg.Routing.Chains["claude-sonnet-4"]; !ok || len(cfg.Routing.Chains) != 1 {
		t.Errorf("chains %+v, want only claude-sonnet-4, which two providers serve", cfg.Routing.Chains)
	}
	r, err := route.New(cfg.Routing, cfg.Accounts(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]string{
		"fast":  {"compat-1/deepseek-v3.1", "compat-1/glm-5", "compat-2/deepseek-v3.1", "compat-2/glm-5"},
		"other": {"compat-1/fast", "compat-1/kimi-k2.5", "compat-2/fast", "compat-2/kimi-k2.5"},
	} {
		var got []string
		for _, s := range r.Plan(context.Background(), route.PlanRequest{Model: name}).Order {
			got = append(got, s.ID+"/"+s.Model)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s is served by %v, want %v", name, got, want)
		}
	}
	for name, steps := range cfg.Routing.Chains {
		if err := r.CheckSteps(context.Background(), steps); err != nil {
			t.Errorf("chain %s: %v", name, err)
		}
	}
}
