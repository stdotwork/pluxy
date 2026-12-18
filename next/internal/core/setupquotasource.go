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

	"github.com/stdotwork/pluxy/next/internal/agenttools"
	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/toolenv"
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
		respond.JSON(w, http.StatusOK, management.QuotaSource{URL: u, Tools: []management.QuotaSourceTool{c.t3CodeState()}})
	})
	m.Handle("POST /setup/quota-source/{tool}/connect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AgentTools *bool `json:"agent_tools"`
		}
		if !respond.ReadOptional(w, r, &req) || !knownQuotaTool(w, r.PathValue("tool")) {
			return
		}
		v, err := c.ConnectT3Code(req.AgentTools)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, v)
	})
	m.Handle("POST /setup/quota-source/{tool}/agent-tools", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			On *bool `json:"on"`
		}
		if !respond.ReadJSON(w, r, &req) || !knownQuotaTool(w, r.PathValue("tool")) {
			return
		}
		if req.On == nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "on is true or false")
			return
		}
		v, err := c.SetT3CodeAgentTools(*req.On)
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
	respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("pluxy sets up no outside tool %q (supported: %s)", tool, t3CodeTool))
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

func t3CodeHome(env toolenv.Env) string {
	if v := env.Get(toolenv.T3CodeHome); v != "" {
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

func t3CodeSettingsPath(env toolenv.Env) string {
	return filepath.Join(t3CodeHome(env), "userdata", "settings.json")
}

func t3CodeInstalled(env toolenv.Env) bool {
	st, err := os.Stat(filepath.Dir(t3CodeSettingsPath(env)))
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

func (c *Core) t3CodeState() management.QuotaSourceTool {
	env := c.toolEnv()
	tool := management.QuotaSourceTool{ID: t3CodeTool, Name: t3CodeName, Installed: t3CodeInstalled(env)}
	var problems []string
	if tool.Installed {
		tool.Settings = homePath(userHomeDir(), t3CodeSettingsPath(env))
		entry, err := readT3CodeSource(t3CodeSettingsPath(env))
		if err != nil {
			problems = append(problems, err.Error())
		} else if u, err := c.quotaSourceURL(nil); err == nil {
			tool.Connected = entry.readsFrom(u)
		}
	}
	rec, err := c.quotaSourceRecord()
	if err != nil {
		problems = append(problems, err.Error())
	}
	if rec != nil {
		if k, ok := c.quotaKey(rec.KeyID); ok {
			v := c.keyView(k)
			tool.Key = &v
		}
	}
	tool.AgentTools = management.AgentToolsOff
	if tool.Installed && len(problems) == 0 {
		var why string
		if tool.AgentTools, why = c.t3AgentToolsState(env); why != "" {
			problems = append(problems, why)
		}
	}
	tool.Problem = c.scrub(strings.Join(problems, "; "))
	return tool
}

func (c *Core) staleQuotaSource() *management.StaleClient {
	env := c.toolEnv()
	if !t3CodeInstalled(env) {
		return nil
	}
	rec, err := c.quotaSourceRecord()
	if err != nil || rec == nil {
		return nil
	}
	entry, err := readT3CodeSource(t3CodeSettingsPath(env))
	if err != nil || entry == nil || entry.Kind != "http" {
		return nil
	}
	u, err := c.quotaSourceURL(nil)
	if err != nil || entry.URL == u {
		return nil
	}
	return &management.StaleClient{ID: t3CodeTool, Name: t3CodeName, Config: homePath(userHomeDir(), t3CodeSettingsPath(env)),
		CanConnect: true, ConnectedByPluxy: true, QuotaSource: true}
}

func (c *Core) ConnectT3Code(agentTools *bool) (management.QuotaSourceConnection, error) {
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	env := c.toolEnv()
	path := t3CodeSettingsPath(env)
	if !t3CodeInstalled(env) {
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
	if _, err := editT3CodeSource(path, connectEdit(rec, u, "", false)); err != nil {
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
			c.undoQuotaKey(c.keyID(key))
			return management.QuotaSourceConnection{}, err
		}
	}
	change, err := editT3CodeSource(path, connectEdit(&quotaSourceRecord{Tool: t3CodeTool, KeyID: c.keyID(key)}, u, key, !made))
	if err != nil {
		if made {
			c.undoQuotaKey(c.keyID(key))
			_ = c.saveQuotaSourceRecord(rec)
		}
		return management.QuotaSourceConnection{}, fileError(err)
	}
	log.Printf("setup: %s reads pluxy's quota from %s: %s %s", t3CodeName, u, homePath(userHomeDir(), path), change)
	reply := management.QuotaSourceConnection{Change: change, KeyMade: made}
	switch {
	case agentTools != nil && !*agentTools:
		if _, _, err := c.removeT3AgentTools(); err != nil {
			reply.AgentToolsProblem = err.Error()
		}
	case agentTools != nil || rec == nil:
		if _, err := c.addT3AgentTools(); err != nil {
			reply.AgentToolsProblem = err.Error()
			log.Printf("setup: %s reads pluxy's quota, but adding pluxy's agent tools failed: %v", t3CodeName, err)
		}
	}
	reply.Tool = c.t3CodeState()
	return reply, nil
}

func connectEdit(rec *quotaSourceRecord, u, key string, keyKept bool) sourceEdit {
	return func(old json.RawMessage, had bool) (json.RawMessage, bool, error) {
		if had {
			before, ok := decodeT3CodeSource(old)
			switch {
			case rec == nil && !before.pointsAt(u):
				return nil, false, &editError{http.StatusConflict, "conflict", fmt.Sprintf(
					"%s already has a quota source named %q that pluxy did not set up, so pluxy leaves it as it is: remove or rename it in %s's settings, then connect again", t3CodeName, t3CodeSourceID, t3CodeName)}
			case ok && before.keyFromProvider():
				return nil, false, &editError{http.StatusConflict, "conflict", fmt.Sprintf(
					"%s's quota source %q takes its key from a secret provider, so pluxy leaves it as it is: change it in %s's settings, or remove it there and connect again", t3CodeName, t3CodeSourceID, t3CodeName)}
			case key == "":
				return nil, false, nil
			case ok && before.Kind == "http" && before.URL == u && before.Label == t3CodeSourceLabel && before.enabled() && before.holds(key, keyKept):
				return nil, false, nil
			}
		}
		if key == "" {
			return nil, false, nil
		}
		entry, err := newT3CodeSource(u, key)
		return entry, err == nil, err
	}
}

func (c *Core) DisconnectT3Code() (management.QuotaSourceConnection, error) {
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	env := c.toolEnv()
	rec, err := c.quotaSourceRecord()
	if err != nil {
		return management.QuotaSourceConnection{}, fileError(err)
	}
	u, _ := c.quotaSourceURL(nil)
	change, foreign, keyInFile := management.ClientFileUnchanged, false, ""
	toolsChange, toolsForeign, err := c.removeT3AgentTools()
	if err != nil {
		return management.QuotaSourceConnection{}, err
	}
	if t3CodeInstalled(env) {
		change, err = editT3CodeSource(t3CodeSettingsPath(env), func(old json.RawMessage, had bool) (json.RawMessage, bool, error) {
			if !had {
				return nil, false, nil
			}
			before, _ := decodeT3CodeSource(old)
			if rec == nil && !before.pointsAt(u) {
				foreign = true
				return nil, false, nil
			}
			keyInFile = before.key()
			return nil, true, nil
		})
		if err != nil {
			return management.QuotaSourceConnection{}, fileError(err)
		}
	}
	if rec == nil && change == management.ClientFileUnchanged && toolsChange == management.ClientFileUnchanged {
		why := fmt.Sprintf("pluxy did not set up %s to read its quota", t3CodeName)
		if foreign {
			why = fmt.Sprintf("the quota source named %q in %s's settings was not set up by pluxy, so pluxy leaves it as it is", t3CodeSourceID, t3CodeName)
		}
		return management.QuotaSourceConnection{}, &editError{http.StatusConflict, "conflict", why}
	}
	keyID := ""
	switch {
	case rec != nil:
		keyID = rec.KeyID
	case keyInFile != "":
		if _, ok := c.quotaKey(c.keyID(keyInFile)); ok {
			keyID = c.keyID(keyInFile)
		}
	}
	removed := false
	if keyID != "" {
		if removed, err = c.dropQuotaKey(keyID); err != nil {
			return management.QuotaSourceConnection{}, err
		}
	}
	if rec != nil {
		if err := c.saveQuotaSourceRecord(nil); err != nil {
			return management.QuotaSourceConnection{}, err
		}
	}
	toolsRemoved := !toolsForeign && toolsChange != management.ClientFileUnchanged
	if change == management.ClientFileUnchanged {
		change = toolsChange
	}
	return management.QuotaSourceConnection{Tool: c.t3CodeState(), Change: change, KeyRemoved: removed, AgentToolsRemoved: toolsRemoved}, nil
}

func (c *Core) addQuotaKeyNamed(label string) (string, error) {
	key := "pq-" + newKey()
	return key, c.WriteConfig("added a quota key for "+label, c.edit(func(d *configdoc.Doc) error {
		if err := d.AddQuotaKey(key); err != nil {
			return err
		}
		return d.SetClientKeyLabel(c.keyID(key), label)
	}))
}

func (c *Core) undoQuotaKey(id string) {
	if _, err := c.dropQuotaKey(id); err != nil {
		log.Printf("error: setup: removing the quota key pluxy made for %s: %v", t3CodeName, err)
	}
}

func (c *Core) dropQuotaKey(id string) (bool, error) {
	err := c.WriteConfig("removed a quota key", c.edit(func(d *configdoc.Doc) error {
		found := false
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
	switch {
	case errors.Is(err, errNoFile):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

type t3CodeSource struct {
	Kind          string          `json:"kind"`
	Label         string          `json:"label,omitempty"`
	URL           string          `json:"url"`
	ManagementKey json.RawMessage `json:"managementKey,omitempty"`
	Enabled       *bool           `json:"enabled,omitempty"`
}

func newT3CodeSource(u, key string) (json.RawMessage, error) {
	k, err := json.Marshal(key)
	if err != nil {
		return nil, err
	}
	on := true
	return json.Marshal(t3CodeSource{Kind: "http", Label: t3CodeSourceLabel, URL: u, ManagementKey: k, Enabled: &on})
}

func decodeT3CodeSource(raw json.RawMessage) (*t3CodeSource, bool) {
	var s t3CodeSource
	if json.Unmarshal(raw, &s) != nil {
		return nil, false
	}
	return &s, true
}

func (s *t3CodeSource) enabled() bool { return s.Enabled == nil || *s.Enabled }

func (s *t3CodeSource) pointsAt(u string) bool {
	return s != nil && s.Kind == "http" && u != "" && s.URL == u
}

func (s *t3CodeSource) readsFrom(u string) bool { return s.pointsAt(u) && s.enabled() }

func (s *t3CodeSource) key() string {
	var k string
	if s == nil || json.Unmarshal(s.ManagementKey, &k) != nil {
		return ""
	}
	return k
}

func (s *t3CodeSource) keyFromProvider() bool {
	v := bytes.TrimSpace(s.ManagementKey)
	return len(v) > 0 && v[0] == '{'
}

func (s *t3CodeSource) holds(key string, keyKept bool) bool {
	k := s.key()
	return k == key || keyKept && k == t3CodeStoredSecret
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

type t3CodeSettings struct {
	raw     []byte
	exists  bool
	members []jsonMember
}

type t3Section struct {
	key    string
	id     string
	what   string
	secret bool
}

var (
	t3QuotaSection = t3Section{key: "usageLimitSources", id: t3CodeSourceID, what: "quota source", secret: true}
	t3MCPSection   = t3Section{key: "mcpServers", id: agenttools.Server, what: "MCP server"}
)

func readT3CodeSettings(path string, sec t3Section) (t3CodeSettings, error) {
	b, err := private.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return t3CodeSettings{}, nil
	}
	if err != nil {
		return t3CodeSettings{}, err
	}
	st := t3CodeSettings{raw: b, exists: true}
	if len(bytes.TrimSpace(b)) == 0 {
		return st, nil
	}
	if st.members, err = jsonMembers(b); err != nil {
		return t3CodeSettings{}, fmt.Errorf("%s is not a JSON object pluxy can change (%v): add the %s in %s's settings instead", path, err, sec.what, t3CodeName)
	}
	return st, nil
}

func (sec t3Section) entries(path string, ms []jsonMember) ([]jsonMember, error) {
	raw, ok := lastMember(ms, sec.key)
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return nil, nil
	}
	srcs, err := jsonMembers(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %s is not a JSON object: %v", path, sec.key, err)
	}
	return srcs, nil
}

func readT3CodeEntry(path string, sec t3Section) (json.RawMessage, bool, error) {
	st, err := readT3CodeSettings(path, sec)
	if err != nil {
		return nil, false, err
	}
	entries, err := sec.entries(path, st.members)
	if err != nil {
		return nil, false, err
	}
	raw, ok := lastMember(entries, sec.id)
	return raw, ok, nil
}

func readT3CodeSource(path string) (*t3CodeSource, error) {
	raw, ok, err := readT3CodeEntry(path, t3QuotaSection)
	if err != nil || !ok {
		return nil, err
	}
	s, _ := decodeT3CodeSource(raw)
	return s, nil
}

type sourceEdit func(old json.RawMessage, had bool) (next json.RawMessage, write bool, err error)

var beforeT3CodeRename = func() {}

func t3CodeTarget(path string) (string, error) {
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	target := filepath.Join(dir, filepath.Base(path))
	if fi, err := os.Lstat(target); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return filepath.EvalSymlinks(target)
	}
	return target, nil
}

func editT3CodeSource(path string, edit sourceEdit) (string, error) {
	return editT3CodeEntry(path, t3QuotaSection, edit)
}

func editT3CodeEntry(path string, sec t3Section, edit sourceEdit) (string, error) {
	target, err := t3CodeTarget(path)
	if err != nil {
		return "", err
	}
	change, err := editT3CodeEntryOnce(target, sec, edit)
	if errors.Is(err, errFileChanged) {
		change, err = editT3CodeEntryOnce(target, sec, edit)
	}
	return change, err
}

func editT3CodeEntryOnce(target string, sec t3Section, edit sourceEdit) (string, error) {
	st, err := readT3CodeSettings(target, sec)
	if err != nil {
		return "", err
	}
	srcs, err := sec.entries(target, st.members)
	if err != nil {
		return "", err
	}
	old, had := lastMember(srcs, sec.id)
	next, write, err := edit(old, had)
	if err != nil || !write {
		return management.ClientFileUnchanged, err
	}
	srcs = withMember(srcs, sec.id, next)
	var obj json.RawMessage
	if len(srcs) > 0 {
		if obj, err = encodeObject(srcs); err != nil {
			return "", err
		}
	}
	compact, err := encodeObject(withMember(st.members, sec.key, obj))
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return "", err
	}
	out.WriteByte('\n')
	dir, name := filepath.Split(target)
	dir = filepath.Clean(dir)
	opts := private.WriteOptions{BeforePlace: func() error {
		beforeT3CodeRename()
		now, err := private.ReadFile(target)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if (err == nil) != st.exists || !bytes.Equal(now, st.raw) {
			return errFileChanged
		}
		return nil
	}}
	if st.exists && (next == nil || !sec.secret) {
		fi, err := os.Stat(target)
		if err != nil {
			return "", err
		}
		opts.Mode, opts.AccessFrom = fi.Mode().Perm(), target
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := private.Write(root, dir, "."+name+".", name, out.Bytes(), opts); err != nil {
		return "", err
	}
	switch {
	case next == nil:
		return management.ClientFileRemoved, nil
	case !st.exists:
		return management.ClientFileCreated, nil
	}
	return management.ClientFileChanged, nil
}
