package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/routers"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type packageRouters struct {
	g   *host.Managed
	pkg *routers.Package
}

func (c *Core) prepareRouters(next, prev *snapshot) error {
	for _, id := range slices.Sorted(maps.Keys(next.exts)) {
		g := next.exts[id]
		m := g.Manifest()
		decls := m.Contributions().Routing
		if decls.Empty() {
			continue
		}
		if prev != nil {
			if i := slices.IndexFunc(prev.routers, func(r packageRouters) bool { return r.g == g }); i >= 0 {
				next.routers = append(next.routers, prev.routers[i])
				continue
			}
		}
		pkg, err := routers.New(id, m.Title, decls, g)
		if err != nil {
			return err
		}
		pkg.Pool = g.HookPool
		pkg.Previews = func() bool { return g.Info().ProtocolMinor >= protocol.PreviewMinor }
		next.routers = append(next.routers, packageRouters{g: g, pkg: pkg})
	}
	slices.SortFunc(next.routers, func(a, b packageRouters) int { return strings.Compare(a.pkg.ID, b.pkg.ID) })
	return nil
}

func stoppedRouters(id, manifest string, cause error) *routers.Package {
	m, err := host.LoadManifest(manifest)
	if err != nil || m.ID != id || m.Contributions().Routing.Empty() {
		return nil
	}
	pkg, err := routers.New(id, m.Title, m.Contributions().Routing, notRunning{cause})
	if err != nil {
		return nil
	}
	return pkg
}

func findStrategy(name string, pkgs []packageRouters) *routers.Router {
	for _, p := range pkgs {
		for _, s := range p.pkg.Strategies() {
			if s.Name() == name {
				return s
			}
		}
	}
	return nil
}

func virtualModels(pkgs []packageRouters) map[string]*routers.Router {
	out := map[string]*routers.Router{}
	for _, p := range pkgs {
		for _, m := range p.pkg.Models() {
			if _, taken := out[m.ID()]; !taken {
				out[m.ID()] = m
			}
		}
	}
	return out
}

func (c *Core) ModelClash(id string) string {
	s := c.cur.Load()
	if s == nil {
		return ""
	}
	return modelClash(id, s.routers)
}

func modelClash(id string, pkgs []packageRouters) string {
	i := slices.IndexFunc(pkgs, func(p packageRouters) bool { return p.pkg.ID == id })
	if i < 0 {
		return ""
	}
	winners := virtualModels(pkgs)
	var out []string
	for _, m := range pkgs[i].pkg.Models() {
		var others []string
		for _, p := range pkgs {
			if p.pkg.ID != id && slices.ContainsFunc(p.pkg.Models(), func(o *routers.Router) bool { return o.ID() == m.ID() }) {
				others = append(others, p.pkg.ID)
			}
		}
		verb := "adds"
		switch {
		case len(others) == 0:
			continue
		case len(others) > 1:
			verb = "add"
		}
		out = append(out, fmt.Sprintf("%s adds the model %s, which %s also %s: requests for %s go to %s.", id, m.ID(), strings.Join(others, " and "), verb, m.ID(), winners[m.ID()].Package()))
	}
	return strings.Join(out, " ")
}

func routerSet(strategy string, pkgs []packageRouters) *route.Routers {
	if len(pkgs) == 0 {
		return nil
	}
	set := &route.Routers{Models: map[string]route.VirtualModel{}}
	if s := findStrategy(strategy, pkgs); s != nil {
		set.Strategy = s
	}
	for name, m := range virtualModels(pkgs) {
		set.Models[name] = m
	}
	return set
}

func routerStatus(strategy string, pkgs []packageRouters) ([]routers.PackageStatus, *management.StrategyStatus) {
	models := virtualModels(pkgs)
	var out []routers.PackageStatus
	for _, p := range pkgs {
		out = append(out, p.pkg.Status(func(r *routers.Router) (bool, string) {
			switch {
			case r.Name() == strategy:
				return true, ""
			case slices.Contains(p.pkg.Models(), r):
				if w := models[r.ID()]; w != r {
					return false, fmt.Sprintf("%s declares a virtual model of the same name", w.Package())
				}
				return true, ""
			}
			return false, ""
		}))
	}
	var st *management.StrategyStatus
	if route.ExtensionStrategy(strategy) {
		st = &management.StrategyStatus{Name: strategy, Installed: findStrategy(strategy, pkgs) != nil, Default: route.DefaultBuiltin()}
	}
	return out, st
}

func (c *Core) offersStrategy(name string) bool {
	cur := c.cur.Load()
	return cur != nil && findStrategy(name, cur.routers) != nil
}

var builtinStrategies = []management.Strategy{
	{ID: route.StrategySoonestReset, Title: "Use the one with most to spare", Summary: "Uses the account with the most quota left for the time until it resets, so less goes unused."},
	{ID: route.StrategyRoundRobin, Title: "Spread evenly", Summary: "Each request goes to the next account in turn."},
	{ID: route.StrategyFillFirst, Title: "Use one, then the next", Summary: "Uses the first account until it runs out, then the next."},
	{ID: route.StrategyLeastActive, Title: "Use the least busy", Summary: "Sends each request to the account serving the fewest requests now."},
	{ID: route.StrategyWeighted, Title: "Spread by weight", Summary: "Takes turns in proportion to each account's weight."},
}

func settingsStrategy(name string) string {
	if name == "" {
		return route.DefaultBuiltin()
	}
	return name
}

func (c *Core) Strategies() management.StrategiesReply {
	cur := c.cur.Load()
	var pkgs []packageRouters
	var configured string
	if cur != nil {
		pkgs, configured = cur.routers, cur.Config.Routing.Strategy
	}
	selected := settingsStrategy(configured)
	reply := management.StrategiesReply{Strategies: []management.Strategy{}, Selected: selected, InUse: selected}
	for _, b := range builtinStrategies {
		b.BuiltIn, b.Selected = true, b.ID == selected
		reply.Strategies = append(reply.Strategies, b)
	}
	for _, p := range pkgs {
		for _, s := range p.pkg.Strategies() {
			reply.Strategies = append(reply.Strategies, management.Strategy{ID: s.Name(), Title: s.Title(), Summary: s.Summary(),
				Package: p.pkg.ID, Selected: s.Name() == selected})
		}
	}
	if route.ExtensionStrategy(selected) && findStrategy(selected, pkgs) == nil {
		reply.InUse = route.DefaultBuiltin()
	}
	return reply
}
