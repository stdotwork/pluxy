package core

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const appearanceFileName = "appearance.json"

var (
	appearanceModes = []string{"system", "light", "dark"}
	planLooks       = []string{"accent", "metal", "ink"}
	layoutChoices   = map[string][]string{
		"frame":  {"inset", "flat"},
		"nav":    {"sidebar", "rail", "top"},
		"list":   {"table", "cards"},
		"detail": {"side", "below"},
		"width":  {"wide", "full", "narrow"},
		"tabs":   {"top", "side"},
	}
)

type appearanceDoc struct {
	Mode    string            `json:"mode,omitempty"`
	Plans   string            `json:"plans,omitempty"`
	Density string            `json:"density,omitempty"`
	Layout  map[string]string `json:"layout,omitempty"`
}

type appearanceStore struct {
	file stateFile

	changing sync.Mutex

	mu    sync.Mutex
	doc   appearanceDoc
	saved bool
}

func newAppearanceStore(stateDir string) *appearanceStore {
	s := &appearanceStore{file: newStateFile[appearanceDoc](stateDir, appearanceFileName, "appearance", "the look is the standard one")}
	s.saved = s.file.load(&s.doc)
	if s.doc.Layout == nil {
		s.doc.Layout = map[string]string{}
	}
	return s
}

type appearancePatch struct {
	Theme   *string            `json:"theme"`
	Mode    *string            `json:"mode"`
	Plans   *string            `json:"plans"`
	Density *string            `json:"density"`
	Layout  map[string]*string `json:"layout"`
}

func validDensity(s string) bool {
	n, err := strconv.ParseFloat(s, 64)
	return err == nil && n >= 0.5 && n <= 2
}

func (p appearancePatch) check() error {
	if p.Mode != nil && *p.Mode != "" && !slices.Contains(appearanceModes, *p.Mode) {
		return fmt.Errorf("mode %q is not one of %v", *p.Mode, appearanceModes)
	}
	if p.Plans != nil && *p.Plans != "" && !slices.Contains(planLooks, *p.Plans) {
		return fmt.Errorf("plans %q is not one of %v", *p.Plans, planLooks)
	}
	if p.Density != nil && *p.Density != "" && !validDensity(*p.Density) {
		return fmt.Errorf("density %q is not a number from 0.5 to 2", *p.Density)
	}
	for name, v := range p.Layout {
		values, ok := layoutChoices[name]
		if !ok {
			return fmt.Errorf("layout.%s is not a layout option; the options are %v", name, layoutNames())
		}
		if v != nil && *v != "" && !slices.Contains(values, *v) {
			return fmt.Errorf("layout.%s %q is not one of %v", name, *v, values)
		}
	}
	return nil
}

func layoutNames() []string {
	names := make([]string, 0, len(layoutChoices))
	for name := range layoutChoices {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (s *appearanceStore) view(theme string) management.Appearance {
	s.mu.Lock()
	defer s.mu.Unlock()
	return management.Appearance{
		Theme:   theme,
		Mode:    s.doc.Mode,
		Plans:   s.doc.Plans,
		Density: s.doc.Density,
		Layout:  maps.Clone(s.doc.Layout),
		Saved:   s.saved,
	}
}

func (s *appearanceStore) apply(p appearancePatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.doc
	next.Layout = maps.Clone(s.doc.Layout)
	if p.Mode != nil {
		next.Mode = *p.Mode
	}
	if p.Plans != nil {
		next.Plans = *p.Plans
	}
	if p.Density != nil {
		next.Density = *p.Density
	}
	for name, v := range p.Layout {
		if v == nil || *v == "" {
			delete(next.Layout, name)
		} else {
			next.Layout[name] = *v
		}
	}
	if err := s.file.write(next); err != nil {
		return err
	}
	s.doc, s.saved = next, true
	return nil
}

func (c *Core) currentTheme() string {
	reply, err := c.themes.list()
	if err != nil {
		return ""
	}
	return reply.Current
}

func (c *Core) applyAppearance(p appearancePatch) error {
	if p.Theme == nil {
		return c.appearance.apply(p)
	}
	previous, err := c.themes.list()
	if err != nil {
		return err
	}
	if err := c.themes.setCurrent(*p.Theme); err != nil {
		return err
	}
	err = c.appearance.apply(p)
	if err != nil && previous.Current != *p.Theme {
		if undo := c.themes.setCurrent(previous.Current); undo != nil {
			return fmt.Errorf("%w; restoring the previous theme failed: %v", err, undo)
		}
	}
	return err
}

func (c *Core) handleAppearance(m *server.Management) {
	m.Handle("GET /appearance", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.appearance.view(c.currentTheme()))
	})

	m.Handle("PATCH /appearance", func(w http.ResponseWriter, r *http.Request) {
		var p appearancePatch
		if !respond.ReadStrict(w, r, &p) {
			return
		}
		if err := p.check(); err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		c.appearance.changing.Lock()
		defer c.appearance.changing.Unlock()
		before := c.keptAppearance()
		defer c.recordAppearance(r, before, "")
		if p.Theme != nil && *p.Theme != "" && !selectableThemeID(*p.Theme) {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("theme ID %q is not valid", *p.Theme))
			return
		}
		if err := c.applyAppearance(p); err != nil {
			if p.Theme != nil {
				c.themeError(w, *p.Theme, err)
			} else {
				respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
			}
			return
		}
		respond.JSON(w, http.StatusOK, c.appearance.view(c.currentTheme()))
	})
}

type keptAppearance struct {
	Theme   string            `json:"theme,omitempty"`
	Mode    string            `json:"mode,omitempty"`
	Plans   string            `json:"plans,omitempty"`
	Density string            `json:"density,omitempty"`
	Layout  map[string]string `json:"layout,omitempty"`
}

func (c *Core) keptAppearance() []byte {
	a := c.appearance.view(c.currentTheme())
	b, err := json.Marshal(keptAppearance{Theme: a.Theme, Mode: a.Mode, Plans: a.Plans, Density: a.Density, Layout: a.Layout})
	if err != nil {
		return nil
	}
	return b
}

func (c *Core) recordAppearance(r *http.Request, before []byte, why string) {
	after := c.keptAppearance()
	if before == nil || after == nil {
		return
	}
	names := changedNames(before, after)
	c.history.recordChange(management.HistoryAppearance, "", before, after, clientOf(r), cmp.Or(why, namesWhy(names)), names)
}

func (c *Core) restoreAppearance(r *http.Request, f historyFile) (management.ConfigRestored, error) {
	out := management.ConfigRestored{Restored: f.ID, Kind: management.HistoryAppearance}
	var kept keptAppearance
	if err := json.Unmarshal([]byte(f.Content), &kept); err != nil {
		return out, &editError{http.StatusInternalServerError, "internal", fmt.Sprintf("revision %d cannot be read", f.ID)}
	}
	p := appearancePatch{Mode: &kept.Mode, Plans: &kept.Plans, Density: &kept.Density, Layout: map[string]*string{}}
	for name := range layoutChoices {
		v := kept.Layout[name]
		p.Layout[name] = &v
	}
	if err := p.check(); err != nil {
		return out, &editError{http.StatusInternalServerError, "internal", fmt.Sprintf("revision %d cannot be put back: %v", f.ID, err)}
	}
	c.appearance.changing.Lock()
	defer c.appearance.changing.Unlock()
	before := c.keptAppearance()
	if tags, ok := ifMatch(r.Header); ok && !slices.Contains(tags, fileHash(before)) {
		return out, &editError{http.StatusPreconditionFailed, "conflict", "the appearance " + errChangedSinceRead.Error()}
	}
	if kept.Theme != c.currentTheme() {
		p.Theme = &kept.Theme
	}
	err := c.applyAppearance(p)
	if errors.Is(err, errNoSuchTheme) {
		out.Notes = append(out.Notes, fmt.Sprintf("theme %s is not installed now, so the theme stays as it is", kept.Theme))
		err = c.appearance.apply(p)
	}
	if err != nil {
		return out, err
	}
	after := c.keptAppearance()
	out.Changed = !bytes.Equal(before, after)
	if out.Changed {
		c.recordAppearance(r, before, fmt.Sprintf("restored revision %d", f.ID))
	}
	return out, nil
}
