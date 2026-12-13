package core

import (
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"sync"

	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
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
	file *stateFile

	mu    sync.Mutex
	doc   appearanceDoc
	saved bool
}

func newAppearanceStore(stateDir string) *appearanceStore {
	s := &appearanceStore{file: &stateFile{path: filepath.Join(stateDir, appearanceFileName), version: 1, what: "appearance"}}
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

func (s *appearanceStore) apply(p appearancePatch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Mode != nil {
		s.doc.Mode = *p.Mode
	}
	if p.Plans != nil {
		s.doc.Plans = *p.Plans
	}
	if p.Density != nil {
		s.doc.Density = *p.Density
	}
	for name, v := range p.Layout {
		if v == nil || *v == "" {
			delete(s.doc.Layout, name)
		} else {
			s.doc.Layout[name] = *v
		}
	}
	s.saved = true
	s.file.save(s.doc)
}

func (c *Core) currentTheme() string {
	reply, err := c.themes.list()
	if err != nil {
		return ""
	}
	return reply.Current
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
		if p.Theme != nil {
			if *p.Theme != "" && !selectableThemeID(*p.Theme) {
				respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("theme ID %q is not valid", *p.Theme))
				return
			}
			if err := c.themes.setCurrent(*p.Theme); err != nil {
				c.themeError(w, *p.Theme, err)
				return
			}
		}
		c.appearance.apply(p)
		respond.JSON(w, http.StatusOK, c.appearance.view(c.currentTheme()))
	})
}
