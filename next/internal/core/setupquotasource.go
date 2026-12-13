package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	t3CodeTool        = "t3code"
	t3CodeName        = "T3 Code"
	t3CodeSourceID    = "pluxy"
	quotaSourcesDir   = "quota-sources"
	t3CodeSourceLabel = "pluxy"
	// T3 Code moves a secret written into its settings file to its own secret store and leaves
	// this mark in its place: https://github.com/pingdotgg/t3code/blob/main/apps/server/src/settingsSecrets.ts
	t3CodeStoredSecret = "\u2022\u2022\u2022\u2022\u2022\u2022"
)

type quotaSourceRecord struct {
	Tool  string `json:"tool"`
	KeyID string `json:"key_id"`
}

func (c *Core) handleQuotaSource(m *server.Management) {
	m.Handle("GET /setup/quota-source", func(w http.ResponseWriter, r *http.Request) {
		u, err := c.quotaSourceURL(r)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		tool, err := c.t3CodeState()
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, management.QuotaSource{URL: u, Tools: []management.QuotaSourceTool{tool}})
	})
	m.Handle("POST /setup/quota-source/{tool}/connect", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !respond.ReadOptional(w, r, &req) || !knownQuotaTool(w, r.PathValue("tool")) {
			return
		}
		v, err := c.ConnectT3Code()
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, v)
	})
	m.Handle("POST /setup/quota-source/{tool}/disconnect", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !respond.ReadOptional(w, r, &req) || !knownQuotaTool(w, r.PathValue("tool")) {
			return
		}
		v, err := c.DisconnectT3Code()
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, v)
	})
}

func knownQuotaTool(w http.ResponseWriter, tool string) bool {
	if strings.EqualFold(tool, t3CodeTool) || strings.EqualFold(tool, "t3-code") {
		return true
	}
	respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("pluxy sets up no tool %q to read its quota (supported: %s)", tool, t3CodeTool))
	return false
}

func (c *Core) quotaSourceURL(r *http.Request) (string, error) {
	if r != nil && !server.FromThisMachine(r) {
		base, err := server.ReachedURL(r)
		if err != nil {
			return "", &editError{http.StatusBadRequest, "invalid_request", err.Error()}
		}
		return base + server.QuotaPath, nil
	}
	listen, tlsEnable := c.setupCoreTarget()
	base, err := server.LocalURL(listen, tlsEnable)
	if err != nil {
		return "", &editError{http.StatusInternalServerError, "internal", "core's own address is not known: " + err.Error()}
	}
	return base + server.QuotaPath, nil
}

func t3CodeHome() string {
	if v := strings.TrimSpace(os.Getenv("T3CODE_HOME")); v != "" {
		if rest, ok := strings.CutPrefix(v, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == filepath.Separator) {
			v = filepath.Join(userHomeDir(), rest)
		}
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	return filepath.Join(userHomeDir(), ".t3")
}

func t3CodeSettingsPath() string {
	return filepath.Join(t3CodeHome(), "userdata", "settings.json")
}

func t3CodeInstalled() bool {
	st, err := os.Stat(filepath.Dir(t3CodeSettingsPath()))
	return err == nil && st.IsDir()
}

func (c *Core) quotaSourceDir() private.Dir {
	return private.Dir{Path: filepath.Join(filepath.Dir(c.setup.statePath), quotaSourcesDir)}
}

func (c *Core) quotaSourceRecord() (*quotaSourceRecord, error) {
	b, err := private.ReadFile(filepath.Join(c.quotaSourceDir().Path, t3CodeTool+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec quotaSourceRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, fmt.Errorf("reading what pluxy kept of setting up %s: %v", t3CodeName, err)
	}
	if rec.Tool != t3CodeTool {
		return nil, fmt.Errorf("what pluxy kept of setting up %s names another tool, %q", t3CodeName, rec.Tool)
	}
	return &rec, nil
}

func (c *Core) saveQuotaSourceRecord(rec *quotaSourceRecord) error {
	d := c.quotaSourceDir()
	root, err := d.OpenRoot(rec != nil)
	if errors.Is(err, fs.ErrNotExist) && rec == nil {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	name := t3CodeTool + ".json"
	if rec == nil {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return private.SyncDir(root)
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return private.Write(root, d.Path, ".tmp-", name, append(b, '\n'), private.WriteOptions{})
}

func (c *Core) t3CodeState() (management.QuotaSourceTool, error) {
	tool := management.QuotaSourceTool{ID: t3CodeTool, Name: t3CodeName, Installed: t3CodeInstalled()}
	if tool.Installed {
		tool.Settings = homePath(userHomeDir(), t3CodeSettingsPath())
		entry, err := readT3CodeSource(t3CodeSettingsPath())
		if err != nil {
			return tool, fileError(err)
		}
		tool.Connected = entry != nil
	}
	rec, err := c.quotaSourceRecord()
	if err != nil {
		return tool, fileError(err)
	}
	if rec != nil {
		if k, ok := c.quotaKey(rec.KeyID); ok {
			v := c.keyView(k)
			tool.Key = &v
		}
	}
	return tool, nil
}

func (c *Core) ConnectT3Code() (management.QuotaSourceConnection, error) {
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	path := t3CodeSettingsPath()
	if !t3CodeInstalled() {
		return management.QuotaSourceConnection{}, &editError{http.StatusUnprocessableEntity, "refused",
			fmt.Sprintf("%s is not installed on the computer pluxy runs on (%s does not exist): give it the address and a quota key instead", t3CodeName, filepath.Dir(path))}
	}
	u, err := c.quotaSourceURL(nil)
	if err != nil {
		return management.QuotaSourceConnection{}, err
	}
	rec, err := c.quotaSourceRecord()
	if err != nil {
		return management.QuotaSourceConnection{}, fileError(err)
	}
	if _, err := readT3CodeSource(path); err != nil {
		return management.QuotaSourceConnection{}, fileError(err)
	}
	key, made := "", false
	if rec != nil {
		key, _ = c.quotaKey(rec.KeyID)
	}
	if key == "" {
		if key, err = c.addQuotaKeyNamed(t3CodeName); err != nil {
			return management.QuotaSourceConnection{}, err
		}
		made = true
		if err := c.saveQuotaSourceRecord(&quotaSourceRecord{Tool: t3CodeTool, KeyID: c.keyID(key)}); err != nil {
			c.dropQuotaKey(c.keyID(key))
			return management.QuotaSourceConnection{}, err
		}
	}
	change, err := writeT3CodeSource(path, &t3CodeSource{Kind: "http", Label: t3CodeSourceLabel, URL: u, ManagementKey: key, Enabled: true}, !made)
	if err != nil {
		if made {
			c.dropQuotaKey(c.keyID(key))
			_ = c.saveQuotaSourceRecord(rec)
		}
		return management.QuotaSourceConnection{}, fileError(err)
	}
	log.Printf("setup: %s reads pluxy's quota from %s: %s %s", t3CodeName, u, homePath(userHomeDir(), path), change)
	tool, err := c.t3CodeState()
	if err != nil {
		return management.QuotaSourceConnection{}, err
	}
	return management.QuotaSourceConnection{Tool: tool, Change: change, KeyMade: made}, nil
}

func (c *Core) DisconnectT3Code() (management.QuotaSourceConnection, error) {
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	rec, err := c.quotaSourceRecord()
	if err != nil {
		return management.QuotaSourceConnection{}, fileError(err)
	}
	change := management.ClientFileUnchanged
	if t3CodeInstalled() {
		if change, err = writeT3CodeSource(t3CodeSettingsPath(), nil, false); err != nil {
			return management.QuotaSourceConnection{}, fileError(err)
		}
	}
	if rec == nil && change == management.ClientFileUnchanged {
		return management.QuotaSourceConnection{}, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("pluxy did not set up %s to read its quota", t3CodeName)}
	}
	removed := false
	if rec != nil {
		removed = c.dropQuotaKey(rec.KeyID)
		if err := c.saveQuotaSourceRecord(nil); err != nil {
			return management.QuotaSourceConnection{}, err
		}
	}
	tool, err := c.t3CodeState()
	if err != nil {
		return management.QuotaSourceConnection{}, err
	}
	return management.QuotaSourceConnection{Tool: tool, Change: change, KeyRemoved: removed}, nil
}

func (c *Core) addQuotaKeyNamed(label string) (string, error) {
	key := "pq-" + newKey()
	return key, c.WriteConfig("management API: quota key for "+label, c.edit(func(d *configdoc.Doc) error {
		if err := d.AddQuotaKey(key); err != nil {
			return err
		}
		return d.SetClientKeyLabel(c.keyID(key), label)
	}))
}

func (c *Core) dropQuotaKey(id string) bool {
	found := false
	err := c.WriteConfig("management API: quota key removed", c.edit(func(d *configdoc.Doc) error {
		_, err := d.RemoveQuotaKeys(func(k string) bool {
			drop := c.keyID(k) == id
			found = found || drop
			return drop
		})
		switch {
		case err != nil:
			return err
		case !found:
			return errNoFile
		}
		d.RemoveClientKeyLabel(id)
		return nil
	}))
	if err != nil && !errors.Is(err, errNoFile) {
		log.Printf("error: setup: removing the quota key pluxy made for %s: %v", t3CodeName, err)
	}
	return err == nil && found
}

type t3CodeSource struct {
	Kind          string `json:"kind"`
	Label         string `json:"label"`
	URL           string `json:"url"`
	ManagementKey string `json:"managementKey"`
	Enabled       bool   `json:"enabled"`
}

type jsonMember struct {
	key   string
	value json.RawMessage
}

func jsonMembers(b []byte) ([]jsonMember, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var out []jsonMember
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, jsonMember{key, v})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more after the JSON object")
	}
	return out, nil
}

func lastMember(ms []jsonMember, key string) (json.RawMessage, bool) {
	for i := len(ms) - 1; i >= 0; i-- {
		if ms[i].key == key {
			return ms[i].value, true
		}
	}
	return nil, false
}

func withMember(ms []jsonMember, key string, value json.RawMessage) []jsonMember {
	at := slices.IndexFunc(ms, func(m jsonMember) bool { return m.key == key })
	ms = slices.DeleteFunc(slices.Clone(ms), func(m jsonMember) bool { return m.key == key })
	if value == nil {
		return ms
	}
	if at < 0 || at > len(ms) {
		at = len(ms)
	}
	return slices.Insert(ms, at, jsonMember{key, value})
}

func encodeObject(ms []jsonMember) ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := json.Marshal(m.key)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func readT3CodeSettings(path string) ([]jsonMember, fs.FileMode, error) {
	b, err := private.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, st.Mode().Perm(), nil
	}
	ms, err := jsonMembers(b)
	if err != nil {
		return nil, 0, fmt.Errorf("%s is not a JSON object pluxy can change (%v): add the quota source in %s's settings instead", path, err, t3CodeName)
	}
	return ms, st.Mode().Perm(), nil
}

func sources(ms []jsonMember) ([]jsonMember, error) {
	raw, ok := lastMember(ms, "usageLimitSources")
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return nil, nil
	}
	return jsonMembers(raw)
}

func readT3CodeSource(path string) (*t3CodeSource, error) {
	ms, _, err := readT3CodeSettings(path)
	if err != nil {
		return nil, err
	}
	srcs, err := sources(ms)
	if err != nil {
		return nil, fmt.Errorf("%s: usageLimitSources is not a JSON object: %v", path, err)
	}
	raw, ok := lastMember(srcs, t3CodeSourceID)
	if !ok {
		return nil, nil
	}
	var s t3CodeSource
	if json.Unmarshal(raw, &s) != nil || s.Kind != "http" || !strings.HasSuffix(s.URL, server.QuotaPath) {
		return nil, nil
	}
	return &s, nil
}

func writeT3CodeSource(path string, src *t3CodeSource, keyKept bool) (string, error) {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	ms, mode, err := readT3CodeSettings(path)
	if err != nil {
		return "", err
	}
	srcs, err := sources(ms)
	if err != nil {
		return "", fmt.Errorf("%s: usageLimitSources is not a JSON object: %v", path, err)
	}
	old, had := lastMember(srcs, t3CodeSourceID)
	var entry json.RawMessage
	if src != nil {
		if entry, err = json.Marshal(src); err != nil {
			return "", err
		}
	}
	if src == nil && !had {
		return management.ClientFileUnchanged, nil
	}
	if src != nil && had {
		var before t3CodeSource
		if json.Unmarshal(old, &before) == nil && keyKept && before.ManagementKey == t3CodeStoredSecret {
			before.ManagementKey = src.ManagementKey
		}
		if before == *src {
			return management.ClientFileUnchanged, nil
		}
	}
	srcs = withMember(srcs, t3CodeSourceID, entry)
	var obj json.RawMessage
	if len(srcs) > 0 {
		if obj, err = encodeObject(srcs); err != nil {
			return "", err
		}
	}
	existed := ms != nil || mode != 0
	ms = withMember(ms, "usageLimitSources", obj)
	compact, err := encodeObject(ms)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return "", err
	}
	out.WriteByte('\n')
	if mode == 0 {
		mode = private.FileMode
	}
	if err := private.WritePath(path, out.Bytes(), private.WriteOptions{Mode: mode}); err != nil {
		return "", err
	}
	switch {
	case src == nil:
		return management.ClientFileRemoved, nil
	case !existed:
		return management.ClientFileCreated, nil
	}
	return management.ClientFileChanged, nil
}
