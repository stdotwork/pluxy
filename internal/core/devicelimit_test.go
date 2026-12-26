package core

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
)

func TestSettingsForChosenAccountsNameNothingHeldBack(t *testing.T) {
	step := func(model, provider string, accounts ...string) route.Step {
		return route.Step{Model: model, Provider: provider, Accounts: accounts}
	}
	home := homeOwned{
		Routing: route.Config{Strategy: "fill-first", MaxAttempts: 3, Chains: map[string][]route.Step{
			"best":    {step("opus", "pluxy/claude", "work", "play"), step("opus", "", "play", "work"), step("grok", "pluxy/xai"), step("opus", "pluxy/claude", "work")},
			"cheap":   {step("haiku", "pluxy/claude")},
			"private": {step("grok", "", "play")},
			"plain":   {step("grok-4", "")},
		}},
		Extensions: map[string]homeModelRules{
			"pluxy/claude": {ExcludedModels: []string{"old"}},
			"pluxy/xai":    {ModelAlias: []route.ModelAlias{{Name: "grok-4", Alias: "secret"}}},
		},
	}
	got, err := json.Marshal(home.only([]string{"work"}, map[string]bool{"pluxy/claude": true}))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"routing":{"strategy":"fill-first","max_attempts":3,"chains":{` +
		`"best":[{"model":"opus","provider":"pluxy/claude","accounts":["work"]},{"model":"opus","accounts":["work"]}],` +
		`"cheap":[{"model":"haiku","provider":"pluxy/claude"}]}},` +
		`"extensions":{"pluxy/claude":{"excluded_models":["old"]}}}`
	if string(got) != want {
		t.Errorf("a device that gets only work is sent\n%s\nwant\n%s", got, want)
	}
	if err := checkHomeOwned(got); err != nil {
		t.Errorf("the device would refuse it: %v", err)
	}
	if n := len(home.Routing.Chains["best"][0].Accounts); n != 2 {
		t.Errorf("the home's own chain now has %d accounts in its first step, want 2", n)
	}
	none, _ := json.Marshal(home.only(nil, nil))
	if string(none) != `{"routing":{"strategy":"fill-first","max_attempts":3}}` {
		t.Errorf("a device that gets no accounts is sent %s", none)
	}
}
