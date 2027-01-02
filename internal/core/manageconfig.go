package core

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/proxyurl"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

var errWriteConfig = errors.New("writing the config file")

type editError struct {
	status int
	code   string
	msg    string
}

func (e *editError) Error() string { return e.msg }

func (c *Core) WriteConfig(why string, edit func(cur []byte) ([]byte, error)) error {
	return c.writeConfig("", nil, why, edit)
}

type preparedCheck func(prev, next *server.Config) error

func (c *Core) writeConfigFor(r *http.Request, why string, edit func(cur []byte) ([]byte, error), verify ...preparedCheck) error {
	return c.writeConfig(clientOf(r), c.ifMatchCheck(r), why, edit, verify...)
}

func (c *Core) writeConfig(who string, check versionCheck, why string, edit func(cur []byte) ([]byte, error), verify ...preparedCheck) error {
	_, err := c.writeConfigSnapshot(who, why, func(cur []byte) ([]byte, error) {
		if check != nil {
			if err := check(cur); err != nil {
				return nil, err
			}
		}
		return edit(cur)
	}, verify...)
	return err
}

func (c *Core) writeConfigSnapshot(who, why string, edit func(cur []byte) ([]byte, error), verify ...preparedCheck) (*server.Config, error) {
	c.reloading.Lock()
	defer c.reloading.Unlock()
	if err := c.editConfig(who, why, edit, verify); err != nil {
		return nil, err
	}
	return c.Config(), nil
}

func writeConfigIfUnchanged(path string, before, after []byte) error {
	unchanged := func() bool {
		now, err := private.ReadFile(path)
		return err == nil && bytes.Equal(now, before)
	}
	if !unchanged() {
		return errFileChanged
	}
	return writeFileAtomicIf(path, after, unchanged)
}

var beforeConfigRename = func() {}

var errFileChanged = errors.New("the file changed while it was being written")

func writeFileAtomicIf(path string, b []byte, unchanged func() bool) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	fi, err := os.Stat(target)
	if err != nil {
		return err
	}
	dir, name := filepath.Split(target)
	dir = filepath.Clean(dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return private.Write(root, dir, "."+name+".", name, b, private.WriteOptions{
		Mode:       fi.Mode().Perm(),
		AccessFrom: target,
		BeforePlace: func() error {
			beforeConfigRename()
			if unchanged != nil && !unchanged() {
				return errFileChanged
			}
			return nil
		},
	})
}

func (c *Core) isYAML() bool { return server.IsYAML(c.opts.ConfigPath) }

func fileHash(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

type configView = management.Config

func (c *Core) configView() (configView, error) {
	b, err := private.ReadFile(c.opts.ConfigPath)
	if err != nil {
		return configView{}, err
	}
	red, err := c.redactor.Redact(b, c.isYAML())
	if err != nil {
		return configView{}, err
	}
	v := configView{Format: "json", Hash: fileHash(b), Content: string(red)}
	if c.isYAML() {
		v.Format = "yaml"
	}
	return v, nil
}

func (c *Core) scrub(msg string, docs ...[]byte) string {
	var secrets []string
	if b, err := private.ReadFile(c.opts.ConfigPath); err == nil {
		docs = append(docs, b)
	}
	for _, b := range docs {
		if d, err := configdoc.Parse(b, c.isYAML()); err == nil {
			secrets = append(secrets, d.TextSecrets()...)
		}
	}
	if cur := c.cur.Load(); cur != nil {
		secrets = append(secrets, cur.Config.ClientKeys...)
		secrets = append(secrets, cur.Config.QuotaKeys...)
		secrets = append(secrets, cur.Config.AgentKeys...)
		if !server.IsKeyHash(cur.Config.ManagementKey) {
			secrets = append(secrets, cur.Config.ManagementKey)
		}
	}
	if c.localKey != "" {
		secrets = append(secrets, c.localKey)
	}
	return c.redactor.Scrub(msg, secrets)
}

func ScrubConfigError(path string, err error) error {
	c := &Core{opts: Options{ConfigPath: path}, redactor: configdoc.NewRedactor()}
	return c.scrubbed(err)
}

func (c *Core) scrubbed(err error, docs ...[]byte) error {
	msg := c.scrub(err.Error(), docs...)
	if msg == err.Error() {
		return err
	}
	return &scrubbedError{msg, err}
}

type scrubbedError struct {
	msg string
	err error
}

func (e *scrubbedError) Error() string { return e.msg }
func (e *scrubbedError) Unwrap() error { return e.err }

func (c *Core) writeChangeError(w http.ResponseWriter, err error, docs ...[]byte) {
	var ee *editError
	switch {
	case errors.As(err, &ee):
		respond.Error(w, ee.status, ee.code, c.scrub(ee.msg, docs...))
	case errors.Is(err, errWriteConfig):
		respond.Error(w, http.StatusInternalServerError, "internal", c.scrub(err.Error(), docs...))
	default:
		respond.Error(w, http.StatusUnprocessableEntity, "refused", c.scrub(err.Error(), docs...))
	}
}

func (c *Core) edit(change func(d *configdoc.Doc) error) func([]byte) ([]byte, error) {
	return func(cur []byte) ([]byte, error) {
		d, err := configdoc.Parse(cur, c.isYAML())
		if err != nil {
			return nil, err
		}
		if err := change(d); err != nil {
			return nil, err
		}
		return d.Bytes()
	}
}

const stagedKeyFor = 10 * time.Minute

type stagedKey struct {
	mu      sync.Mutex
	value   string
	expires time.Time

	waiting, checked func()
}

func (s *stagedKey) lock() {
	if s.waiting == nil {
		s.mu.Lock()
		return
	}
	if !s.mu.TryLock() {
		s.waiting()
		s.mu.Lock()
	}
}

func (s *stagedKey) set(value string, expires time.Time) {
	s.value, s.expires = value, expires
}

func (s *stagedKey) holds(value string, now time.Time) bool {
	return s.value != "" && now.Before(s.expires) && sameSecret(value, s.value)
}

func (s *stagedKey) drop(value string) {
	if sameSecret(value, s.value) {
		s.value, s.expires = "", time.Time{}
	}
}

func sameSecret(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

var errKeyInUse = errors.New("the management key is already in use")

func newKey() string { return rand.Text() }

type clientKeyView = management.ClientKey

func (c *Core) keyView(k string) clientKeyView {
	id := c.keyID(k)
	return withLimit(clientKeyView{AllowPause: c.Config().AgentPause[id], ID: id, Masked: maskKey(k), Label: c.Config().ClientKeyLabels[id]}, c.Config().ClientKeyLimits[id], c.toolsOfKey(id))
}

func (c *Core) checkKeyLabel(w http.ResponseWriter, sent string) (string, bool) {
	label, err := server.CheckLabel(sent)
	if err == nil && c.Config().LabelIsKey(label) {
		err = server.ErrLabelIsKey
	}
	if err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return "", false
	}
	return label, true
}

func maskKey(k string) string {
	r := []rune(k)
	if len(r) < 8 {
		return strings.Repeat("*", 10)
	}
	return string(r[:2]) + strings.Repeat("*", 6) + string(r[len(r)-2:])
}

type settingsView struct {
	management.Settings
	Hash string `json:"hash,omitempty"`
}

func settings(cfg *server.Config) settingsView {
	r := cfg.Routing
	v := management.RoutingSettings{
		Strategy:                 cmp.Or(r.Strategy, route.DefaultStrategy),
		SessionAffinity:          management.SessionAffinitySettings{Enabled: r.AffinityOn(), TTLMS: r.AffinityTTL().Milliseconds()},
		ForceModelPrefix:         r.ForceModelPrefix,
		MaxAttempts:              r.MaxAttempts,
		MaxAccounts:              r.MaxAccounts,
		MaxWaitMS:                r.MaxWaitMS,
		RequestRetry:             r.RequestRetry,
		DisableCooling:           r.DisableCooling,
		TransientErrorCooldownMS: r.TransientErrorCooldownMS,
		QuotaResponseMode:        cmp.Or(r.QuotaResponseMode, route.QuotaUsageLimit),
		Timeouts:                 r.Timeouts,
		NonstreamKeepaliveMS:     r.NonstreamKeepalive().Milliseconds(),
		PauseProviderAfter:       r.PauseAfter(),
		MaxProviderAttempts:      r.ProviderAttempts(),
		QuotaRefreshMS:           r.QuotaRefresh().Milliseconds(),
		Explain:                  r.ExplainOn(),
	}
	if v.TransientErrorCooldownMS < 0 {
		v.TransientErrorCooldownMS = -1
	}
	prices := maps.Clone(cfg.Models.Prices)
	if prices == nil {
		prices = map[string]usage.Rates{}
	}
	modelNames := map[string]management.ModelNameRules{}
	for id, x := range homeOwnedOf(cfg).Extensions {
		modelNames[id] = management.ModelNameRules{
			ModelAlias:     slices.Clone(x.ModelAlias),
			ExcludedModels: slices.Clone(x.ExcludedModels),
		}
	}
	return settingsView{
		Settings: management.Settings{
			Routing: v,
			Logs: management.LogSettings{ToFile: cfg.Logs.ToFile, MaxTotalSizeMB: cfg.Logs.MaxTotalSizeMB,
				RequestLog: cfg.Logs.RequestLog, ErrorLogsMaxFiles: cfg.Logs.ErrorLogs()},
			Usage: management.UsageSettings{Enabled: cfg.Usage.On(), MaxEvents: cmp.Or(cfg.Usage.MaxEvents, usage.DefaultMaxEvents),
				MaxAgeMS: cmp.Or(cfg.Usage.MaxAgeMS, usage.DefaultMaxAge.Milliseconds()), KeepDays: cfg.Usage.KeepDaysValue()},
			Models:                management.ModelsSettings{CatalogueRefresh: cfg.Models.CatalogueRefreshOn(), Prices: prices},
			Packages:              management.PackagesSettings{UpdateCheck: cfg.Packages.UpdateCheck, AutoUpdate: cfg.Packages.AutoUpdate},
			Update:                management.UpdateSettings{Check: cfg.Update.CheckOn()},
			DropPolicy:            cmp.Or(cfg.DropPolicy, llm.DropReport),
			TokenCountEstimate:    cfg.TokenCountEstimateOn(),
			ProxyURL:              proxyurl.Redact(cfg.ProxyURL),
			TrustedProxies:        orEmpty(cfg.TrustedProxies),
			CORS:                  management.CORSSettings{AllowedOrigins: orEmpty(cfg.CORS.AllowedOrigins)},
			Tools:                 management.ToolsSettings{Env: toolsEnv(cfg.Tools.Env)},
			Extensions:            modelNames,
			Payload:               cfg.Payload,
			ManagementAllowRemote: cfg.ManagementAllowRemote,
			Listen:                cfg.Listen,
			TLS:                   tlsView(cfg.TLS),
		},
	}
}

func settingsSchema() management.SettingsSchema {
	out := management.SettingsSchema{Settings: make([]management.Setting, 0, len(configdoc.Settings))}
	for _, s := range configdoc.Settings {
		def, _ := json.Marshal(s.Default)
		out.Settings = append(out.Settings, management.Setting{
			Name: s.Name, Type: string(s.Kind), Unit: s.Unit, Values: s.Values, Min: s.Min, Max: s.Max,
			Default: def, Restart: s.Restart, About: s.About, YAML: s.YAMLName(),
		})
	}
	return out
}

func tlsView(t server.TLSFiles) management.TLSSettings {
	return management.TLSSettings{Enable: t.Enable, Cert: t.Cert, Key: t.Key}
}

func pendingListen(snap *snapshot, running string) string {
	file := snap.fileListen
	if file == "" || file == running || sameAddress(file, running) {
		return ""
	}
	if portOf(file) == "0" && file == snap.Config.Listen {
		return ""
	}
	return file
}

func (c *Core) settingsFor(r *http.Request) settingsView {
	snap := c.cur.Load()
	v := settings(snap.Config)
	v.Hash = snap.hash
	v.FromThisComputer = server.FromThisMachine(r)
	v.Listen, _ = c.setupCoreTarget()
	v.CanRestart = c.canRestart.Load()
	v.StaleClients = c.staleClients()
	if snap.fileTLS != snap.Config.TLS {
		t := tlsView(snap.fileTLS)
		v.TLSAfterRestart = &t
	}
	v.ListenAfterRestart = pendingListen(snap, v.Listen)
	return v
}

func (c *Core) staleSettings(base, onDisk string) error {
	return c.stale(http.StatusConflict, []string{base}, onDisk, "the config file changed since these settings were read; read them again")
}

func (c *Core) stale(status int, sent []string, onDisk, changed string) error {
	if snap := c.cur.Load(); snap == nil || !slices.Contains(sent, snap.hash) {
		return &editError{status, "conflict", changed}
	}
	return c.unloaded(status, onDisk, "read it again in a moment")
}

func (c *Core) unloaded(status int, onDisk, then string) error {
	c.mu.Lock()
	desired := c.desired
	c.mu.Unlock()
	if desired.Hash == onDisk && desired.Error != "" {
		return &editError{status, "conflict", "the config file has a change pluxy could not load, so nothing is saved until it is fixed: " + desired.Error}
	}
	return &editError{status, "conflict", "the config file has a change pluxy has not loaded yet; " + then}
}

func ifMatch(h http.Header) ([]string, bool) {
	values := h.Values("If-Match")
	var tags []string
	for _, v := range values {
		for t := range strings.SplitSeq(v, ",") {
			t = strings.TrimSpace(t)
			switch {
			case t == "*":
				return nil, false
			case t != "" && !strings.HasPrefix(t, "W/"):
				tags = append(tags, strings.Trim(t, `"`))
			}
		}
	}
	return tags, len(values) > 0
}

func etag(hash string) string { return `"` + hash + `"` }

func (c *Core) setLoadedETag(w http.ResponseWriter) {
	if snap := c.cur.Load(); snap != nil && snap.hash != "" {
		w.Header().Set("ETag", etag(snap.hash))
	}
}

type versionCheck func(cur []byte) error

func (c *Core) ifMatchCheck(r *http.Request) versionCheck {
	tags, ok := ifMatch(r.Header)
	if !ok {
		return nil
	}
	return func(cur []byte) error {
		if onDisk := fileHash(cur); !slices.Contains(tags, onDisk) {
			return c.stale(http.StatusPreconditionFailed, tags, onDisk, "the config file changed since it was read (If-Match names another version); read it again")
		}
		return nil
	}
}

func (c *Core) checkOnDisk(check versionCheck) error {
	if check == nil {
		return nil
	}
	cur, err := private.ReadFile(c.opts.ConfigPath)
	if err != nil {
		return &editError{http.StatusInternalServerError, "internal", "reading the config file: " + err.Error()}
	}
	return check(cur)
}

func docTLS(d *configdoc.Doc) server.TLSFiles {
	n := d.Get("tls")
	if d.YAML {
		if s := d.Get("server", "tls"); s != nil {
			n = s
		}
	}
	if n == nil {
		return server.TLSFiles{}
	}
	var t server.TLSFiles
	_ = n.Decode(&t)
	return t
}

func checkListenAddress(listen string) error {
	host, _, err := configdoc.CheckListen(listen)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return fmt.Errorf("%w: this computer cannot serve on the address %q, so pluxy could not start on %q; use an address this computer has, or 0.0.0.0 for all of them", configdoc.ErrInvalid, host, listen)
	}
	return ln.Close()
}

func (c *Core) handleConfig(m *server.Management) {
	m.Handle("GET /config", func(w http.ResponseWriter, r *http.Request) {
		v, err := c.configView()
		switch {
		case errors.Is(err, configdoc.ErrInvalid):
			respond.Error(w, http.StatusUnprocessableEntity, "invalid_config", "the config file does not parse, so it cannot be shown with its secrets hidden: "+err.Error())
		case err != nil:
			respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
		default:
			w.Header().Set("ETag", etag(v.Hash))
			respond.JSON(w, http.StatusOK, v)
		}
	})

	m.Handle("POST /config/validate", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Content *string `json:"content"`
		}
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		if req.Content == nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "send the document as content")
			return
		}
		cur, _ := private.ReadFile(c.opts.ConfigPath)
		b, err := c.redactor.Restore([]byte(*req.Content), cur, c.isYAML())
		if errors.Is(err, configdoc.ErrStale) {
			respond.Error(w, http.StatusConflict, "conflict", err.Error())
			return
		}
		var cfg *server.Config
		if err == nil {
			if cfg, err = server.ParseConfig(b, c.opts.ConfigPath); err == nil {
				cfg.NoteClientKeysMatchingHashedManagementKey()
				keepPages(cfg, c.cur.Load())
				err = c.fixed(cfg, c.cur.Load())
			}
		}
		if err != nil {
			respond.JSON(w, http.StatusOK, map[string]any{"valid": false, "error": c.scrub(err.Error(), cur, b)})
			return
		}
		notices := []string{}
		for _, n := range cfg.Notices {
			notices = append(notices, c.scrub(n, cur, b))
		}
		if now, _ := c.setupCoreTarget(); cfg.Listen != c.Config().Listen && cfg.Listen != now {
			notices = append(notices, fmt.Sprintf("listen %q is used the next time pluxy starts; until then it keeps serving on %q", cfg.Listen, now))
		}
		if tlsChanged(cfg.TLS, c.Config().TLS) {
			notices = append(notices, "tls is used the next time pluxy starts; until then it keeps serving with the running tls")
		}
		respond.JSON(w, http.StatusOK, map[string]any{"valid": true, "notices": notices})
	})

	m.Handle("PUT /config", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Content  *string `json:"content"`
			BaseHash string  `json:"base_hash"`
		}
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		if req.Content == nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "send the document as content")
			return
		}
		var current, written []byte
		var newKey *hashedKey
		err := c.writeConfigFor(r, "edited the config file", func(cur []byte) ([]byte, error) {
			current = cur
			if req.BaseHash != "" && req.BaseHash != fileHash(cur) {
				return nil, &editError{http.StatusConflict, "conflict", "the config file changed since it was read; read it again"}
			}
			b, err := c.redactor.Restore([]byte(*req.Content), cur, c.isYAML())
			if errors.Is(err, configdoc.ErrStale) {
				return nil, &editError{http.StatusConflict, "conflict", err.Error()}
			}
			written = b
			if err != nil {
				return b, err
			}
			if err := c.refuseHomeOwnedEdit(cur, b); err != nil {
				return nil, err
			}
			b, newKey = c.withKeyHashed(b)
			return b, nil
		})
		if err != nil {
			c.writeChangeError(w, err, current, written)
			return
		}
		if newKey != nil {
			c.keys.Remember(newKey.hash, newKey.key)
		}
		v, err := c.configView()
		if err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		w.Header().Set("ETag", etag(v.Hash))
		respond.JSON(w, http.StatusOK, v)
	})

	m.Handle("GET /client-keys", func(w http.ResponseWriter, r *http.Request) {
		keys := []clientKeyView{}
		own := c.Config().ClientKeys
		for _, k := range own {
			keys = append(keys, c.keyView(k))
		}
		keys = append(keys, homeKeyViews(c.homeKeys().Client, own)...)
		c.setLoadedETag(w)
		respond.JSON(w, http.StatusOK, management.ClientKeysReply{Keys: keys})
	})

	m.Handle("POST /client-keys", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Label string `json:"label"`
			keyLimitRequest
		}
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		label, ok := c.checkKeyLabel(w, req.Label)
		if !ok {
			return
		}
		limit, err := c.changedLimit(server.KeyLimit{}, req.keyLimitRequest)
		if err == nil && limit.EndsAt != nil && !time.Now().Before(*limit.EndsAt) {
			err = errors.New("ends_at is in the past, so the key would never work")
		}
		if err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		key := "sk-" + newKey()
		err = c.writeConfigFor(r, "added a client key", c.edit(func(d *configdoc.Doc) error {
			if err := d.AddClientKey(key); err != nil {
				return err
			}
			if err := c.limitKey(d, key, limit); err != nil {
				return err
			}
			if label == "" {
				return nil
			}
			return d.SetClientKeyLabel(c.keyID(key), label)
		}))
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusCreated, management.NewClientKeyReply{Key: c.keyView(key), Value: key})
	})

	m.Handle("POST /client-keys/{id}/reveal", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		keys := c.Config().ClientKeys
		i := slices.IndexFunc(keys, func(k string) bool { return c.keyID(k) == id })
		if i < 0 && c.refuseHomeKey(w, c.homeKeys().Client, keys, id, "client key") {
			return
		}
		if i < 0 {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no client key %q", id))
			return
		}
		log.Printf("management: client key %s shown to %s", id, server.ClientIP(r))
		respond.JSON(w, http.StatusOK, management.NewClientKeyReply{Key: c.keyView(keys[i]), Value: keys[i]})
	})

	m.Handle("PATCH /client-keys/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if c.refuseHomeKey(w, c.homeKeys().Client, c.Config().ClientKeys, id, "client key") {
			return
		}
		var req struct {
			Label json.RawMessage `json:"label"`
			keyLimitRequest
		}
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		var sent *string
		if req.Label == nil && !req.sent() || req.Label != nil && json.Unmarshal(req.Label, &sent) != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "send label as a string, or null for none; ends_at; or accounts")
			return
		}
		limit, err := c.changedLimit(c.Config().ClientKeyLimits[id], req.keyLimitRequest)
		if err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		what := "changed what a client key may use"
		if !req.sent() {
			what = "renamed a client key"
		}
		label := ""
		if sent != nil {
			var ok bool
			if label, ok = c.checkKeyLabel(w, *sent); !ok {
				return
			}
		}
		var key string
		err = c.writeConfigFor(r, what, c.edit(func(d *configdoc.Doc) error {
			keys, err := d.ClientKeys()
			if err != nil {
				return err
			}
			i := slices.IndexFunc(keys, func(k string) bool { return c.keyID(k) == id })
			if i < 0 {
				return &editError{http.StatusNotFound, "not_found", fmt.Sprintf("no client key %q", id)}
			}
			key = keys[i]
			if req.sent() {
				if err := c.limitKey(d, key, limit); err != nil {
					return err
				}
			}
			if req.Label == nil {
				return nil
			}
			return d.SetClientKeyLabel(id, label)
		}))
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, c.keyView(key))
	})

	m.Handle("DELETE /client-keys/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if c.refuseHomeKey(w, c.homeKeys().Client, c.Config().ClientKeys, id, "client key") {
			return
		}
		if c.refuseSharedKeyRemoval(w, c.homeKeys().Client, c.Config().ClientKeys, id) {
			return
		}
		err := c.writeConfigFor(r, "removed a client key", c.edit(func(d *configdoc.Doc) error {
			found, gone := false, ""
			left, err := d.RemoveClientKeys(func(k string) bool {
				drop := c.keyID(k) == id
				if drop {
					gone = k
				}
				found = found || drop
				return drop
			})
			switch {
			case err != nil:
				return err
			case !found:
				return &editError{http.StatusNotFound, "not_found", fmt.Sprintf("no client key %q", id)}
			case left == 0:
				return &editError{http.StatusConflict, "conflict", "this is the last client key, and without one anyone who reaches core can use it; add another key first"}
			}
			d.ForgetClientKey(id)
			return d.RemoveClientKeyLimitsOf(server.KeyDigest(gone))
		}))
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	c.handleQuotaKeys(m)
	c.handleAgentKeys(m)

	m.Handle("POST /management-key/rotate", func(w http.ResponseWriter, r *http.Request) {
		key := newKey()
		hash, err := hashKey(key)
		if err == nil {
			err = c.writeConfigFor(r, "made a new management key", c.edit(func(d *configdoc.Doc) error { return d.SetManagementKey(hash) }))
		}
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		c.keys.Remember(hash, key)
		respond.JSON(w, http.StatusOK, map[string]any{"value": key})
	})

	m.Handle("POST /management-key/rotate/stage", func(w http.ResponseWriter, r *http.Request) {
		key := newKey()
		c.staged.lock()
		c.staged.set(key, c.keyNow().Add(stagedKeyFor))
		c.staged.mu.Unlock()
		config, err := filepath.Abs(c.opts.ConfigPath)
		if err != nil {
			config = c.opts.ConfigPath
		}
		respond.JSON(w, http.StatusOK, map[string]any{"value": key, "config": config})
	})

	m.Handle("POST /management-key/rotate/commit", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Value string `json:"value"`
		}
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		var hash string
		err := func() error {
			c.staged.lock()
			defer c.staged.mu.Unlock()
			err := c.writeConfigFor(r, "changed the management key", func(cur []byte) ([]byte, error) {
				switch {
				case c.keys.Matches(c.Config().ManagementKey, req.Value):
					return nil, errKeyInUse
				case !c.staged.holds(req.Value, c.keyNow()):
					return nil, &editError{http.StatusConflict, "conflict", "this is not the staged management key: none was staged, a later stage replaced it, it is more than 10 minutes old, or pluxy restarted since. Nothing changed"}
				}
				if c.staged.checked != nil {
					c.staged.checked()
				}
				var err error
				if hash, err = hashKey(req.Value); err != nil {
					return nil, err
				}
				return c.edit(func(d *configdoc.Doc) error { return d.SetManagementKey(hash) })(cur)
			})
			if err == nil {
				c.staged.drop(req.Value)
				c.keys.Remember(hash, req.Value)
			}
			return err
		}()
		if err != nil && !errors.Is(err, errKeyInUse) {
			c.writeChangeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	m.Handle("GET /settings/schema", func(w http.ResponseWriter, r *http.Request) {
		schema := settingsSchema()
		if home := c.managedOnHome(); home != "" {
			for i, s := range schema.Settings {
				if homeOwnedSetting(s.Name) {
					schema.Settings[i].Home = home
				}
			}
		}
		respond.JSON(w, http.StatusOK, schema)
	})

	m.Handle("GET /settings", func(w http.ResponseWriter, r *http.Request) {
		v := c.settingsFor(r)
		w.Header().Set("ETag", etag(v.Hash))
		respond.JSON(w, http.StatusOK, v)
	})

	m.Handle("PATCH /settings", func(w http.ResponseWriter, r *http.Request) {
		b, ok := respond.Body(w, r, respond.MaxBody)
		if !ok {
			return
		}
		if moved, found := movedIn(b); found {
			respond.Error(w, http.StatusBadRequest, "invalid_request", moved.refusal())
			return
		}
		var req struct {
			BaseHash string `json:"base_hash"`
		}
		var top map[string]json.RawMessage
		if json.Unmarshal(b, &top) == nil && top != nil {
			if raw, ok := top["base_hash"]; ok {
				if json.Unmarshal(raw, &req.BaseHash) != nil {
					respond.Error(w, http.StatusBadRequest, "invalid_request", "base_hash takes the hash GET /settings shows")
					return
				}
				delete(top, "base_hash")
				b, _ = json.Marshal(top)
			}
		}
		changes, err := configdoc.ParseSettings(b)
		if err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", strings.TrimPrefix(err.Error(), configdoc.ErrInvalid.Error()+": "))
			return
		}
		for _, ch := range changes {
			if ch.Setting != nil && homeOwnedSetting(ch.Setting.Name) && c.refuseHomeOwned(w, ch.Name()) {
				return
			}
		}
		want := ""
		for i, ch := range changes {
			switch ch.Setting.Name {
			case "proxy_url":
				var sent string
				if cur := c.Config().ProxyURL; ch.Value != nil && json.Unmarshal(ch.Value, &sent) == nil && len(proxyurl.Password(cur)) > 0 && strings.TrimSpace(sent) == proxyurl.Redact(cur) {
					changes[i].Setting = nil
				}
			case "listen":
				var sent string
				if ch.Value != nil && json.Unmarshal(ch.Value, &sent) == nil {
					want = strings.TrimSpace(sent)
					if want != c.Config().Listen {
						if err := checkListenAddress(sent); err != nil {
							respond.Error(w, http.StatusBadRequest, "invalid_request", strings.TrimPrefix(err.Error(), configdoc.ErrInvalid.Error()+": "))
							return
						}
					}
				}
			case "routing.strategy":
				var sent string
				if ch.Value != nil && json.Unmarshal(ch.Value, &sent) == nil {
					if name := strings.TrimSpace(sent); route.ExtensionStrategy(name) && !c.offersStrategy(name) {
						respond.Error(w, http.StatusBadRequest, "invalid_request",
							fmt.Sprintf("routing.strategy %q: no package that is turned on offers this strategy (pluxy strategy list shows those that do)", name))
						return
					}
				}
			}
		}
		changes = slices.DeleteFunc(changes, func(ch configdoc.Change) bool { return ch.Setting == nil })
		var move *listenMove
		if want != "" {
			c.switchMu.Lock()
			defer c.switchMu.Unlock()
			if move, err = c.prepareListen(want); err != nil {
				c.writeChangeError(w, err)
				return
			}
		}
		tlsChange := slices.ContainsFunc(changes, func(ch configdoc.Change) bool { return strings.HasPrefix(ch.Setting.Name, "tls.") })
		err = c.writeConfigFor(r, settingsWhy(changes), func(cur []byte) ([]byte, error) {
			if req.BaseHash != "" && req.BaseHash != fileHash(cur) {
				return nil, c.staleSettings(req.BaseHash, fileHash(cur))
			}
			d, err := configdoc.Parse(cur, c.isYAML())
			if err != nil {
				return nil, err
			}
			active := c.cur.Load()
			resolved := slices.Clone(changes)
			for i, ch := range changes {
				switch ch.Setting.Name {
				case "extensions.<id>.model_alias", "extensions.<id>.excluded_models":
					if ch.Path[1] != active.Config.Extension.ID {
						continue
					}
					if hash := fileHash(cur); hash != active.hash {
						return nil, c.staleSettings(active.hash, hash)
					}
					resolved[i].Path = []string{"extension", ch.Path[2]}
				}
			}
			if err := d.ApplySettings(resolved); err != nil {
				if errors.Is(err, configdoc.ErrYAMLConflict) {
					return nil, &editError{http.StatusConflict, "conflict", strings.TrimPrefix(err.Error(), configdoc.ErrYAMLConflict.Error()+": ")}
				}
				return nil, &editError{http.StatusBadRequest, "invalid_request", strings.TrimPrefix(err.Error(), configdoc.ErrInvalid.Error()+": ")}
			}
			out, err := d.Bytes()
			if err != nil {
				return nil, err
			}
			if tlsChange {
				if cfg, err := server.ParseConfig(out, c.opts.ConfigPath); err == nil {
					if err := cfg.TLS.Check(); err != nil {
						return nil, &editError{http.StatusBadRequest, "invalid_request", err.Error()}
					}
				} else if t := docTLS(d); t.Enable && (strings.TrimSpace(t.Cert) == "" || strings.TrimSpace(t.Key) == "") {
					if err := t.Check(); err != nil {
						return nil, &editError{http.StatusBadRequest, "invalid_request", err.Error()}
					}
				}
			}
			return out, nil
		}, checkModelRuleTargets(changes))
		if err != nil {
			c.abandonListen(move)
			c.writeChangeError(w, err)
			return
		}
		c.finishListen(move)
		v := c.settingsFor(r)
		w.Header().Set("ETag", etag(v.Hash))
		respond.JSON(w, http.StatusOK, v)
	})
}

func checkModelRuleTargets(changes []configdoc.Change) preparedCheck {
	return func(prev, next *server.Config) error {
		if prev.Extension.ID == next.Extension.ID {
			return nil
		}
		for _, ch := range changes {
			if ch.Path[0] == "extensions" && (ch.Path[1] == prev.Extension.ID || ch.Path[1] == next.Extension.ID) {
				return &editError{http.StatusConflict, "conflict", "the extension manifest changed while editing model rules. Reload the config and try again"}
			}
		}
		return nil
	}
}

func toolsEnv(env map[string]string) map[string]string {
	if env == nil {
		return map[string]string{}
	}
	return maps.Clone(env)
}
