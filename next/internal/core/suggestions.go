package core

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/uipiece"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	suggestTTL       = 10 * time.Minute
	suggestFailedTTL = time.Minute
	suggestDeadline  = 5 * time.Second
	maxSuggestions   = 3
)

type registryRead struct {
	registry packages.Registry
	ix       *packages.Index
	err      error
}

type suggestCache struct {
	mu      sync.Mutex
	key     string
	reads   []registryRead
	expires time.Time
	loading chan struct{}
	gen     uint64
}

func samePackages(a, b packages.State) bool {
	return maps.EqualFunc(a, b, func(x, y packages.Installed) bool {
		return x.Version == y.Version && x.SHA256 == y.SHA256 && x.Fingerprint == y.Fingerprint
	})
}

func (sc *suggestCache) drop() {
	sc.mu.Lock()
	sc.key, sc.reads = "", nil
	sc.gen++
	sc.mu.Unlock()
}

func registriesKey(in *packages.Installer) string {
	type keyed struct {
		Registries []packages.Registry
		Bundled    []bool
		Keys       []string
		Digest     string
	}
	k := keyed{Registries: in.Registries, Digest: in.Verifier.BundledDigest}
	for _, r := range in.Registries {
		k.Bundled = append(k.Bundled, r.Bundled)
	}
	for _, key := range in.Verifier.Keys {
		k.Keys = append(k.Keys, key.Name+"\x00"+key.ID())
	}
	b, _ := json.Marshal(k)
	return string(b)
}

func (c *Core) suggestIndexes(ctx context.Context, in *packages.Installer) []registryRead {
	key := registriesKey(in)
	sc := &c.suggest
	for {
		sc.mu.Lock()
		if sc.key == key && time.Now().Before(sc.expires) {
			reads := sc.reads
			sc.mu.Unlock()
			return reads
		}
		if sc.loading == nil {
			break
		}
		loading := sc.loading
		sc.mu.Unlock()
		select {
		case <-loading:
		case <-ctx.Done():
			return []registryRead{{err: ctx.Err()}}
		}
	}
	loading := make(chan struct{})
	sc.loading = loading
	gen := sc.gen
	sc.mu.Unlock()

	readCtx, cancel := context.WithTimeout(c.bgCtx, suggestDeadline)
	reads := make([]registryRead, len(in.Registries))
	var wg sync.WaitGroup
	for i, r := range in.Registries {
		reads[i].registry = r
		wg.Go(func() { reads[i].ix, reads[i].err = packages.ReadIndex(readCtx, in.Client, r, in.Verifier) })
	}
	wg.Wait()
	cancel()
	ttl := suggestTTL
	if slices.ContainsFunc(reads, func(r registryRead) bool { return r.err != nil }) {
		ttl = suggestFailedTTL
	}

	sc.mu.Lock()
	if sc.gen == gen {
		sc.key, sc.reads, sc.expires = key, reads, time.Now().Add(ttl)
	}
	sc.loading = nil
	close(loading)
	sc.mu.Unlock()
	return reads
}

type suggestions struct {
	list []management.PieceSuggestion
	more int
	err  string
	read int
}

func (c *Core) suggestions(ctx context.Context, s *snapshot, slot, pkg string) suggestions {
	out := suggestions{list: []management.PieceSuggestion{}}
	if slot == uipiece.SlotExtensionDetail {
		return out
	}
	in := c.installer(s.Config)
	installed := func(id string) bool {
		_, ok := s.pkgs[id]
		return ok || id == s.Config.Extension.ID
	}
	type candidate struct {
		management.PieceSuggestion
		rank int
	}
	var found []candidate
	seen := map[string]bool{}
	var errs []string
	for _, r := range c.suggestIndexes(ctx, in) {
		if r.err != nil {
			errs = append(errs, r.err.Error())
			continue
		}
		out.read++
		for _, id := range slices.Sorted(maps.Keys(r.ix.Packages)) {
			p := r.ix.Packages[id]
			if seen[id] || !p.Suggests(slot) || (pkg != "" && id != pkg) || installed(id) {
				continue
			}
			version, sha, ok := in.Offer(r.ix, id)
			if !ok {
				continue
			}
			seen[id] = true
			tier, signer := r.ix.TierOf(id)
			rank, notice := 1, packages.UnverifiedNotice
			if tier == packages.TierVerified || tier == packages.TierBundled {
				rank, notice = 0, ""
			}
			found = append(found, candidate{management.PieceSuggestion{ID: id, Title: cmp.Or(p.Title, id), Summary: p.Summary, Registry: r.registry.Name,
				Version: version, SHA256: sha, Tier: tier, Signer: signer, Kinds: orEmpty(p.Kinds), Permissions: orEmpty(p.Permissions), Notice: notice}, rank})
		}
	}
	slices.SortFunc(found, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), strings.Compare(a.ID, b.ID))
	})
	for i, f := range found {
		if i < maxSuggestions {
			out.list = append(out.list, f.PieceSuggestion)
		}
	}
	out.more = max(0, len(found)-maxSuggestions)
	out.err = strings.Join(errs, "; ")
	return out
}

func (c *Core) suggestedSlots(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	s := c.cur.Load()
	var slots []string
	for _, r := range c.suggestIndexes(c.bgCtx, c.installer(s.Config)) {
		if r.err != nil {
			continue
		}
		for _, id := range ids {
			p, ok := r.ix.Packages[id]
			if !ok {
				continue
			}
			for _, slot := range uipiece.SuggestSlots {
				if slot != uipiece.SlotExtensionDetail && p.Suggests(slot) && !slices.Contains(slots, slot) {
					slots = append(slots, slot)
				}
			}
		}
	}
	return slots
}
