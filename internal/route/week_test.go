package route

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	fiveHours   = 5 * time.Hour
	cacheKept   = time.Hour
	cacheRead   = 0.1
	cacheWrite  = 1.25
	outputPrice = 5
)

type plan struct {
	id, provider string
	window, week float64
	usedWindow   float64
	usedWeek     float64
	windowEnds   time.Time
	weekEnds     time.Time
	unused       float64
}

func (p *plan) roll(now time.Time) {
	for !p.weekEnds.After(now) {
		if !math.IsInf(p.week, 1) {
			p.unused += max(0, p.week-p.usedWeek)
		}
		p.usedWeek, p.weekEnds = 0, p.weekEnds.Add(week)
	}
	if !p.windowEnds.After(now) {
		p.usedWindow = 0
	}
}

func (p *plan) room(now time.Time) bool {
	p.roll(now)
	return p.usedWindow < p.window && p.usedWeek < p.week
}

func (p *plan) spend(cost float64, now time.Time) {
	p.roll(now)
	if !p.windowEnds.After(now) {
		p.windowEnds = now.Add(fiveHours).Truncate(time.Minute)
	}
	p.usedWindow += cost
	p.usedWeek += cost
}

func (p *plan) reopens(now time.Time) time.Time {
	at := now
	if p.usedWindow >= p.window {
		at = p.windowEnds
	}
	if p.usedWeek >= p.week && p.weekEnds.After(at) {
		at = p.weekEnds
	}
	return at
}

func (p *plan) quota(now time.Time) *protocol.Quota {
	p.roll(now)
	q := &protocol.Quota{Limits: []protocol.QuotaLimit{
		{ID: "weekly", UsedPercent: pct(math.Min(100, math.Floor(100*p.usedWeek/p.week))), ResetsAt: p.weekEnds.Unix(), WindowSeconds: int64(week / time.Second)},
	}}
	if p.usedWeek == 0 {
		q.Limits[0].ResetsAt = 0
	}
	five := protocol.QuotaLimit{ID: "five_hour", UsedPercent: pct(0), WindowSeconds: 5 * 3600}
	if p.windowEnds.After(now) {
		five.UsedPercent, five.ResetsAt = pct(math.Min(100, math.Floor(100*p.usedWindow/p.window))), p.windowEnds.Unix()
	}
	if !math.IsInf(p.window, 1) {
		q.Limits = append(q.Limits, five)
	}
	if math.IsInf(p.week, 1) {
		q.Limits = q.Limits[1:]
	}
	return q
}

type talk struct {
	id       string
	computer int
	provider string
	model    string
	next     time.Time
	left     int
	burst    int
	context  float64
	at       string
	cachedAt time.Time
}

type weekResult struct {
	turns, moves           int
	paid, needless, unused float64
}

type weekWorld struct {
	t          *testing.T
	now, begin time.Time
	rng        *rand.Rand
	plans      []*plan
	routers    []*Router
	res        weekResult
	cur        *talk
	grown, out float64
}

func (w *weekWorld) plan(id string) *plan {
	for _, p := range w.plans {
		if p.id == id {
			return p
		}
	}
	return nil
}

func (w *weekWorld) attempt(_ context.Context, _ string, a protocol.Account, _ llm.Request) Stream {
	t := w.cur
	cost := w.out * outputPrice / 1000
	hit := t.at == a.ID && w.now.Sub(t.cachedAt) < cacheKept
	if hit {
		cost += t.context*cacheRead/1000 + w.grown*cacheWrite/1000
	} else {
		cost += (t.context + w.grown) * cacheWrite / 1000
	}
	p := w.plan(a.ID)
	if p != nil {
		if !p.room(w.now) {
			w.routers[t.computer].state.NoteReplyQuota(a.ID, p.quota(w.now), w.now, w.now)
			return &fakeStream{events: quotaOut(p.reopens(w.now).Sub(w.now))}
		}
		p.spend(cost, w.now)
		w.routers[t.computer].state.NoteReplyQuota(a.ID, p.quota(w.now), w.now, w.now)
	} else {
		w.res.paid += cost
		if w.anyRoom(t.provider) {
			w.res.needless += cost
		}
	}
	if t.at != "" && t.at != a.ID && w.now.Sub(t.cachedAt) < cacheKept {
		w.res.moves++
	}
	t.at, t.cachedAt = a.ID, w.now
	return &fakeStream{events: ok()}
}

func (w *weekWorld) anyRoom(provider string) bool {
	return slices.ContainsFunc(w.plans, func(p *plan) bool { return p.provider == provider && p.room(w.now) })
}

func (w *weekWorld) Reading(_ context.Context, a Account) (*protocol.Quota, *llm.Error) {
	if p := w.plan(a.ID); p != nil {
		return p.quota(w.now), nil
	}
	return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "no reading"}
}

func newWeek(t *testing.T, seed int64, strategy, fleet string) *weekWorld {
	begin := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	rng := rand.New(rand.NewSource(seed))
	w := &weekWorld{t: t, now: begin, begin: begin, rng: rng}
	for _, p := range fleets[fleet] {
		const unit = 2.6
		pl := &plan{id: p.id, provider: p.provider, window: p.size * unit, week: p.size * unit * cmp.Or(p.ratio, 8)}
		pl.weekEnds = begin.Add(time.Duration(rng.Int63n(int64(week)))).Truncate(time.Hour)
		elapsed := 1 - float64(pl.weekEnds.Sub(begin))/float64(week)
		if p.ratio == 0 {
			pl.week = math.Inf(1)
		}
		if p.weekOnly {
			pl.window = math.Inf(1)
		}
		pl.usedWeek = min(pl.week, 1e6) * math.Min(1, elapsed*(0.5+0.6*rng.Float64()))
		w.plans = append(w.plans, pl)
	}
	var accounts []Account
	for _, p := range w.plans {
		accounts = append(accounts, Account{ID: p.id, Extension: p.provider, Credential: &protocol.Credential{Kind: "oauth"}, Models: []ModelEntry{{Name: p.provider + "-big"}, {Name: p.provider + "-small"}}})
	}
	cfg := Config{Strategy: strategy, Chains: map[string][]Step{}}
	for _, prov := range []string{"claude", "codex"} {
		accounts = append(accounts, Account{ID: prov + "-key", Extension: prov, Credential: &protocol.Credential{Kind: "api_key"}, Models: []ModelEntry{{Name: prov + "-big"}, {Name: prov + "-small"}}})
		for _, m := range []string{"-big", "-small"} {
			cfg.Chains[prov+m] = []Step{{Model: prov + m, Kind: "oauth"}, {Model: prov + m, Kind: "api_key"}}
		}
	}
	for range 2 {
		r, err := New(cfg, accounts, w.attempt, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.now = func() time.Time { return w.now }
		r.sleep = func(context.Context, time.Duration) error { return nil }
		r.rand = func() float64 { return 0 }
		r.state.rand = func() float64 { return 0 }
		r.UseReadings(w)
		w.routers = append(w.routers, r)
	}
	return w
}

func (w *weekWorld) working(computer int, at time.Time) bool {
	h, d := at.Hour(), at.Weekday()
	if d == time.Saturday || d == time.Sunday {
		return computer == 1 && h >= 13 && h < 17
	}
	return h >= 9 && h < 18 && h != 12 || computer == 0 && h >= 20 && h < 23 || computer == 1 && h >= 2 && h < 4
}

func (w *weekWorld) open(at time.Time) []*talk {
	var out []*talk
	for computer := range 2 {
		if !w.working(computer, at) {
			continue
		}
		for _, provider := range []string{"claude", "codex"} {
			perHour := 1.4
			if provider == "codex" {
				perHour = 1.05
			}
			for w.rng.Float64() < perHour/(1+perHour) {
				t := &talk{id: fmt.Sprintf("%d-%d-%d", computer, at.Unix(), w.rng.Int63()), computer: computer, provider: provider, model: provider + "-big",
					next: at.Add(time.Duration(w.rng.Int63n(int64(time.Hour)))), left: 10 + int(w.rng.ExpFloat64()*60), context: 18 + 10*w.rng.Float64()}
				if w.rng.Float64() < 0.35 {
					t.model, t.left = provider+"-small", 5+w.rng.Intn(20)
				}
				out = append(out, t)
			}
		}
	}
	return out
}

func (w *weekWorld) turn(t *talk) bool {
	w.cur = t
	w.grown, w.out = 1+3*w.rng.Float64(), 0.3+1.2*w.rng.Float64()
	s := w.routers[t.computer].Generate(context.Background(), Request{LLM: llm.Request{Model: t.model}, Tenant: "k", Session: t.id})
	defer s.Close()
	ev := s.Next()
	for !ev.Terminal() {
		ev = s.Next()
	}
	if ev.Type == llm.EventError {
		w.t.Fatalf("a turn was refused while a key could serve: %+v", ev.Error)
	}
	w.res.turns++
	t.context += w.grown + w.out
	if t.context > 165 {
		t.context = 30
	}
	if t.left--; t.left <= 0 {
		return false
	}
	if t.burst--; t.burst > 0 {
		t.next = w.now.Add(time.Duration(8+w.rng.Intn(40)) * time.Second)
	} else {
		t.burst = 5 + w.rng.Intn(25)
		t.next = w.now.Add(time.Duration(2+w.rng.ExpFloat64()*14) * time.Minute)
		for !w.working(t.computer, t.next) {
			t.next = t.next.Add(time.Hour)
		}
	}
	return true
}

func (w *weekWorld) run() weekResult {
	var talks []*talk
	for now := w.begin; now.Before(w.begin.Add(week)); now = now.Add(time.Minute) {
		w.now = now
		if now.Minute() == 0 {
			talks = append(talks, w.open(now)...)
		}
		if now.Minute()%5 == 0 {
			for _, r := range w.routers {
				r.Refresh(context.Background())
				r.Check(context.Background())
			}
		}
		end := now.Add(time.Minute)
		for {
			i := -1
			for j, t := range talks {
				if t.next.Before(end) && (i < 0 || t.next.Before(talks[i].next)) {
					i = j
				}
			}
			if i < 0 {
				break
			}
			t := talks[i]
			w.now = t.next
			if !w.turn(t) {
				talks = slices.Delete(talks, i, i+1)
			}
		}
	}
	w.now = w.begin.Add(week)
	for _, p := range w.plans {
		p.roll(w.now)
		w.res.unused += p.unused
	}
	return w.res
}

type offer struct {
	id, provider string
	size, ratio  float64
	weekOnly     bool
}

var fleets = map[string][]offer{
	"mixed":     {{"claude-max", "claude", 5, 8, false}, {"claude-pro", "claude", 1, 8, false}, {"gpt-pro", "codex", 5, 6, false}, {"gpt-plus", "codex", 1, 6, false}},
	"equal":     {{"claude-a", "claude", 3, 8, false}, {"claude-b", "claude", 3, 8, false}, {"gpt-a", "codex", 2, 6, false}, {"gpt-b", "codex", 2, 6, false}, {"gpt-c", "codex", 2, 6, false}},
	"week-only": {{"claude-max", "claude", 4, 10, false}, {"claude-pro", "claude", 2, 5, false}, {"gpt-pro", "codex", 5, 6, true}, {"gpt-plus", "codex", 1, 6, true}},
	"no-week":   {{"claude-max", "claude", 5, 8, false}, {"claude-pro", "claude", 1, 0, false}, {"gpt-pro", "codex", 5, 6, false}, {"gpt-plus", "codex", 1, 0, false}},
}

func TestAWeekSpendsPlansBeforePaidKeys(t *testing.T) {
	var mu sync.Mutex
	total := map[string]*weekResult{StrategyRoundRobin: {}, StrategySoonestReset: {}}
	t.Run("weeks", func(t *testing.T) {
		for fleet := range fleets {
			for _, strategy := range []string{StrategyRoundRobin, StrategySoonestReset} {
				for seed := range int64(2) {
					t.Run(fmt.Sprintf("%s %s %d", fleet, strategy, seed), func(t *testing.T) {
						t.Parallel()
						r := newWeek(t, seed, strategy, fleet).run()
						mu.Lock()
						defer mu.Unlock()
						sum := total[strategy]
						sum.turns, sum.moves = sum.turns+r.turns, sum.moves+r.moves
						sum.paid, sum.needless, sum.unused = sum.paid+r.paid, sum.needless+r.needless, sum.unused+r.unused
					})
				}
			}
		}
	})
	turns, ours := total[StrategyRoundRobin], total[StrategySoonestReset]
	t.Logf("round-robin   %+v", *turns)
	t.Logf("soonest-reset %+v", *ours)
	if ours.needless > 0 {
		t.Errorf("%.2f paid for while a plan had room, want none", ours.needless)
	}
	if ours.paid >= turns.paid {
		t.Errorf("paid use %.1f, want less than the %.1f of taking turns", ours.paid, turns.paid)
	}
}
