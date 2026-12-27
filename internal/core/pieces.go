package core

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/uipiece"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	countersFileName = "counters.json"
	pieceTimeout     = 10 * time.Second
	pieceErrorTTL    = 5 * time.Second
	maxCachedPieces  = 1024
	pieceReaders     = 8
)

type packagePieces struct {
	id, title, fingerprint string
	decls                  []uipiece.Decl
	g                      *host.Managed
}

type pieceData func(ctx context.Context, g *host.Managed, piece string, params protocol.PieceParams) (protocol.PieceReply, *llm.Error)

func hostPieceData(ctx context.Context, g *host.Managed, piece string, params protocol.PieceParams) (protocol.PieceReply, *llm.Error) {
	return g.UIData(ctx, piece, params)
}

func (c *Core) readPieces(ctx context.Context, s *snapshot, slot, pkg string, params protocol.PieceParams) []management.Piece {
	type job struct {
		p *packagePieces
		d uipiece.Decl
	}
	var jobs []job
	for i := range s.pieces {
		p := &s.pieces[i]
		if pkg != "" && p.id != pkg {
			continue
		}
		for _, d := range p.decls {
			if d.Slot == slot {
				jobs = append(jobs, job{p, d})
			}
		}
	}
	out := make([]management.Piece, len(jobs))
	readers := make(chan struct{}, pieceReaders)
	var wg sync.WaitGroup
	for i, j := range jobs {
		if j.d.From() != uipiece.SourceProgram {
			out[i] = c.readPiece(ctx, s, j.p, j.d, params)
			continue
		}
		wg.Go(func() {
			readers <- struct{}{}
			defer func() { <-readers }()
			out[i] = c.readPiece(ctx, s, j.p, j.d, params)
		})
	}
	wg.Wait()
	return out
}

func (c *Core) readPiece(ctx context.Context, s *snapshot, p *packagePieces, d uipiece.Decl, params protocol.PieceParams) management.Piece {
	e := management.Piece{Package: p.id, PackageTitle: p.title, ID: d.ID, Title: d.Title, Summary: d.Summary, Shape: d.Shape, Source: d.From(), RefreshSeconds: d.Refresh()}
	if d.From() == uipiece.SourceProgram {
		k := pieceKey{pkg: p.id, fingerprint: p.fingerprint, piece: d.ID, params: params}
		a := c.pieces.read(ctx, k, time.Duration(d.Refresh())*time.Second/time.Duration(protocol.TimeScale()), func() pieceAnswer { return c.askProgram(p, d, params) })
		e.FetchedAt = a.at
		switch {
		case a.err != nil:
			e.Error = &management.PieceError{Code: a.err.Code, Message: a.err.Message}
			if a.stale != nil {
				e.Data, e.Stale, e.FetchedAt = a.stale, true, a.staleAt
			}
		case a.bad != "":
			e.Bad = a.bad
		default:
			e.Data = a.data
		}
		return e
	}
	e.FetchedAt = time.Now().UTC()
	piece, le := c.corePiece(s, p.id, d, params)
	if le != nil {
		e.Error = &management.PieceError{Code: le.Code, Message: le.Message}
		return e
	}
	data, err := json.Marshal(piece)
	if err == nil {
		err = protocol.CheckPiece(d.Shape, data)
	}
	if err != nil {
		e.Bad = err.Error()
		return e
	}
	e.Data = data
	return e
}

func (c *Core) askProgram(p *packagePieces, d uipiece.Decl, params protocol.PieceParams) pieceAnswer {
	ctx, cancel := context.WithTimeout(c.bgCtx, cmp.Or(c.pieceTimeout, pieceTimeout))
	defer cancel()
	g := p.g
	if g == nil || !g.Acquire() {
		return pieceAnswer{at: time.Now().UTC(), err: &llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", p.id)}}
	}
	defer g.Release()
	reply, le := c.pieceData(ctx, g, d.ID, params)
	at := time.Now().UTC()
	switch {
	case le != nil:
		shown := *le
		shown.Message = pieceText(le.Message, protocol.MaxPieceDetail)
		return pieceAnswer{at: at, err: &shown}
	case reply.Shape != d.Shape:
		answered := "an unknown shape"
		if slices.Contains(protocol.Shapes, reply.Shape) {
			answered = fmt.Sprintf("a %q piece", reply.Shape)
		}
		return c.pieces.bad(p, d, at, fmt.Sprintf("the program answered with %s, and the manifest declares %q", answered, d.Shape))
	}
	if err := protocol.CheckPiece(d.Shape, reply.Data); err != nil {
		return c.pieces.bad(p, d, at, pieceText(err.Error(), protocol.MaxPieceDetail))
	}
	return pieceAnswer{at: at, data: reply.Data}
}

func (c *Core) corePiece(s *snapshot, pkg string, d uipiece.Decl, params protocol.PieceParams) (protocol.PieceData, *llm.Error) {
	switch d.From() {
	case uipiece.SourceCounter:
		if d.Shape == protocol.ShapeStat {
			return protocol.Stat{Value: float64(c.counts.Today(pkg, d.Counter)), Label: d.CounterLabel()}, nil
		}
		days := c.counts.Days(pkg, d.Counter, uipiece.CounterDays)
		points := make([][2]float64, len(days))
		for i, day := range days {
			points[i] = [2]float64{float64(day.Start.Unix()), float64(day.Count)}
		}
		return protocol.Chart{Kind: protocol.ChartBar, Series: []protocol.ChartSeries{{Label: cmp.Or(d.Label, d.Title), Points: points}}}, nil
	case uipiece.SourceQuotaAccount:
		return c.accountMeters(params.Account), nil
	case uipiece.SourceQuotaPool:
		return c.poolMeters(s, time.Now()), nil
	case uipiece.SourceQuotaHistory:
		return c.quotaHistoryPiece(params.Account, time.Now())
	}
	return nil, nil
}

func (c *Core) accountMeters(account string) protocol.Meters {
	m := protocol.Meters{Items: []protocol.Meter{}}
	r, ok := c.state.LastQuota(account)
	if !ok || r.Quota == nil {
		return m
	}
	for _, l := range r.Quota.Limits {
		if len(m.Items) == protocol.MaxPieceItems {
			break
		}
		if it, ok := limitMeter(l); ok {
			m.Items = append(m.Items, it)
		}
	}
	return m
}

func limitMeter(l protocol.QuotaLimit) (protocol.Meter, bool) {
	it := protocol.Meter{Label: pieceText(cmp.Or(l.Label, l.ID), protocol.MaxPieceLabel), ResetsAt: max(l.ResetsAt, 0)}
	if it.Label == "" {
		return it, false
	}
	switch {
	case l.UsedPercent != nil && finite(*l.UsedPercent):
		pct := math.Min(100, math.Max(0, *l.UsedPercent))
		it.UsedPercent = &pct
	case l.Used != nil && l.Limit != nil && finite(*l.Used) && finite(*l.Limit) && *l.Limit > 0:
		used := math.Max(0, *l.Used)
		limit := *l.Limit
		it.Used, it.Limit = &used, &limit
		if utf8.RuneCountInString(l.Unit) <= protocol.MaxPieceUnit {
			it.Unit = pieceText(l.Unit, protocol.MaxPieceUnit)
		}
	default:
		return it, false
	}
	return it, true
}

func usedPercent(l protocol.QuotaLimit) (float64, bool) {
	if l.Unlimited {
		return 0, false
	}
	switch {
	case l.UsedPercent != nil && finite(*l.UsedPercent):
		return *l.UsedPercent, true
	case l.Used != nil && l.Limit != nil && finite(*l.Used) && finite(*l.Limit) && *l.Limit > 0:
		return *l.Used / *l.Limit * 100, true
	case l.Remaining != nil && l.Limit != nil && finite(*l.Remaining) && finite(*l.Limit) && *l.Limit > 0:
		return (*l.Limit - *l.Remaining) / *l.Limit * 100, true
	}
	return 0, false
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func pieceText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit-1]) + "…"
}

type poolMember struct {
	left     float64
	resetsAt int64
}

type poolLimit struct {
	label   string
	members []poolMember
}

func (c *Core) poolMeters(s *snapshot, now time.Time) protocol.Meters {
	type provider struct {
		title  string
		order  []string
		limits map[string]*poolLimit
	}
	providers := map[string]*provider{}
	var ids []string
	serving := routedServingKinds(c.routed(s, now))
	for _, a := range c.poolAccounts(s) {
		if want, ok := serving[a.Extension]; ok && routeAccountKind(a) != want {
			continue
		}
		r, ok := c.state.LastQuota(a.ID)
		if !ok || r.Quota == nil {
			continue
		}
		p := providers[a.Extension]
		if p == nil {
			p = &provider{title: c.providerTitle(s, a.Extension), limits: map[string]*poolLimit{}}
			providers[a.Extension] = p
			ids = append(ids, a.Extension)
		}
		for _, l := range r.Quota.Limits {
			pct, ok := usedPercent(l)
			if !ok || l.ID == "" {
				continue
			}
			pl := p.limits[l.ID]
			if pl == nil {
				pl = &poolLimit{label: cmp.Or(l.Label, l.ID)}
				p.limits[l.ID] = pl
				p.order = append(p.order, l.ID)
			}
			pl.members = append(pl.members, poolMember{left: leftPercent(pct), resetsAt: l.ResetsAt})
		}
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(strings.Compare(providers[a].title, providers[b].title), strings.Compare(a, b))
	})
	m := protocol.Meters{Items: []protocol.Meter{}}
	for _, id := range ids {
		p := providers[id]
		for _, lid := range p.order {
			if len(m.Items) == protocol.MaxPieceItems {
				return m
			}
			pl := p.limits[lid]
			left, resets := pooled(pl.members, now)
			used := 100 - left
			m.Items = append(m.Items, protocol.Meter{Label: pieceText(p.title+" · "+pl.label, protocol.MaxPieceLabel), UsedPercent: &used, ResetsAt: resets})
		}
	}
	return m
}

func routeAccountKind(a route.Account) string {
	if a.Kind == "" && a.Credential != nil {
		return a.Credential.Kind
	}
	return a.Kind
}

func routedServingKinds(accounts []route.Account) map[string]string {
	type best struct {
		priority int
		kind     string
	}
	picked := map[string]best{}
	for _, a := range accounts {
		if a.QuotaOnly {
			continue
		}
		k := routeAccountKind(a)
		cur, ok := picked[a.Extension]
		if !ok || a.Priority > cur.priority || (a.Priority == cur.priority && kindRank(k) > kindRank(cur.kind)) {
			picked[a.Extension] = best{priority: a.Priority, kind: k}
		}
	}
	kinds := make(map[string]string, len(picked))
	for ext, b := range picked {
		kinds[ext] = b.kind
	}
	return kinds
}

func leftPercent(used float64) float64 {
	left := 100 - math.Min(100, math.Max(0, used))
	if left <= 0 {
		return 0
	}
	return math.Max(1, math.Round(left))
}

func pooled(members []poolMember, now time.Time) (left float64, resetsAt int64) {
	sum := 0.0
	for _, m := range members {
		sum += m.left
		refills := m.resetsAt > now.Unix() && 100-m.left > 0
		if refills && (resetsAt == 0 || m.resetsAt < resetsAt) {
			resetsAt = m.resetsAt
		}
	}
	if sum == 0 {
		return 0, resetsAt
	}
	return math.Max(1, math.Round(sum/float64(len(members)))), resetsAt
}

func (c *Core) poolAccounts(s *snapshot) []route.Account {
	if c.creds == nil {
		return nil
	}
	return slices.DeleteFunc(c.routed(s, time.Now()), func(a route.Account) bool { return a.Held == route.HealthDisabled || a.QuotaOnly })
}

var providerDisplayNames = map[string]string{
	"claude":            "Claude",
	"codex":             "Codex",
	"gemini":            "Gemini",
	"antigravity":       "Antigravity",
	"devin":             "Devin",
	"kimi":              "Kimi",
	"xai":               "xAI",
	"meta":              "Muse (Meta)",
	"vertex":            "Vertex AI",
	"ai-studio":         "AI Studio",
	"aistudio":          "AI Studio",
	"openai-compatible": "OpenAI Compatible",
	"ollama-quota":      "Ollama Cloud",
	"zai-quota":         "Z.ai",
}

func providerDisplayName(ext string) string {
	own := ext
	if i := strings.LastIndexByte(ext, '/'); i >= 0 {
		own = ext[i+1:]
	}
	if name, ok := providerDisplayNames[own]; ok {
		return name
	}
	words := strings.Join(strings.FieldsFunc(own, func(r rune) bool { return r == '-' || r == '_' }), " ")
	if words == "" {
		return ext
	}
	r, size := utf8.DecodeRuneInString(words)
	return string(unicode.ToUpper(r)) + words[size:]
}

func (c *Core) providerTitle(s *snapshot, ext string) string {
	if s != nil {
		if g := s.exts[ext]; g != nil {
			if m := g.Manifest(); m != nil && m.Title != "" {
				return m.Title
			}
		}
	}
	return providerDisplayName(ext)
}

type pieceKey struct {
	pkg, fingerprint, piece string
	params                  protocol.PieceParams
}

type pieceAnswer struct {
	at      time.Time
	data    json.RawMessage
	bad     string
	err     *llm.Error
	stale   json.RawMessage
	staleAt time.Time
}

type pieceEntry struct {
	done    chan struct{}
	answer  pieceAnswer
	expires time.Time
	stored  time.Time
	good    json.RawMessage
	goodAt  time.Time
}

type pieceCache struct {
	mu      sync.Mutex
	now     func() time.Time
	max     int
	entries map[pieceKey]*pieceEntry
	logged  map[pieceKey]bool
}

func newPieceCache() *pieceCache {
	return &pieceCache{now: time.Now, max: maxCachedPieces, entries: map[pieceKey]*pieceEntry{}, logged: map[pieceKey]bool{}}
}

func (pc *pieceCache) read(ctx context.Context, k pieceKey, ttl time.Duration, ask func() pieceAnswer) pieceAnswer {
	pc.mu.Lock()
	e := pc.entries[k]
	if e != nil && e.done != nil {
		done := e.done
		pc.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return pieceAnswer{at: pc.now().UTC(), err: &llm.Error{Code: llm.CodeCancelled, Message: "the read of this piece was cancelled"}}
		}
		pc.mu.Lock()
		defer pc.mu.Unlock()
		return e.result()
	}
	if e != nil && pc.now().Before(e.expires) {
		defer pc.mu.Unlock()
		return e.result()
	}
	done := make(chan struct{})
	if e == nil {
		e = &pieceEntry{done: done}
		pc.entries[k] = e
		pc.evictLocked()
	}
	e.done = done
	pc.mu.Unlock()

	a := ask()
	pc.mu.Lock()
	defer pc.mu.Unlock()
	now := pc.now()
	e.answer, e.done, e.stored = a, nil, now
	if a.err != nil {
		e.expires = now.Add(pieceErrorTTL)
	} else {
		e.expires = now.Add(ttl)
	}
	if a.data != nil {
		e.good, e.goodAt = a.data, a.at
	}
	pc.evictLocked()
	close(done)
	return e.result()
}

func (e *pieceEntry) result() pieceAnswer {
	a := e.answer
	if a.err != nil && e.good != nil {
		a.stale, a.staleAt = e.good, e.goodAt
	}
	return a
}

func (pc *pieceCache) evictLocked() {
	for len(pc.entries) > pc.max {
		var oldest pieceKey
		var at time.Time
		found := false
		for k, e := range pc.entries {
			if e.done != nil {
				continue
			}
			if !found || e.stored.Before(at) {
				oldest, at, found = k, e.stored, true
			}
		}
		if !found {
			return
		}
		delete(pc.entries, oldest)
	}
}

func (pc *pieceCache) bad(p *packagePieces, d uipiece.Decl, at time.Time, reason string) pieceAnswer {
	k := pieceKey{pkg: p.id, fingerprint: p.fingerprint, piece: d.ID}
	pc.mu.Lock()
	first := !pc.logged[k]
	pc.logged[k] = true
	pc.mu.Unlock()
	if first {
		log.Printf("package %s: piece %s sent bad data: %s", p.id, d.ID, reason)
	}
	return pieceAnswer{at: at, bad: reason}
}

func (pc *pieceCache) retain(pieces []packagePieces) {
	keep := func(k pieceKey) bool {
		return slices.ContainsFunc(pieces, func(p packagePieces) bool { return p.id == k.pkg && p.fingerprint == k.fingerprint })
	}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	for k := range pc.entries {
		if !keep(k) {
			delete(pc.entries, k)
		}
	}
	for k := range pc.logged {
		if !keep(k) {
			delete(pc.logged, k)
		}
	}
}
