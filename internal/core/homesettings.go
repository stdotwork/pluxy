package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const homeSettingsWhy = "settings from your home"

type homeOwned struct {
	Stops      []spendStop               `json:"spend_stops,omitempty"`
	Routing    route.Config              `json:"routing"`
	Extensions map[string]homeModelRules `json:"extensions,omitempty"`
}

type homeModelRules struct {
	ModelAlias     []route.ModelAlias `json:"model_alias,omitempty"`
	ExcludedModels []string           `json:"excluded_models,omitempty"`
}

func homeOwnedSetting(name string) bool {
	return strings.HasPrefix(name, "routing.") || strings.HasPrefix(name, "extensions.<id>.")
}

func homeOwnedOf(cfg *server.Config) homeOwned {
	out := homeOwned{Routing: cfg.Routing, Extensions: map[string]homeModelRules{}}
	add := func(id string, x server.ExtensionConfig) {
		if len(x.ModelAlias) > 0 || len(x.ExcludedModels) > 0 {
			out.Extensions[id] = homeModelRules{ModelAlias: x.ModelAlias, ExcludedModels: x.ExcludedModels}
		}
	}
	for id, x := range cfg.Extensions {
		if id != cfg.Extension.ID {
			add(id, x)
		}
	}
	if id := cfg.Extension.ID; id != "" {
		add(id, cfg.Extension)
	}
	return out
}

func checkHomeOwned(raw json.RawMessage) error {
	_, err := parseHomeOwned(raw)
	return err
}

func parseHomeOwned(raw json.RawMessage) (homeOwned, error) {
	var o homeOwned
	if err := json.Unmarshal(raw, &o); err != nil {
		return homeOwned{}, err
	}
	if err := o.Routing.Validate(); err != nil {
		return homeOwned{}, err
	}
	for id, r := range o.Extensions {
		if !host.ValidID(id) {
			return homeOwned{}, fmt.Errorf("extensions: %q is not a package ID", id)
		}
		for i, a := range r.ModelAlias {
			if strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Alias) == "" {
				return homeOwned{}, fmt.Errorf("extensions.%s.model_alias[%d] needs a name and an alias", id, i)
			}
		}
	}
	return o, nil
}

func (o homeOwned) routingJSON() ([]byte, error) {
	o.Stops = nil
	return json.Marshal(o)
}

func (o homeOwned) apply(cfg *server.Config) {
	cfg.Routing = o.Routing
	if id := cfg.Extension.ID; id != "" {
		r := o.Extensions[id]
		cfg.Extension.ModelAlias, cfg.Extension.ExcludedModels = r.ModelAlias, r.ExcludedModels
	}
	extensions := make(map[string]server.ExtensionConfig, len(cfg.Extensions)+len(o.Extensions))
	for id, x := range cfg.Extensions {
		x.ModelAlias, x.ExcludedModels = nil, nil
		extensions[id] = x
	}
	for _, id := range slices.Sorted(maps.Keys(o.Extensions)) {
		x := extensions[id]
		x.ID, x.ModelAlias, x.ExcludedModels = id, o.Extensions[id].ModelAlias, o.Extensions[id].ExcludedModels
		extensions[id] = x
	}
	cfg.Extensions = extensions
}

func (c *Core) shareSettings() {
	c.homeSettingsMu.Lock()
	defer c.homeSettingsMu.Unlock()
	s := c.cur.Load()
	if c.home == nil || s == nil {
		return
	}
	o := homeOwnedOf(s.Config)
	o.Stops = c.spending.shared()
	raw, err := json.Marshal(o)
	if err != nil {
		log.Printf("error: link: the settings this home shares cannot be written: %v", err)
		return
	}
	c.home.ShareSettings(link.HomeSettings{Config: raw, Packages: sharedPackages(s.pkgs)})
}

func sharedPackages(pkgs packages.State) []link.HomePackage {
	out := []link.HomePackage{}
	for _, p := range pkgs.Sorted() {
		shared := link.HomePackage{ID: p.ID, Enabled: p.Enabled}
		if !p.Trial {
			shared.Version, shared.Source = p.Version, homeSource(p)
		}
		out = append(out, shared)
	}
	return out
}

func homeSource(p packages.Installed) packages.Source {
	src := p.From()
	src.Commit = ""
	local := src.Kind == packages.SourceFile || src.Kind == packages.SourceFolder ||
		src.Kind == packages.SourceURL && !wirecase.HasScheme(src.URL, "https")
	if local || src.Redacted() != src {
		return packages.Source{}
	}
	return src
}

type homeOverlay struct {
	raw      json.RawMessage
	revision link.RoutingRevision
}

func (c *Core) takeHomeSettings(s link.HomeSettings) {
	c.storeHomeSettings(s, 0)
}

func (c *Core) storeHomeSettings(s link.HomeSettings, rev link.RoutingRevision) bool {
	var next *homeOverlay
	var stops []spendStop
	if len(s.Config) > 0 {
		o, err := parseHomeOwned(s.Config)
		if err != nil {
			log.Printf("error: link: your home's settings are not applied, so this pluxy keeps the ones it had: %s", cleanText(err.Error()))
			return false
		}
		stops = o.Stops
		b, err := o.routingJSON()
		if err != nil {
			log.Printf("error: link: your home's routing cannot be written: %v", err)
			return false
		}
		next = &homeOverlay{raw: b, revision: rev}
	}
	c.spending.mu.Lock()
	c.spending.home = stops
	c.spending.mu.Unlock()
	was := c.overlay.Load()
	if was != nil && next != nil && bytes.Equal(was.raw, next.raw) {
		return false
	}
	c.overlay.Store(next)
	return was != nil || next != nil
}

func (c *Core) matchesRestoredRouting(raw json.RawMessage) bool {
	active, restored := c.cur.Load(), c.overlay.Load()
	if active == nil || active.routingRevision != 0 || restored == nil || restored.revision != 0 {
		return false
	}
	want, err := parseHomeOwned(raw)
	if err != nil {
		return false
	}
	b, err := want.routingJSON()
	if err != nil || !bytes.Equal(b, restored.raw) {
		return false
	}
	got, err := homeOwnedOf(active.Config).routingJSON()
	return err == nil && bytes.Equal(b, got)
}

func (c *Core) homeSettingsChanged(s link.HomeSettings, rev link.RoutingRevision) bool {
	changed := c.storeHomeSettings(s, rev)
	if changed {
		select {
		case c.homeApply <- struct{}{}:
		default:
		}
	}
	c.lentProviders.poke()
	c.homeBound.again()
	return changed && !s.Empty()
}

func (c *Core) applyHomeSettings(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.homeApply:
		}
		c.reloading.Lock()
		overlay := c.overlay.Load()
		err := c.loadConfig("home", true, homeSettingsWhy)
		c.reloading.Unlock()
		if err != nil {
			if overlay != nil {
				c.node.RoutingResult(overlay.revision, false)
			}
			log.Printf("error: link: the settings from your home could not be applied: %v", err)
		}
	}
}

func (c *Core) overlayHome(cfg *server.Config) link.RoutingRevision {
	overlay := c.overlay.Load()
	if overlay == nil {
		return 0
	}
	o, err := parseHomeOwned(overlay.raw)
	if err != nil {
		log.Printf("error: link: your home's settings are not applied: %v", err)
		return 0
	}
	o.apply(cfg)
	return overlay.revision
}

func (c *Core) managedOnHome() string {
	if home, linked := c.linkedHome(); linked {
		return home
	}
	return ""
}

func refuseHomeSettingsEdit(home string, before, after *server.Config) error {
	was, err := json.Marshal(homeOwnedOf(before))
	if err != nil {
		return err
	}
	now, err := json.Marshal(homeOwnedOf(after))
	if err != nil {
		return err
	}
	if bytes.Equal(was, now) && slices.Equal(before.Extension.ModelAlias, after.Extension.ModelAlias) &&
		slices.Equal(before.Extension.ExcludedModels, after.Extension.ExcludedModels) {
		return nil
	}
	return &editError{http.StatusConflict, "conflict", fmt.Sprintf("routing, fallback chains and model names are managed on your home %s while this pluxy is linked to it: change them there", home)}
}

func (c *Core) homeOfPackage(id string) string {
	home, _ := c.homePackageState(id)
	return home
}

func (c *Core) homePackageState(id string) (home string, enabled bool) {
	home, p := c.homeEntry(id)
	return home, p.Enabled
}

func (c *Core) homeEntry(id string) (home string, p link.HomePackage) {
	name, linked := c.linkedHome()
	if !linked {
		return "", link.HomePackage{}
	}
	for _, p := range c.node.HomeSettings().Packages {
		if p.ID == id {
			return name, p
		}
	}
	return "", link.HomePackage{}
}

type homePackageError struct{ id, home string }

func (e *homePackageError) Error() string {
	return fmt.Sprintf("%v: %s is managed on your home %s while this pluxy is linked to it: change it there", packages.ErrConflict, e.id, e.home)
}

func (e *homePackageError) Unwrap() error { return packages.ErrConflict }

func (c *Core) refuseHomePackage(id string) error {
	if home := c.homeOfPackage(id); home != "" {
		return &homePackageError{id: id, home: home}
	}
	return nil
}

func (c *Core) refuseHomeOwned(w http.ResponseWriter, what string) bool {
	home := c.managedOnHome()
	if home == "" {
		return false
	}
	respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf("%s is managed on your home %s while this pluxy is linked to it: change it there", what, home))
	return true
}

func (c *Core) installHomeVersion(ctx context.Context, id, version string) (PackageView, error) {
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	cur, had := c.cur.Load().pkgs[id]
	if had && cur.Pinned {
		return PackageView{}, fmt.Errorf("%w: %s is pinned at %s on this device", packages.ErrConflict, id, cur.Version)
	}
	if had && cur.Version == version {
		v, _ := c.packageView(id)
		return v, nil
	}
	var sources []packages.Source
	if had && cur.From().Updates() {
		sources = append(sources, sourceOf(cur))
	}
	for _, r := range c.installer(c.Config()).Registries {
		src := packages.Source{Kind: packages.SourceRegistry, Registry: r.Name, ID: id}
		if !slices.ContainsFunc(sources, src.Same) {
			sources = append(sources, src)
		}
	}
	err := fmt.Errorf("%w: no registry this device uses offers %s %s", packages.ErrNotFound, id, version)
	for _, src := range sources {
		staged, ferr := c.fetch(ctx, packages.Request{Source: src, Version: version})
		if ferr == nil {
			return c.commit(staged, InstallRequest{Enable: !had, Replace: true}, false)
		}
		if ctx.Err() != nil {
			return PackageView{}, ferr
		}
		if errors.Is(err, packages.ErrNotFound) && !errors.Is(ferr, packages.ErrNotFound) {
			err = ferr
		}
	}
	return PackageView{}, err
}
