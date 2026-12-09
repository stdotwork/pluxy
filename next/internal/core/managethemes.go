package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	maxThemeBytes       = host.MaxThemeBytes
	maxStoredThemes     = 64
	maxThemePartLen     = 64
	themeCurrentFile    = "current"
	maxCurrentFileBytes = 256
)

var (
	errNotRegular    = errors.New("not a regular file")
	errNotTheme      = errors.New("not one JSON object")
	errThemeTooLarge = errors.New("theme exceeds size limit")
	errThemeLimit    = fmt.Errorf("at most %d themes can be stored", maxStoredThemes)
	errNoSuchTheme   = errors.New("no theme has this ID")
)

const builtInThemePublisher = "pluxy"

var builtInThemeIDs = []string{"pluxy/default", "pluxy/paper", "pluxy/terminal"}

const (
	themeSourceStored  = "stored"
	themeSourcePackage = "package"
)

type themeStore struct {
	dir             string
	mu              sync.Mutex
	onSelectChecked func()
	packaged        func() []packageTheme
}

type packageTheme struct {
	ID      string
	Package string
	host.Theme
}

func packageThemes(pkg string, themes []host.Theme) []packageTheme {
	out := make([]packageTheme, 0, len(themes))
	for _, t := range themes {
		out = append(out, packageTheme{ID: pkg + "/" + t.Name, Package: pkg, Theme: t})
	}
	return out
}

func (s *themeStore) packageTheme(id string) (packageTheme, bool) {
	if s.packaged == nil {
		return packageTheme{}, false
	}
	themes := s.packaged()
	i := slices.IndexFunc(themes, func(t packageTheme) bool { return t.ID == id })
	if i < 0 {
		return packageTheme{}, false
	}
	return themes[i], true
}

func newThemeStore(dir string) *themeStore { return &themeStore{dir: dir} }

func (c *Core) handleThemes(m *server.Management) {
	m.Handle("GET /themes", func(w http.ResponseWriter, r *http.Request) {
		reply, err := c.themes.list()
		if err != nil {
			manage.WriteError(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		manage.WriteJSON(w, http.StatusOK, reply)
	})

	m.Handle("GET /themes/{publisher}/{name}", func(w http.ResponseWriter, r *http.Request) {
		pub, name := r.PathValue("publisher"), r.PathValue("name")
		if _, err := parseThemeParts(pub, name); err != nil {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		raw, err := c.themes.get(pub, name)
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotRegular), errors.Is(err, errNotTheme):
			manage.WriteError(w, http.StatusNotFound, "not_found", "no stored theme has this ID")
		case errors.Is(err, errThemeTooLarge):
			manage.WriteError(w, http.StatusRequestEntityTooLarge, "invalid_request", "stored theme exceeds 256 KiB")
		case err != nil:
			manage.WriteError(w, http.StatusInternalServerError, "internal", err.Error())
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(raw)
		}
	})

	m.Handle("GET /themes/{publisher}/{name}/{theme}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := packageThemeID(w, r)
		if !ok {
			return
		}
		t, found := c.themes.packageTheme(id)
		if !found {
			manage.WriteError(w, http.StatusNotFound, "not_found", "no enabled package has a theme with this ID")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(t.Raw)
	})

	readOnly := func(w http.ResponseWriter, r *http.Request) {
		id, ok := packageThemeID(w, r)
		if !ok {
			return
		}
		pkg := r.PathValue("publisher") + "/" + r.PathValue("name")
		if _, found := c.themes.packageTheme(id); !found && r.Method == http.MethodDelete {
			manage.WriteError(w, http.StatusNotFound, "not_found", "no enabled package has a theme with this ID")
			return
		}
		manage.WriteError(w, http.StatusUnprocessableEntity, "refused", fmt.Sprintf(
			"%s is a package's theme ID, and package themes are read only. Disable or remove package %s to take its themes away, or store a copy under an ID of your own, such as my/%s",
			id, pkg, r.PathValue("theme")))
	}
	m.Handle("PUT /themes/{publisher}/{name}/{theme}", readOnly)
	m.Handle("DELETE /themes/{publisher}/{name}/{theme}", readOnly)

	m.Handle("PUT /themes/{publisher}/{name}", func(w http.ResponseWriter, r *http.Request) {
		pub, name := r.PathValue("publisher"), r.PathValue("name")
		id, err := parseThemeParts(pub, name)
		if err != nil {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		if slices.Contains(builtInThemeIDs, id) {
			manage.WriteError(w, http.StatusUnprocessableEntity, "refused",
				fmt.Sprintf("%s is a built-in theme's ID. Use an ID of your own, such as my/%s, and add it again", id, name))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxThemeBytes)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				manage.WriteError(w, http.StatusRequestEntityTooLarge, "invalid_request", fmt.Sprintf("theme body exceeds %d KiB", maxThemeBytes>>10))
				return
			}
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", "reading request body: "+err.Error())
			return
		}
		themeName, ok := parseThemeObject(raw)
		if !ok {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", "theme body must be one valid UTF-8 JSON object")
			return
		}
		summary, err := c.themes.put(pub, name, themeName, raw)
		switch {
		case errors.Is(err, errThemeLimit):
			manage.WriteError(w, http.StatusUnprocessableEntity, "refused", err.Error())
		case errors.Is(err, errNotRegular):
			manage.WriteError(w, http.StatusUnprocessableEntity, "refused", fmt.Sprintf("publisher %q is a file, not a folder", pub))
		case err != nil:
			manage.WriteError(w, http.StatusInternalServerError, "internal", err.Error())
		default:
			manage.WriteJSON(w, http.StatusOK, summary)
		}
	})

	m.Handle("DELETE /themes/{publisher}/{name}", func(w http.ResponseWriter, r *http.Request) {
		pub, name := r.PathValue("publisher"), r.PathValue("name")
		if _, err := parseThemeParts(pub, name); err != nil {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		err := c.themes.remove(pub, name)
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotRegular):
			manage.WriteError(w, http.StatusNotFound, "not_found", "no stored theme has this ID")
		case err != nil:
			manage.WriteError(w, http.StatusInternalServerError, "internal", err.Error())
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})

	m.Handle("PUT /theme", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID *string `json:"id"`
		}
		if !readStrictJSONComplete(w, r, &req) {
			return
		}
		if req.ID == nil {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", "send the theme ID as id")
			return
		}
		if *req.ID != "" && !selectableThemeID(*req.ID) {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("theme ID %q is not valid", *req.ID))
			return
		}
		err := c.themes.setCurrent(*req.ID)
		switch {
		case errors.Is(err, errNoSuchTheme):
			manage.WriteError(w, http.StatusNotFound, "not_found", noSuchThemeMessage(*req.ID))
		case err != nil:
			manage.WriteError(w, http.StatusInternalServerError, "internal", err.Error())
		default:
			manage.WriteJSON(w, http.StatusOK, management.ThemeSelection{ID: *req.ID})
		}
	})
}

func packageThemeID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("publisher") + "/" + r.PathValue("name") + "/" + r.PathValue("theme")
	if !validPackageThemeID(id) {
		manage.WriteError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("a package theme ID is the package ID and the theme's name, publisher/name/theme, with the theme's name matching ^[a-z0-9-]{1,%d}$", maxThemePartLen))
		return "", false
	}
	return id, true
}

func validPackageThemeID(id string) bool {
	i := strings.LastIndexByte(id, '/')
	return i > 0 && host.ValidID(id[:i]) && validThemePart(id[i+1:])
}

func noSuchThemeMessage(id string) string {
	last := len(builtInThemeIDs) - 1
	builtIns := strings.Join(builtInThemeIDs[:last], ", ") + " and " + builtInThemeIDs[last]
	return fmt.Sprintf("no theme has the ID %s. The built-in themes are %s; run \"pluxy theme list\" to see the stored ones", id, builtIns)
}

func uiMayHoldTheme(id string) bool {
	return slices.Contains(builtInThemeIDs, id) || (strings.HasPrefix(id, builtInThemePublisher+"/") && strings.Count(id, "/") == 1)
}

func readStrictJSONComplete(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := manage.ReadBody(w, r)
	if !ok {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		manage.WriteError(w, http.StatusBadRequest, "invalid_request", "request body: "+err.Error())
		return false
	}
	switch err := dec.Decode(new(any)); {
	case err == io.EOF:
		return true
	case err == nil:
		manage.WriteError(w, http.StatusBadRequest, "invalid_request", "request body: unexpected trailing JSON value")
	default:
		manage.WriteError(w, http.StatusBadRequest, "invalid_request", "request body: "+err.Error())
	}
	return false
}

func validThemePart(s string) bool { return host.ValidThemeName(s) }

func parseThemeParts(pub, name string) (string, error) {
	if !validThemePart(pub) || !validThemePart(name) {
		return "", fmt.Errorf("theme ID parts must match ^[a-z0-9-]{1,%d}$", maxThemePartLen)
	}
	if pub == themeCurrentFile {
		return "", fmt.Errorf("publisher %q is reserved", themeCurrentFile)
	}
	return pub + "/" + name, nil
}

func selectableThemeID(id string) bool { return validThemeID(id) || validPackageThemeID(id) }

func validThemeID(id string) bool {
	pub, name, ok := strings.Cut(id, "/")
	if !ok {
		return false
	}
	_, err := parseThemeParts(pub, name)
	return err == nil
}

func parseThemeObject(b []byte) (name string, ok bool) { return host.ParseTheme(b) }

func (s *themeStore) openTop(create bool) (*os.Root, error) {
	return private.Dir{Path: s.dir, Redo: "add the themes again"}.OpenRoot(create)
}

func readRegularInRoot(root *os.Root, name string, limit int64) ([]byte, error) {
	linfo, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !linfo.Mode().IsRegular() {
		return nil, errNotRegular
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(linfo, info) {
		return nil, errNotRegular
	}
	ok, owner, err := private.Owner(f)
	if err != nil {
		return nil, err
	}
	if !ok {
		log.Printf("themes: skipped %s: owned by %s, not by this user", name, owner)
		return nil, errNotRegular
	}
	if info.Size() > limit {
		return nil, errThemeTooLarge
	}
	b, err := bounded.ReadAll(f, limit)
	if errors.Is(err, bounded.ErrTooLarge) {
		return nil, errThemeTooLarge
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (s *themeStore) readCurrentLocked(top *os.Root) string {
	b, err := readRegularInRoot(top, themeCurrentFile, maxCurrentFileBytes)
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(b))
	if !selectableThemeID(id) {
		return ""
	}
	return id
}

func (s *themeStore) listEntriesLocked(top *os.Root) ([]management.ThemeSummary, error) {
	d, err := top.Open(".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	pubDirs, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	themes := []management.ThemeSummary{}
	for _, pe := range pubDirs {
		pub := pe.Name()
		if pub == themeCurrentFile || pe.Type()&fs.ModeSymlink != 0 || !pe.IsDir() || !validThemePart(pub) {
			continue
		}
		pubRoot, err := top.OpenRoot(pub)
		if err != nil {
			continue
		}
		pd, err := pubRoot.Open(".")
		if err != nil {
			pubRoot.Close()
			continue
		}
		files, err := pd.ReadDir(-1)
		pd.Close()
		if err != nil {
			pubRoot.Close()
			continue
		}
		for _, fe := range files {
			fname := fe.Name()
			if fe.Type()&fs.ModeSymlink != 0 || !strings.HasSuffix(fname, ".json") {
				continue
			}
			name := strings.TrimSuffix(fname, ".json")
			if !validThemePart(name) {
				continue
			}
			raw, themeName, err := readThemeInRoot(pubRoot, fname)
			if err != nil {
				continue
			}
			themes = append(themes, management.ThemeSummary{
				ID:     pub + "/" + name,
				Name:   themeName,
				Bytes:  len(raw),
				Source: themeSourceStored,
			})
		}
		pubRoot.Close()
	}
	slices.SortFunc(themes, func(a, b management.ThemeSummary) int { return strings.Compare(a.ID, b.ID) })
	return themes, nil
}

func (s *themeStore) list() (management.ThemesReply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reply := management.ThemesReply{Themes: []management.ThemeSummary{}}
	top, err := s.openTop(false)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return management.ThemesReply{}, err
	default:
		defer top.Close()
		if reply.Themes, err = s.listEntriesLocked(top); err != nil {
			return management.ThemesReply{}, err
		}
		reply.Current = s.readCurrentLocked(top)
	}
	if s.packaged != nil {
		for _, t := range s.packaged() {
			reply.Themes = append(reply.Themes, management.ThemeSummary{ID: t.ID, Name: t.Title, Bytes: len(t.Raw), Source: themeSourcePackage, Package: t.Package})
		}
	}
	slices.SortFunc(reply.Themes, func(a, b management.ThemeSummary) int { return strings.Compare(a.ID, b.ID) })
	return reply, nil
}

func (s *themeStore) swap(store func(), themes []packageTheme) {
	s.mu.Lock()
	defer s.mu.Unlock()
	store()
	top, err := s.openTop(false)
	if err != nil {
		return
	}
	defer top.Close()
	cur := s.readCurrentLocked(top)
	if !validPackageThemeID(cur) || slices.ContainsFunc(themes, func(t packageTheme) bool { return t.ID == cur }) {
		return
	}
	if err := top.Remove(themeCurrentFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("themes: clearing the selected theme %s, whose package is not loaded: %v", cur, err)
		return
	}
	if err := private.SyncDir(top); err != nil {
		log.Printf("themes: clearing the selected theme %s: %v", cur, err)
	}
	log.Printf("themes: the selected theme %s comes from a package that is not loaded; the default theme is selected", cur)
}

func (s *themeStore) get(pub, name string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	top, err := s.openTop(false)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	pubInfo, err := top.Lstat(pub)
	if err != nil {
		return nil, err
	}
	if pubInfo.Mode()&fs.ModeSymlink != 0 || !pubInfo.IsDir() {
		return nil, errNotRegular
	}
	pubRoot, err := top.OpenRoot(pub)
	if err != nil {
		return nil, err
	}
	defer pubRoot.Close()
	raw, _, err := readThemeInRoot(pubRoot, name+".json")
	return raw, err
}

func readThemeInRoot(root *os.Root, fname string) (raw []byte, themeName string, err error) {
	raw, err = readRegularInRoot(root, fname, maxThemeBytes)
	if err != nil {
		return nil, "", err
	}
	themeName, ok := parseThemeObject(raw)
	if !ok {
		return nil, "", errNotTheme
	}
	return raw, themeName, nil
}

func (s *themeStore) put(pub, name, themeName string, raw []byte) (management.ThemeSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	top, err := s.openTop(true)
	if err != nil {
		return management.ThemeSummary{}, err
	}
	defer top.Close()

	if pubInfo, err := top.Lstat(pub); err == nil {
		if pubInfo.Mode()&fs.ModeSymlink != 0 || !pubInfo.IsDir() {
			return management.ThemeSummary{}, errNotRegular
		}
	}
	themes, err := s.listEntriesLocked(top)
	if err != nil {
		return management.ThemeSummary{}, err
	}
	id := pub + "/" + name
	stored := slices.ContainsFunc(themes, func(t management.ThemeSummary) bool { return t.ID == id })
	if !stored && len(themes) >= maxStoredThemes {
		return management.ThemeSummary{}, errThemeLimit
	}

	if err := top.Mkdir(pub, private.DirMode); err == nil {
		if err := private.SyncDir(top); err != nil {
			return management.ThemeSummary{}, err
		}
	} else if !errors.Is(err, fs.ErrExist) {
		return management.ThemeSummary{}, err
	}
	pubRoot, err := top.OpenRoot(pub)
	if err != nil {
		return management.ThemeSummary{}, err
	}
	defer pubRoot.Close()
	if err := private.WriteFile(pubRoot, filepath.Join(s.dir, pub), ".theme-", name+".json", raw); err != nil {
		return management.ThemeSummary{}, err
	}
	return management.ThemeSummary{
		ID:     pub + "/" + name,
		Name:   themeName,
		Bytes:  len(raw),
		Source: themeSourceStored,
	}, nil
}

func (s *themeStore) remove(pub, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	top, err := s.openTop(false)
	if err != nil {
		return err
	}
	defer top.Close()
	pubInfo, err := top.Lstat(pub)
	if err != nil {
		return err
	}
	if pubInfo.Mode()&fs.ModeSymlink != 0 || !pubInfo.IsDir() {
		return errNotRegular
	}
	pubRoot, err := top.OpenRoot(pub)
	if err != nil {
		return err
	}
	fname := name + ".json"
	linfo, lerr := pubRoot.Lstat(fname)
	if lerr != nil {
		pubRoot.Close()
		return lerr
	}
	if !linfo.Mode().IsRegular() {
		pubRoot.Close()
		return errNotRegular
	}
	if err := pubRoot.Remove(fname); err != nil {
		pubRoot.Close()
		return err
	}
	if err := private.SyncDir(pubRoot); err != nil {
		pubRoot.Close()
		return err
	}
	pubRoot.Close()
	if top.Remove(pub) == nil {
		_ = private.SyncDir(top)
	}
	if s.readCurrentLocked(top) == pub+"/"+name {
		if err := top.Remove(themeCurrentFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return private.SyncDir(top)
	}
	return nil
}

func (s *themeStore) storedLocked(id string) (bool, error) {
	top, err := s.openTop(false)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer top.Close()
	themes, err := s.listEntriesLocked(top)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(themes, func(t management.ThemeSummary) bool { return t.ID == id }), nil
}

func (s *themeStore) setCurrent(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" {
		top, err := s.openTop(false)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer top.Close()
		if err := top.Remove(themeCurrentFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return private.SyncDir(top)
	}
	if validPackageThemeID(id) {
		if _, ok := s.packageTheme(id); !ok {
			return errNoSuchTheme
		}
	} else if !uiMayHoldTheme(id) {
		stored, err := s.storedLocked(id)
		if err != nil {
			return err
		}
		if !stored {
			return errNoSuchTheme
		}
	}
	if s.onSelectChecked != nil {
		s.onSelectChecked()
	}
	top, err := s.openTop(true)
	if err != nil {
		return err
	}
	defer top.Close()
	return private.WriteFile(top, s.dir, ".current-", themeCurrentFile, []byte(id+"\n"))
}
