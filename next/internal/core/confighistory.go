package core

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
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
	configHistoryFolder   = "config-history"
	settingsHistoryFolder = "settings"
	configHistoryKeep     = 50
	maxHistoryFile        = 8 << 20
	asItWas               = "as it was before the next change"
)

var knownClients = []string{"cli", "panel", "app"}

type historyFile struct {
	ID       uint64    `json:"id"`
	Kind     string    `json:"kind,omitempty"`
	Account  string    `json:"account,omitempty"`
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
	return management.ConfigHistoryEntry{ID: f.ID, Kind: f.kind(), Account: f.Account, At: f.At, By: f.By, Why: why, Hash: f.Hash, Sections: f.Sections}
}

func (f historyFile) kind() string { return cmp.Or(f.Kind, management.HistoryConfig) }

const settingsNamedInWhy = 3

func settingsWhy(changes []configdoc.Change) string {
	var names []string
	for _, ch := range changes {
		if n := ch.Name(); !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return namesWhy(names)
}

func namesWhy(names []string) string {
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

func (h *configHistory) folder(kind string) string {
	if kind == management.HistoryConfig {
		return h.dir
	}
	return filepath.Join(h.dir, settingsHistoryFolder)
}

func (h *configHistory) path(kind string, id uint64) string {
	return filepath.Join(h.folder(kind), historyName(id))
}

func openConfigHistory(stateDir string) *configHistory {
	h := &configHistory{dir: filepath.Join(stateDir, configHistoryFolder)}
	config := h.load(management.HistoryConfig)
	settings := h.withoutCopies(h.load(""))
	taken := map[uint64]bool{}
	for _, f := range config {
		taken[f.ID] = true
		h.entries = append(h.entries, f.entry())
		h.last = max(h.last, f.ID)
	}
	from := uint64(math.MaxUint64)
	var earliest time.Time
	for i, f := range slices.Backward(settings) {
		h.last = max(h.last, f.ID)
		if taken[f.ID] || i < len(settings)-1 && f.At.After(earliest) {
			from = min(from, f.ID)
		}
		if i == len(settings)-1 || f.At.Before(earliest) {
			earliest = f.At
		}
	}
	var moving []historyFile
	for _, f := range settings {
		if f.ID >= from {
			moving = append(moving, f)
			continue
		}
		h.entries = append(h.entries, f.entry())
	}
	slices.SortFunc(h.entries, func(a, b management.ConfigHistoryEntry) int { return cmp.Compare(a.ID, b.ID) })
	h.renumber(moving)
	return h
}

func copyKey(f historyFile) string {
	return strings.Join([]string{f.kind(), f.Account, f.At.UTC().Format(time.RFC3339Nano), f.Hash, f.By}, "\x00")
}

func (h *configHistory) withoutCopies(files []historyFile) []historyFile {
	slices.SortFunc(files, func(a, b historyFile) int { return cmp.Compare(b.ID, a.ID) })
	seen := map[string]bool{}
	var out []historyFile
	for _, f := range files {
		key := copyKey(f)
		if seen[key] {
			if err := os.Remove(h.path(f.kind(), f.ID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				log.Printf("config history: removing %s, a copy of a renumbered entry: %v", historyName(f.ID), err)
			}
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	slices.Reverse(out)
	return out
}

func (h *configHistory) renumber(moving []historyFile) {
	slices.SortStableFunc(moving, func(a, b historyFile) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	renumbered := map[uint64]uint64{}
	for _, f := range moving {
		was := f.ID
		if n, ok := strings.CutPrefix(f.Why, "restored revision "); ok {
			if id, err := strconv.ParseUint(n, 10, 64); err == nil && renumbered[id] != 0 {
				f.Why = fmt.Sprintf("restored revision %d", renumbered[id])
			}
		}
		if !h.writeLocked(f) {
			continue
		}
		renumbered[was] = h.last
		if err := os.Remove(h.path(f.kind(), was)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("config history: removing %s after it was renumbered %d: %v", historyName(was), h.last, err)
		}
	}
}

func (h *configHistory) load(kind string) []historyFile {
	names, err := os.ReadDir(h.folder(kind))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("error: config history: %v, so changes are not kept until it can be read", err)
		}
		return nil
	}
	var out []historyFile
	for _, n := range names {
		id, err := strconv.ParseUint(strings.TrimSuffix(n.Name(), ".json"), 10, 64)
		if err != nil || !strings.HasSuffix(n.Name(), ".json") || n.Name() != historyName(id) {
			continue
		}
		f, err := h.read(kind, id)
		if err != nil {
			log.Printf("config history: skipped %s: %v", n.Name(), err)
			continue
		}
		if (f.kind() == management.HistoryConfig) != (kind == management.HistoryConfig) {
			log.Printf("config history: skipped %s: it is kept in the wrong folder", n.Name())
			continue
		}
		out = append(out, f)
	}
	return out
}

func (h *configHistory) read(kind string, id uint64) (historyFile, error) {
	b, err := private.ReadFile(h.path(kind, id))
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
	i := slices.IndexFunc(h.entries, func(e management.ConfigHistoryEntry) bool { return e.ID == id })
	kind := ""
	if i >= 0 {
		kind = h.entries[i].Kind
	}
	h.mu.Unlock()
	if i < 0 {
		return historyFile{}, false
	}
	f, err := h.read(kind, id)
	if err != nil {
		log.Printf("config history: revision %d cannot be read: %v", id, err)
		return historyFile{}, false
	}
	return f, true
}

func (h *configHistory) list(current func(kind, account string) string) []management.ConfigHistoryEntry {
	h.mu.Lock()
	entries := slices.Clone(h.entries)
	h.mu.Unlock()
	type subject struct{ kind, account string }
	hashes := map[subject]string{}
	marked := map[subject]bool{}
	out := make([]management.ConfigHistoryEntry, 0, len(entries))
	for _, e := range slices.Backward(entries) {
		s := subject{e.Kind, e.Account}
		now, known := hashes[s]
		if !known {
			now = current(e.Kind, e.Account)
			hashes[s] = now
		}
		if !marked[s] && now != "" && e.Hash == now {
			e.Current, marked[s] = true, true
		}
		out = append(out, e)
	}
	return out
}

func (h *configHistory) newestLocked(kind, account string) *management.ConfigHistoryEntry {
	for i := len(h.entries) - 1; i >= 0; i-- {
		if e := &h.entries[i]; e.Kind == kind && e.Account == account {
			return e
		}
	}
	return nil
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
	if e := h.newestLocked(management.HistoryConfig, ""); e != nil && e.Hash == hash {
		return
	}
	f := historyFile{By: by, Why: why, Hash: hash, Sections: sections, Format: "json", Content: string(stripped)}
	if yaml {
		f.Format = "yaml"
	}
	if h.writeLocked(f) {
		h.pruneLocked()
	}
}

func (h *configHistory) recordChange(kind, account string, before, after []byte, by, why string, sections []string) {
	if h == nil || after == nil {
		return
	}
	beforeHash, afterHash := fileHash(before), fileHash(after)
	if before != nil && beforeHash == afterHash {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.newestLocked(kind, account); before != nil && (e == nil || e.Hash != beforeHash) {
		if !h.writeLocked(historyFile{Kind: kind, Account: account, By: "core", Why: asItWas, Hash: beforeHash, Format: kind, Content: string(before)}) {
			return
		}
	}
	if e := h.newestLocked(kind, account); e != nil && e.Hash == afterHash {
		return
	}
	if h.writeLocked(historyFile{Kind: kind, Account: account, By: by, Why: why, Hash: afterHash, Sections: sections, Format: kind, Content: string(after)}) {
		h.pruneLocked()
	}
}

func (h *configHistory) writeLocked(f historyFile) bool {
	f.ID = h.last + 1
	if f.At.IsZero() {
		f.At = time.Now().UTC()
	}
	b, err := json.Marshal(f)
	if err == nil {
		err = private.WritePath(h.path(f.kind(), f.ID), b, private.WriteOptions{})
	}
	if err != nil {
		log.Printf("error: config history: revision %d is not kept: %v", f.ID, err)
		return false
	}
	h.last = f.ID
	h.entries = append(h.entries, f.entry())
	return true
}

func (h *configHistory) pruneLocked() {
	for _, config := range []bool{true, false} {
		ofKind := func(e management.ConfigHistoryEntry) bool { return (e.Kind == management.HistoryConfig) == config }
		n := 0
		for _, e := range h.entries {
			if ofKind(e) {
				n++
			}
		}
		for i := 0; n > configHistoryKeep && i < len(h.entries); {
			old := h.entries[i]
			if !ofKind(old) {
				i++
				continue
			}
			if err := os.Remove(h.path(old.Kind, old.ID)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				log.Printf("config history: removing revision %d: %v", old.ID, err)
			}
			h.entries = slices.Delete(h.entries, i, i+1)
			n--
		}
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
		respond.JSON(w, http.StatusOK, management.ConfigHistory{Entries: c.history.list(func(kind, account string) string {
			_, hash, _ := c.historyNow(m, kind, account)
			return hash
		})})
	})

	m.Handle("GET /config/history/{id}", func(w http.ResponseWriter, r *http.Request) {
		f, ok := c.historyFile(w, r)
		if !ok {
			return
		}
		if f.kind() != management.HistoryConfig {
			entry := f.entry()
			v := management.ConfigHistoryVersion{ConfigHistoryEntry: entry, Format: "json", Content: indentedJSON(f.Content)}
			if now, hash, ok := c.historyNow(m, f.kind(), f.Account); ok && !c.historyGone(m, f) {
				v.Now, v.NowHash, v.Current = indentedJSON(now), hash, hash == f.Hash
			} else {
				v.Gone = true
			}
			respond.JSON(w, http.StatusOK, v)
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
		respond.JSON(w, http.StatusOK, management.ConfigHistoryVersion{ConfigHistoryEntry: entry, Format: f.Format, Content: string(then), Now: string(now), NowHash: fileHash(cur)})
	})

	m.Handle("POST /config/history/{id}/restore", func(w http.ResponseWriter, r *http.Request) {
		f, ok := c.historyFile(w, r)
		if !ok {
			return
		}
		if f.kind() != management.HistoryConfig {
			var out management.ConfigRestored
			var err error
			switch f.kind() {
			case management.HistoryAccount:
				out, err = c.restoreAccount(m, r, f)
			case management.HistoryAppearance:
				out, err = c.restoreAppearance(r, f)
			default:
				err = &editError{http.StatusConflict, "conflict", fmt.Sprintf("revision %d is of a kind this pluxy cannot put back (%s)", f.ID, f.kind())}
			}
			if err != nil {
				c.writeChangeError(w, err)
				return
			}
			respond.JSON(w, http.StatusOK, out)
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
		respond.JSON(w, http.StatusOK, management.ConfigRestored{Restored: f.ID, Kind: management.HistoryConfig, Changed: changed})
	})
}

func (c *Core) historyNow(m *server.Management, kind, account string) (content, hash string, ok bool) {
	var b []byte
	switch kind {
	case management.HistoryConfig:
		h := c.activeHash()
		return "", h, h != ""
	case management.HistoryAccount:
		b, ok = m.KeptAccount(account)
	case management.HistoryAppearance:
		b = c.keptAppearance()
		ok = b != nil
	}
	if !ok {
		return "", "", false
	}
	return string(b), fileHash(b), true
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
