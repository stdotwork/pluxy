package main

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/llm"
)

var poolPackages = []pkg{
	{id: "demo/claude", version: "0.4.0", file: "claude-demo.tar.gz", title: "Claude (demo)", summary: "Fake Claude provider with plan tiers", kind: "provider", tier: "verified"},
	{id: "demo/codex", version: "0.4.0", file: "codex-demo.tar.gz", title: "Codex (demo)", summary: "Fake Codex provider with plan tiers", kind: "provider", tier: "verified"},
	{id: "demo/gemini", version: "0.4.0", file: "gemini-demo.tar.gz", title: "Gemini (demo)", summary: "Fake Gemini provider with plan tiers", kind: "provider", tier: "verified"},
}

const modelUnserved = "gpt-demo-ultra"

var (
	poolClaudeModels = []any{modelSonnet, modelHaiku}
	poolCodexModels  = []any{modelLarge, modelMini}
	poolGeminiModels = []any{modelPro, modelFlash}
	poolKeyLabels    = []string{"Claude Code", "Codex CLI", "OpenCode"}
)

type poolAccount struct {
	id, extension, label, plan string
	apiKey, revoked, disabled  bool
	priority                   int
	models                     []any
	settings                   map[string]any
}

func poolAccounts(now time.Time) []poolAccount {
	percents := func(fiveHour, weekly float64) map[string]any {
		return map[string]any{"five_hour_percent": fiveHour, "weekly_percent": weekly}
	}
	noLimits := map[string]any{"no_limits": true}
	return []poolAccount{
		{id: "work-max", extension: "demo/claude", label: "Work", plan: "Max 20x", priority: 10, models: poolClaudeModels, settings: percents(38, 22)},
		{id: "home-max", extension: "demo/claude", label: "Home", plan: "Max 5x", priority: 10, models: poolClaudeModels, settings: percents(81, 64)},
		{id: "side-pro", extension: "demo/claude", label: "Side project", plan: "Pro", priority: 10, models: poolClaudeModels,
			settings: map[string]any{"exhausted_until": now.Add(100 * time.Minute).Unix()}},
		{id: "claude-team", extension: "demo/claude", label: "Team seat", plan: "Team", priority: 10, models: poolClaudeModels, disabled: true},
		{id: "claude-key", extension: "demo/claude", label: "Claude API key", plan: "API", apiKey: true, models: poolClaudeModels, settings: noLimits},
		{id: "codex-pro", extension: "demo/codex", label: "Main", plan: "Pro", priority: 10, models: poolCodexModels, settings: percents(12, 40)},
		{id: "codex-plus", extension: "demo/codex", label: "Spare", plan: "Plus", priority: 10, models: poolCodexModels, settings: percents(55, 70)},
		{id: "codex-old", extension: "demo/codex", label: "Old laptop", plan: "Plus", priority: 10, models: poolCodexModels, revoked: true},
		{id: "gemini-free", extension: "demo/gemini", label: "Personal", plan: "Free", priority: 10, models: poolGeminiModels, settings: percents(70, 30)},
		{id: "gemini-key", extension: "demo/gemini", label: "Gemini API key", plan: "API", apiKey: true, models: poolGeminiModels, settings: noLimits},
	}
}

func poolConfig(cfg map[string]any, setup *demoSetup, dir string) error {
	ids, err := setup.keyIDs(dir)
	if err != nil {
		return err
	}
	labels := map[string]string{}
	for i, id := range ids {
		labels[id] = poolKeyLabels[i]
	}
	cfg["client_keys"] = setup.keys
	cfg["client_key_labels"] = labels
	cfg["logs"] = map[string]any{"to_file": true, "request_log": true}
	delete(cfg, "extension")
	delete(cfg, "extensions")
	return nil
}

func seedPool(base, key string, setup *demoSetup) error {
	d := &demo{base: base, key: key, http: &http.Client{Timeout: startTimeout}, rng: rand.New(rand.NewPCG(20261201, 11)), now: setup.now}
	if err := d.loginPool(); err != nil {
		return err
	}
	if err := d.poolRequests(setup.keys); err != nil {
		return err
	}
	return d.call(http.MethodPost, "/setup/done", nil, nil)
}

func (d *demo) loginPool() error {
	for _, a := range poolAccounts(d.now) {
		settings := map[string]any{"plan": a.plan}
		for k, v := range a.settings {
			settings[k] = v
		}
		fields := map[string]any{"label": a.label, "priority": a.priority, "models": a.models, "settings": demoSettings(d.now, settings)}
		if a.apiKey {
			login, err := d.addLogin(a.id, a.extension, "api_key", map[string]string{"api_key": demoKey(a.id)}, fields)
			if err != nil {
				return err
			}
			if err := d.waitLogin(login, "done"); err != nil {
				return err
			}
		} else {
			code := "ok"
			if a.revoked {
				code = "revoked"
			}
			if err := d.browserLogin(a.id, a.extension, code, fields); err != nil {
				return err
			}
		}
		if a.revoked {
			_ = d.call(http.MethodPost, "/accounts/"+a.id+"/refresh", nil, nil)
		}
		if a.disabled {
			if err := d.call(http.MethodPatch, "/accounts/"+a.id, map[string]any{"disabled": true}, nil); err != nil {
				return fmt.Errorf("demo account %s: %w", a.id, err)
			}
		}
	}
	return d.checkPoolStates()
}

func (d *demo) checkPoolStates() error {
	var reply struct {
		Accounts []struct {
			ID       string
			State    string
			Disabled bool
		}
	}
	if err := d.call(http.MethodGet, "/accounts", nil, &reply); err != nil {
		return err
	}
	for _, a := range reply.Accounts {
		switch {
		case a.ID == "codex-old" && a.State != "reauth_required":
			return fmt.Errorf("demo account codex-old is %q, want it to need a new sign-in", a.State)
		case a.ID == "claude-team" && !a.Disabled:
			return fmt.Errorf("demo account claude-team is not turned off")
		}
	}
	return nil
}

func (d *demo) poolRequests(keys []string) error {
	if code, err := d.askPinned(keys[0], d.build(modelSonnet, false), "side-pro"); err != nil {
		return fmt.Errorf("demo request pinned to side-pro: %w", err)
	} else if code/100 == 2 {
		return fmt.Errorf("demo request pinned to side-pro: status %d, want the used-up window to refuse it", code)
	}
	type call struct {
		key        int
		model      string
		stream     bool
		expectFail bool
	}
	var calls []call
	add := func(key int, n int, models ...string) {
		for i := range n {
			calls = append(calls, call{key: key, model: models[i%len(models)], stream: i%4 == 3})
		}
	}
	add(0, 6, modelSonnet, modelSonnet, modelHaiku)
	add(0, 2, modelPro)
	add(1, 5, modelLarge, modelLarge, modelMini)
	add(1, 2, modelSonnet)
	add(2, 2, modelPro, modelFlash)
	add(2, 2, modelLarge, modelHaiku)
	calls = append(calls, call{key: 2, model: modelUnserved, expectFail: true})
	d.rng.Shuffle(len(calls), func(i, j int) { calls[i], calls[j] = calls[j], calls[i] })
	for _, c := range calls {
		if err := d.send(c.model, keys[c.key], c.stream, c.expectFail); err != nil {
			return err
		}
	}
	return nil
}

type poolUse struct {
	account string
	weight  int
	minAge  int
}

type poolModel struct {
	name, provider string
	uses           []poolUse
}

var poolModels = map[string]poolModel{
	modelSonnet: {modelSonnet, "demo/claude", poolClaudeUses},
	modelHaiku:  {modelHaiku, "demo/claude", poolClaudeUses},
	modelLarge:  {modelLarge, "demo/codex", poolCodexUses},
	modelMini:   {modelMini, "demo/codex", poolCodexUses},
	modelPro:    {modelPro, "demo/gemini", poolGeminiUses},
	modelFlash:  {modelFlash, "demo/gemini", poolGeminiUses},
}

var (
	poolClaudeUses = []poolUse{{"work-max", 5, 0}, {"home-max", 4, 0}, {"side-pro", 2, 0}, {"claude-team", 1, 2}, {"claude-key", 2, 0}}
	poolCodexUses  = []poolUse{{"codex-pro", 5, 0}, {"codex-plus", 3, 0}, {"codex-old", 1, 4}}
	poolGeminiUses = []poolUse{{"gemini-free", 3, 0}, {"gemini-key", 3, 0}}
)

type poolPick struct {
	model  string
	weight int
}

var poolMixes = [][]poolPick{
	{{modelSonnet, 44}, {modelHaiku, 28}, {modelLarge, 8}, {modelMini, 5}, {modelPro, 5}, {modelFlash, 4}, {modelUnserved, 1}},
	{{modelLarge, 42}, {modelMini, 30}, {modelSonnet, 8}, {modelHaiku, 4}, {modelPro, 5}, {modelFlash, 3}, {modelUnserved, 2}},
	{{modelSonnet, 14}, {modelHaiku, 6}, {modelLarge, 14}, {modelMini, 8}, {modelPro, 22}, {modelFlash, 18}, {modelUnserved, 1}},
}

var poolKeyWeights = []int{5, 3, 2}

func weighted[T any](rng *rand.Rand, items []T, weight func(T) int) T {
	var total int
	for _, it := range items {
		total += weight(it)
	}
	pick := rng.IntN(total)
	for _, it := range items {
		if pick < weight(it) {
			return it
		}
		pick -= weight(it)
	}
	return items[0]
}

func poolEndpoint(rng *rand.Rand, model string, stream bool) string {
	switch {
	case model == modelSonnet || model == modelHaiku:
		return "/v1/messages"
	case model == modelPro || model == modelFlash:
		if stream {
			return "/v1beta/models/" + model + ":streamGenerateContent"
		}
		return "/v1beta/models/" + model + ":generateContent"
	case rng.IntN(3) == 0:
		return "/v1/responses"
	}
	return "/v1/chat/completions"
}

func poolEvent(rng *rand.Rand, day time.Time, age int, keyIDs []string) usage.Event {
	ts := pastTime(rng, day)
	keyIndex := weighted(rng, []int{0, 1, 2}, func(i int) int { return poolKeyWeights[i] })
	model := weighted(rng, poolMixes[keyIndex], func(p poolPick) int { return p.weight }).model
	stream := rng.IntN(4) == 0
	e := usage.Event{
		Timestamp: ts, Endpoint: poolEndpoint(rng, model, stream), Stream: stream, Model: model, Attempts: 1,
		KeyID: keyIDs[keyIndex], Label: poolKeyLabels[keyIndex], ClientIP: "127.0.0.1", LatencyMS: int64(180 + rng.IntN(5200)),
	}
	m, served := poolModels[model]
	if !served {
		e.Attempts, e.Failed, e.Status, e.ErrorCode = 0, true, http.StatusNotFound, llm.CodeNotFound
		return e
	}
	e.Provider = m.provider
	uses := make([]poolUse, 0, len(m.uses))
	for _, u := range m.uses {
		if age >= u.minAge {
			uses = append(uses, u)
		}
	}
	e.Account = weighted(rng, uses, func(u poolUse) int { return u.weight }).account
	in, out := pastTokenCounts(rng)
	e.Status = http.StatusOK
	e.Tokens = usage.TokensOf(&llm.Usage{InputTokens: &in, OutputTokens: &out})
	switch {
	case e.Account == "home-max" && rng.IntN(100) < 22:
		e.Failed, e.Status, e.ErrorCode, e.Tokens = true, http.StatusTooManyRequests, llm.CodeRateLimit, usage.Tokens{}
	case model == modelFlash && rng.IntN(100) < 35:
		e.Failed, e.Status, e.ErrorCode, e.Tokens = true, http.StatusInternalServerError, llm.CodeUpstream, usage.Tokens{}
	case e.Account == "side-pro" && age == 0:
		e.Failed, e.Status, e.ErrorCode, e.Tokens = true, http.StatusTooManyRequests, llm.CodeQuota, usage.Tokens{}
	}
	return e
}

func writePoolUsage(dir string, setup *demoSetup) error {
	rng := rand.New(rand.NewPCG(20261201, 5))
	utc := setup.now.UTC()
	today := time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
	return writeUsage(dir, setup, rng, 6, func(day time.Time, keyIDs []string) usage.Event {
		return poolEvent(rng, day, int(today.Sub(day)/(24*time.Hour)), keyIDs)
	})
}
