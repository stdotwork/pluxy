package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	configHistoryFolder = "config-history"
	configHistoryKeep   = 50
	maxHistoryFile      = 8 << 20
)

var knownClients = []string{"cli", "panel", "app"}

type historyFile struct {
	ID       uint64    `json:"id"`
	At       time.Time `json:"at"`
	By       string    `json:"by"`
	Why      string    `json:"why"`
	Hash     string    `json:"hash"`
	Sections []string  `json:"sections,omitempty"`
	Format   string    `json:"format"`
	Content  string    `json:"content"`
}

func (f historyFile) entry() management.ConfigHistoryEntry {
	why := strings.TrimPrefix(f.Why, "management API: ")
	if n, ok := strings.CutPrefix(why, "restoring config revision "); ok {
		why = "restored revision " + n
	}
	return management.ConfigHistoryEntry{ID: f.ID, At: f.At, By: f.By, Why: why, Hash: f.Hash, Sections: f.Sections}
}

const settingsNamedInWhy = 3

func settingsWhy(changes []configdoc.Change) string {
	var names []string
	for _, ch := range changes {
		if n := ch.Name(); !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	switch {
	case len(names) == 0:
		return "changed settings"
	case len(names) > settingsNamedInWhy:
		return fmt.Sprintf("changed %s and %d more", strings.Join(names[:settingsNamedInWhy], ", "), len(names)-settingsNamedInWhy)
	}
	return "changed " + strings.Join(names, ", ")
}

type configHistory struct {
	dir string

	mu      sync.Mutex
	entries []management.ConfigHistoryEntry
	last    uint64
}

func historyName(id uint64) string { return fmt.Sprintf("%08d.json", id) }

func openConfigHistory(stateDir string) *configHistory {
	h := &configHistory{dir: filepath.Join(stateDir, configHistoryFolder)}
	names, err := os.ReadDir(h.dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("error: config history: %v, so changes are not kept until it can be read", err)
		}
		return h
	}
	for _, n := range names {
		id, err := strconv.ParseUint(strings.TrimSuffix(n.Name(), ".json"), 10, 64)
		if err != nil || !strings.HasSuffix(n.Name(), ".json") || n.Name() != historyName(id) {
			continue
		}
		f, err := h.read(id)
		if err != nil {
			log.Printf("config history: skipped %s: %v", n.Name(), err)
			continue
		}
		h.entries = append(h.entries, f.entry())
		h.last = max(h.last, id)
	}
	slices.SortFunc(h.entries, func(a, b management.ConfigHistoryEntry) int { return int(a.ID) - int(b.ID) })
	return h
}

func (h *configHistory) read(id uint64) (historyFile, error) {
	b, err := private.ReadFile(filepath.Join(h.dir, historyName(id)))
	if err != nil {
		return historyFile{}, err
	}
	if len(b) > maxHistoryFile {
		return historyFile{}, errors.New("too large")
	}
	var f historyFile
	if err := json.Unmarshal(b, &f); err != nil {
		return historyFile{}, err
	}
	if f.ID != id {
		return historyFile{}, errors.New("its ID does not match its name")
	}
	return f, nil
}

func (h *configHistory) get(id uint64) (historyFile, bool) {
	h.mu.Lock()
	known := slices.ContainsFunc(h.entries, func(e management.ConfigHistoryEntry) bool { return e.ID == id })
	h.mu.Unlock()
	if !known {
		return historyFile{}, false
	}
	f, err := h.read(id)
	if err != nil {
		log.Printf("config history: revision %d cannot be read: %v", id, err)
		return historyFile{}, false
	}
	return f, true
}

func (h *configHistory) list(currentHash string) []management.ConfigHistoryEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]management.ConfigHistoryEntry, 0, len(h.entries))
	marked := false
	for _, e := range slices.Backward(h.entries) {
		if !marked && e.Hash == currentHash {
			e.Current, marked = true, true
		}
		out = append(out, e)
	}
	return out
}

func (h *configHistory) record(content []byte, yaml bool, hash, by, why string, sections []string) {
	if h == nil || hash == "" {
		return
	}
	stripped, err := withoutCredentials(content, yaml)
	if err != nil {
		log.Printf("config history: this revision is not kept: %v", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.entries); n > 0 && h.entries[n-1].Hash == hash {
		return
	}
	id := h.last + 1
	f := historyFile{ID: id, At: time.Now().UTC(), By: by, Why: why, Hash: hash, Sections: sections, Format: "json", Content: string(stripped)}
	if yaml {
		f.Format = "yaml"
	}
	b, err := json.Marshal(f)
	if err == nil {
		err = private.WritePath(filepath.Join(h.dir, historyName(id)), b, private.WriteOptions{})
	}
	if err != nil {
		log.Printf("error: config history: revision %d is not kept: %v", id, err)
		return
	}
	h.last = id
	h.entries = append(h.entries, f.entry())
	for len(h.entries) > configHistoryKeep {
		old := h.entries[0]
		if err := os.Remove(filepath.Join(h.dir, historyName(old.ID))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("config history: removing revision %d: %v", old.ID, err)
		}
		h.entries = h.entries[1:]
	}
}

func withoutCredentials(b []byte, yaml bool) ([]byte, error) {
	d, err := configdoc.Parse(b, yaml)
	if err != nil {
		return nil, err
	}
	d.DropCredentials()
	return d.Bytes()
}

func clientOf(r *http.Request) string {
	v := strings.ToLower(strings.TrimSpace(r.Header.Get(management.ClientHeader)))
	if slices.Contains(knownClients, v) {
		return v
	}
	return "api"
}

func (c *Core) activeHash() string {
	if s := c.cur.Load(); s != nil {
		return s.hash
	}
	return ""
}

func (c *Core) recordConfig(b []byte, next, prev *snapshot, hash, who, why string) {
	if who == "" {
		who = "core"
	}
	var sections []string
	if prev != nil {
		sections = configSections(prev.Config, next.Config)
	}
	c.history.record(b, c.isYAML(), hash, who, why, sections)
}

func (c *Core) handleConfigHistory(m *server.Management) {
	m.Handle("GET /config/history", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, management.ConfigHistory{Entries: c.history.list(c.activeHash())})
	})

	m.Handle("GET /config/history/{id}", func(w http.ResponseWriter, r *http.Request) {
		f, ok := c.historyFile(w, r)
		if !ok {
			return
		}
		cur, err := private.ReadFile(c.opts.ConfigPath)
		if err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", "reading the config file: "+err.Error())
			return
		}
		now, err := withoutCredentials(cur, c.isYAML())
		if err == nil {
			now, err = c.redactor.Redact(now, c.isYAML())
		}
		if err != nil {
			respond.Error(w, http.StatusUnprocessableEntity, "invalid_config", "the config file does not parse, so it cannot be compared: "+err.Error())
			return
		}
		then, err := c.redactor.Redact([]byte(f.Content), f.Format == "yaml")
		if err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", fmt.Sprintf("revision %d cannot be shown: %v", f.ID, err))
			return
		}
		entry := f.entry()
		entry.Current = entry.Hash == c.activeHash()
		respond.JSON(w, http.StatusOK, management.ConfigHistoryVersion{ConfigHistoryEntry: entry, Format: f.Format, Content: string(then), Now: string(now)})
	})

	m.Handle("POST /config/history/{id}/restore", func(w http.ResponseWriter, r *http.Request) {
		f, ok := c.historyFile(w, r)
		if !ok {
			return
		}
		if f.Format != c.configFormat() {
			respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf("revision %d is a %s config, and pluxy now runs on a %s one", f.ID, f.Format, c.configFormat()))
			return
		}
		changed := false
		err := c.writeConfigFor(r, fmt.Sprintf("restored revision %d", f.ID), func(cur []byte) ([]byte, error) {
			old, err := configdoc.Parse([]byte(f.Content), c.isYAML())
			if err != nil {
				return nil, &editError{http.StatusInternalServerError, "internal", fmt.Sprintf("revision %d cannot be read: %v", f.ID, err)}
			}
			now, err := configdoc.Parse(cur, c.isYAML())
			if err != nil {
				return nil, err
			}
			if err := old.CopyCredentials(now); err != nil {
				return nil, &editError{http.StatusConflict, "conflict", "the keys in the config file cannot be carried over: " + err.Error()}
			}
			out, err := old.Bytes()
			if err != nil {
				return nil, err
			}
			changed = fileHash(out) != fileHash(cur)
			return out, nil
		})
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, management.ConfigRestored{Restored: f.ID, Changed: changed})
	})
}

func (c *Core) configFormat() string {
	if c.isYAML() {
		return "yaml"
	}
	return "json"
}

func (c *Core) historyFile(w http.ResponseWriter, r *http.Request) (historyFile, bool) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("%q is not a config revision number", r.PathValue("id")))
		return historyFile{}, false
	}
	f, ok := c.history.get(id)
	if !ok {
		respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no config revision %d is kept", id))
	}
	return f, ok
}
