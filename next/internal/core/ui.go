package core

import (
	"encoding/json"
	"errors"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/extconfig"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/pages"
	"github.com/stdotwork/pluxy/next/internal/server"
)

func (c *Core) SetPagesPort(port int) { c.pagesPort.Store(int64(port)) }

func (c *Core) PagesFolder(id, fp string) (pages.Folder, bool) {
	cur := c.cur.Load()
	if cur == nil {
		return pages.Folder{}, false
	}
	g := cur.exts[id]
	if g == nil || g.Manifest().UI == nil || pages.FingerprintKey(g.Fingerprint()) != fp {
		return pages.Folder{}, false
	}
	return pages.Folder{Dir: g.Manifest().UIDir(), Files: g.UIFiles()}, true
}

type UIView struct {
	PagesOrigin string        `json:"pages_origin,omitempty"`
	PagesError  string        `json:"pages_error,omitempty"`
	Extensions  []UIExtension `json:"extensions"`
}

type UIExtension struct {
	ID          string   `json:"id"`
	Version     string   `json:"version"`
	Permissions []string `json:"permissions"`
	Pages       []UIPage `json:"pages"`
	Config      bool     `json:"config"`
}

type UIPage struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Short string `json:"short"`
	URL   string `json:"url"`
}

func (c *Core) PagesOrigin(panelHost string) (string, error) {
	return pages.Origin(c.Config().ExtensionPages.URL, panelHost, int(c.pagesPort.Load()))
}

func (c *Core) UI(panelHost string) UIView {
	v := UIView{Extensions: []UIExtension{}}
	origin, err := c.PagesOrigin(panelHost)
	if err != nil {
		v.PagesError = err.Error()
	} else {
		v.PagesOrigin = origin
	}
	cur := c.cur.Load()
	if cur == nil {
		return v
	}
	for _, id := range slices.Sorted(maps.Keys(cur.exts)) {
		g := cur.exts[id]
		m := g.Manifest()
		if m.UI == nil && m.Settings() == nil {
			continue
		}
		x := UIExtension{ID: id, Version: m.Version, Permissions: []string{}, Pages: []UIPage{}, Config: m.Settings() != nil}
		if m.UI != nil {
			x.Permissions = append(x.Permissions, m.UI.Permissions...)
			for _, p := range m.UI.Pages {
				page := UIPage{ID: p.ID, Title: p.Title, Short: p.Short}
				if v.PagesOrigin != "" {
					page.URL = v.PagesOrigin + pages.Path(id, g.Fingerprint(), p.Path)
				}
				x.Pages = append(x.Pages, page)
			}
		}
		v.Extensions = append(v.Extensions, x)
	}
	return v
}

var ErrNoSettings = errors.New("the extension does not run or has no settings")

type SettingsView struct {
	Schema json.RawMessage `json:"schema"`
	extconfig.View
}

func (c *Core) schema(id string) (*extconfig.Schema, error) {
	cur := c.cur.Load()
	var g *host.Managed
	if cur != nil {
		g = cur.exts[id]
	}
	if g == nil || g.Manifest().Settings() == nil {
		return nil, ErrNoSettings
	}
	return g.Manifest().Settings(), nil
}

func (c *Core) Settings(id string) (SettingsView, error) {
	s, err := c.schema(id)
	if err != nil {
		return SettingsView{}, err
	}
	stored, err := c.settings.Load(id)
	if err != nil {
		return SettingsView{}, err
	}
	return SettingsView{Schema: s.Raw(), View: s.View(stored)}, nil
}

func (c *Core) ChangeSettings(id string, change extconfig.Values) (SettingsView, error) {
	c.settingsMu.Lock()
	defer c.settingsMu.Unlock()
	return c.changeSettingsLocked(id, change)
}

func (c *Core) changeSettingsWith(id string, change func(now extconfig.Values) extconfig.Values) (bool, error) {
	c.settingsMu.Lock()
	defer c.settingsMu.Unlock()
	now, err := c.settings.Load(id)
	if err != nil {
		return false, err
	}
	values := change(now.Values)
	if values == nil {
		return false, nil
	}
	_, err = c.changeSettingsLocked(id, values)
	return err == nil, err
}

func (c *Core) changeSettingsLocked(id string, change extconfig.Values) (SettingsView, error) {
	s, err := c.schema(id)
	if err != nil {
		return SettingsView{}, err
	}
	next, err := c.settings.Change(id, s, change)
	if err != nil {
		return SettingsView{}, err
	}
	rev := c.settingsRev(id).Add(1)
	cur := c.cur.Load()
	if c.settingsRead != nil {
		c.settingsRead()
	}
	if cur != nil && cur.exts[id] != nil {
		cur.exts[id].Configure(programSettings(s, next, rev))
	}
	return SettingsView{Schema: s.Raw(), View: s.View(next)}, nil
}

func (c *Core) settingsRev(id string) *atomic.Uint64 {
	rev, _ := c.settingsRevs.LoadOrStore(id, new(atomic.Uint64))
	return rev.(*atomic.Uint64)
}

func (c *Core) programSettings(m *host.Manifest) (host.Settings, error) {
	s := m.Settings()
	if s == nil {
		return host.Settings{}, nil
	}
	rev := c.settingsRev(m.ID).Load()
	stored, err := c.settings.Load(m.ID)
	if err != nil {
		return host.Settings{}, err
	}
	return programSettings(s, stored, rev), nil
}

func (c *Core) catchUpSettings(next *snapshot) {
	c.settingsMu.Lock()
	defer c.settingsMu.Unlock()
	for id, g := range next.exts {
		s := g.Manifest().Settings()
		if s == nil || !host.Attaches(g.Info()) {
			continue
		}
		rev := c.settingsRev(id).Load()
		if g.SettingsRev() >= rev {
			continue
		}
		stored, err := c.settings.Load(id)
		if err != nil {
			log.Printf("error: settings of %s: %v; its program keeps the settings it has", id, err)
			continue
		}
		g.Configure(programSettings(s, stored, rev))
	}
}

func programSettings(s *extconfig.Schema, stored extconfig.Stored, rev uint64) host.Settings {
	values := s.Program(stored)
	b, _ := json.Marshal(values)
	secrets := configdoc.SettingsSecrets(b)
	for _, v := range s.Secrets(values) {
		if len(v) >= configdoc.MinTextSecret {
			secrets = append(secrets, v)
		}
	}
	return host.Settings{Values: b, Secrets: secrets, Rev: rev}
}

func (c *Core) handleUI(m *server.Management) {
	m.Handle("GET /ui", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.UI(r.Host))
	})
	m.Handle("GET /extensions/{publisher}/{name}/config", func(w http.ResponseWriter, r *http.Request) {
		v, err := c.Settings(manage.PackageID(r))
		writeSettings(w, v, err)
	})
	m.Handle("PATCH /extensions/{publisher}/{name}/config", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Values extconfig.Values `json:"values"`
		}
		if !respond.ReadJSON(w, r, &req) {
			return
		}
		if req.Values == nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", `the body must be {"values": {...}}`)
			return
		}
		v, err := c.ChangeSettings(manage.PackageID(r), req.Values)
		writeSettings(w, v, err)
	})
}

func writeSettings(w http.ResponseWriter, v SettingsView, err error) {
	var invalid *extconfig.Invalid
	switch {
	case err == nil:
		respond.JSON(w, http.StatusOK, v)
	case errors.Is(err, ErrNoSettings):
		respond.Error(w, http.StatusNotFound, "not_found", err.Error())
	case errors.As(err, &invalid):
		respond.Error(w, http.StatusUnprocessableEntity, "invalid_config", invalid.Error())
	default:
		respond.Error(w, http.StatusInternalServerError, "internal", strings.TrimSpace(err.Error()))
	}
}
