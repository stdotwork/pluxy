package core

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	toolRecordFormat = 1
	toolRecordsDir   = "tools"
	toolDataDir      = "tool-data"
)

var clientPackages = map[string]string{
	"claude-code": "pluxy/claude-code",
	"codex":       "pluxy/codex-setup",
}

type toolRecord struct {
	Format int       `json:"format"`
	Tool   string    `json:"tool"`
	At     time.Time `json:"at"`
	KeyID  string    `json:"key_id,omitempty"`
}

func connectable(tool string) bool {
	_, ok := clientPackages[tool]
	return ok
}

func (m *setupManager) toolsDir() private.Dir {
	return private.Dir{Path: filepath.Join(filepath.Dir(m.statePath), toolRecordsDir)}
}

func (m *setupManager) record(tool string) (*toolRecord, error) {
	b, err := os.ReadFile(filepath.Join(m.toolsDir().Path, tool+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r toolRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("reading what pluxy kept of connecting %s: %v", tool, err)
	}
	if r.Format > toolRecordFormat || r.Tool != tool {
		return nil, fmt.Errorf("what pluxy kept of connecting %s has format %d; this pluxy does not read it", tool, r.Format)
	}
	return &r, nil
}

func (m *setupManager) hasRecord(tool string) bool {
	_, err := os.Lstat(filepath.Join(m.toolsDir().Path, tool+".json"))
	return err == nil
}

func (m *setupManager) saveRecord(tool string, r *toolRecord) error {
	d := m.toolsDir()
	root, err := d.OpenRoot(r != nil)
	if errors.Is(err, fs.ErrNotExist) && r == nil {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	name := tool + ".json"
	if r == nil {
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return private.SyncDir(root)
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return private.Write(root, d.Path, ".tmp-", name, append(b, '\n'), private.WriteOptions{})
}

func (m *setupManager) setRecordAside(tool string) (string, error) {
	d := m.toolsDir()
	root, err := d.OpenRoot(false)
	if err != nil {
		return "", err
	}
	defer root.Close()
	aside := tool + ".earlier.json"
	if err := root.Rename(tool+".json", aside); err != nil {
		return "", err
	}
	return filepath.Join(d.Path, aside), private.SyncDir(root)
}

func (m *setupManager) refreshClient(tool, home, coreURL string) {
	spec, ok := clientSpecByID(tool)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.found.Clients, func(c management.SetupClient) bool { return c.ID == tool })
	if i < 0 {
		return
	}
	m.found.Clients = slices.Clone(m.found.Clients)
	m.found.Clients[i].Config, m.found.Clients[i].State = spec.inspect(home, coreURL)
	if err := m.saveLocked(); err != nil {
		log.Printf("error: setup: saving %s: %v", m.statePath, err)
	}
}

func (m *setupManager) markConnect(clients []management.SetupClient) {
	for i := range clients {
		c := &clients[i]
		c.CanConnect = connectable(c.ID) && c.State != management.ClientStateRefused && c.State != management.ClientStateUnchecked
		c.ConnectedByPluxy = connectable(c.ID) && m.hasRecord(c.ID)
	}
}

type toolFile struct {
	display string
	dir     string
	name    string
	root    *os.Root
	info    fs.FileInfo
	data    []byte
}

func openToolFile(home, display string) (*toolFile, error) {
	if home == "" || !filepath.IsAbs(home) {
		return nil, errors.New("pluxy does not know the home folder of the user it runs as")
	}
	rel, ok := strings.CutPrefix(display, "~/")
	if !ok {
		return nil, fmt.Errorf("%s is not a path in the home folder", display)
	}
	dirRel, name := path.Split(rel)
	folder := "~/" + strings.TrimSuffix(dirRel, "/")
	t := &toolFile{display: display, dir: filepath.Join(home, filepath.FromSlash(dirRel)), name: name}
	fi, err := os.Lstat(t.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, err
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, refuseFile("%s is a link: pluxy reads only a folder that is itself in the home folder", folder)
	case !fi.IsDir():
		return nil, refuseFile("%s is not a folder", folder)
	}
	h, err := os.Open(t.dir)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	hst, err := h.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(fi, hst) {
		return nil, fmt.Errorf("%s changed while pluxy opened it; try again", folder)
	}
	if owned, err := ownedByUser(h); err != nil || !owned {
		return nil, cmpErr(err, refuseFile("%s belongs to another user than the one pluxy runs as", folder))
	}
	root, err := os.OpenRoot(t.dir)
	if err != nil {
		return nil, err
	}
	if rst, err := root.Stat("."); err != nil || !os.SameFile(rst, hst) {
		root.Close()
		return nil, cmpErr(err, fmt.Errorf("%s changed while pluxy opened it; try again", folder))
	}
	t.root = root
	if err := t.read(); err != nil {
		root.Close()
		return nil, err
	}
	return t, nil
}

func cmpErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

func (t *toolFile) read() error {
	t.info, t.data = nil, nil
	fi, err := t.root.Lstat(t.name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return refuseFile("%s is a link: pluxy reads only a file that is itself in the folder", t.display)
	case !fi.Mode().IsRegular():
		return refuseFile("%s is not a file", t.display)
	}
	f, err := t.root.OpenFile(t.name, os.O_RDONLY|readNoWait, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(fi, st) {
		return fmt.Errorf("%s changed while pluxy read it; try again", t.display)
	}
	if owned, err := ownedByUser(f); err != nil || !owned {
		return cmpErr(err, refuseFile("%s belongs to another user than the one pluxy runs as", t.display))
	}
	b, err := bounded.ReadAll(f, maxClientConfig)
	if errors.Is(err, bounded.ErrTooLarge) {
		return refuseFile("%s is larger than %d bytes", t.display, maxClientConfig)
	}
	if err != nil {
		return err
	}
	t.info, t.data = st, b
	return nil
}

func (t *toolFile) close() {
	if t.root != nil {
		t.root.Close()
	}
}

func canonicalTool(tool string) (string, management.SetupClient, error) {
	id, ok := clientSnippetID(tool)
	if !ok || !connectable(id) {
		return "", management.SetupClient{}, &editError{http.StatusNotFound, "not_found",
			fmt.Sprintf("pluxy cannot connect %q itself (it can connect: %s)", tool, strings.Join(connectableTools(), ", "))}
	}
	spec, _ := clientSpecByID(id)
	return id, management.SetupClient{ID: id, Name: spec.name}, nil
}

func connectableTools() []string {
	var out []string
	for _, id := range ClientSnippetTools {
		if connectable(id) {
			out = append(out, id)
		}
	}
	return out
}

func fileError(err error) error {
	var no *errNotOurs
	if errors.As(err, &no) {
		return &editError{http.StatusUnprocessableEntity, "refused", no.why}
	}
	var te *host.AppToolError
	if errors.As(err, &te) {
		switch {
		case te.Unknown:
			return &editError{http.StatusServiceUnavailable, "unavailable", te.Message}
		case te.Code == "cancelled":
			return err
		case te.Code == "incompatible":
			return &editError{http.StatusConflict, "conflict", te.Message}
		case slices.Contains([]string{"invalid_request", "refused", "conflict", "not_found", "permission"}, te.Code):
			return &editError{http.StatusUnprocessableEntity, "refused", te.Message}
		}
		return &editError{http.StatusServiceUnavailable, "unavailable", te.Message}
	}
	return err
}

func knownRefusal(err error) bool {
	var te *host.AppToolError
	return errors.As(err, &te) && !te.Unknown
}

func (c *Core) clientNow(tool, home, coreURL string) management.SetupClient {
	spec, _ := clientSpecByID(tool)
	client := management.SetupClient{ID: tool, Name: spec.name}
	_, _, _, found := c.setup.snapshot()
	if i := slices.IndexFunc(found.Clients, func(x management.SetupClient) bool { return x.ID == tool }); i >= 0 {
		client = found.Clients[i]
	}
	client.Config, client.State = spec.inspect(home, coreURL)
	list := []management.SetupClient{client}
	c.setup.markConnect(list)
	return list[0]
}

func (c *Core) clientTool(ctx context.Context, tool, name, home string) (*host.AppTool, error) {
	pkg := clientPackages[tool]
	in, ok := c.cur.Load().pkgs[pkg]
	if !ok {
		if _, err := c.Install(ctx, InstallRequest{ID: pkg, Registry: server.BundledRegistry, Enable: true}); err != nil {
			return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf(
				"pluxy connects %s with its add-on %s, which is not installed, and it could not be installed from the packages that come with pluxy (%v): install it with pluxy ext install %s", name, pkg, err, pkg)}
		}
		if in, ok = c.cur.Load().pkgs[pkg]; !ok {
			return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf("%s was installed and is gone again; try again", pkg)}
		}
	}
	switch {
	case in.Revoked != "":
		return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf("%s %s was revoked (%s): update it to connect %s", pkg, in.Version, in.Revoked, name)}
	case !in.Enabled:
		return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf("%s is turned off: turn it on to connect %s (pluxy ext enable %s)", pkg, name, pkg)}
	}
	manifest := in.Manifest(c.pkgDir)
	m, err := host.LoadManifest(manifest)
	if err != nil {
		return nil, err
	}
	app, ok := m.AppTool()
	if !ok {
		return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf("%s is not a coding-tool add-on", pkg)}
	}
	program, err := m.AppProgram()
	if err != nil {
		return nil, &editError{http.StatusConflict, "conflict", err.Error()}
	}
	b, err := os.ReadFile(program)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(b)
	if fp, err := host.Fingerprint(manifest); err != nil || fp != in.Fingerprint {
		return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf("%s changed since it was installed: install it again", pkg)}
	}
	pub, pname, _ := strings.Cut(pkg, "/")
	return &host.AppTool{
		ID:            pkg,
		Dir:           in.Dir(c.pkgDir),
		Program:       program,
		ProgramSHA256: hex.EncodeToString(sum[:]),
		SHA256:        in.SHA256,
		App:           *app,
		Home:          home,
		Data:          filepath.Join(filepath.Dir(c.setup.statePath), toolDataDir, pub, pname),
		Log:           log.Writer(),
	}, nil
}

type toolPreview struct {
	Applied      bool            `json:"applied"`
	Targets      []toolTarget    `json:"targets"`
	Edited       []bool          `json:"edited"`
	Settings     json.RawMessage `json:"settings"`
	CreateFolder any             `json:"create_folder"`
}

type toolTarget struct {
	Target string  `json:"target"`
	SHA256 *string `json:"sha256"`
	raw    json.RawMessage
}

func (t *toolTarget) UnmarshalJSON(b []byte) error {
	var v struct {
		Target string  `json:"target"`
		SHA256 *string `json:"sha256"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	t.Target, t.SHA256, t.raw = v.Target, v.SHA256, slices.Clone(b)
	return nil
}

func (t toolTarget) MarshalJSON() ([]byte, error) { return t.raw, nil }

type toolOutcome struct {
	Outcome string   `json:"outcome"`
	Changed []string `json:"changed"`
}

func previewTool(ctx context.Context, tool *host.AppTool, input map[string]any) (toolPreview, error) {
	raw, err := tool.Call(ctx, "preview", input, nil)
	if err != nil {
		return toolPreview{}, err
	}
	var p toolPreview
	if err := json.Unmarshal(raw, &p); err != nil || len(p.Targets) == 0 {
		return toolPreview{}, fmt.Errorf("%s gave a preview pluxy cannot read: %v", tool.ID, cmp.Or[error](err, errors.New("no files")))
	}
	return p, nil
}

func callTool(ctx context.Context, tool *host.AppTool, op string, input map[string]any, secrets map[string]string) (toolOutcome, error) {
	raw, err := tool.Call(ctx, op, input, secrets)
	if err != nil {
		return toolOutcome{}, err
	}
	var o toolOutcome
	if err := json.Unmarshal(raw, &o); err != nil {
		return toolOutcome{}, fmt.Errorf("%s gave a reply to %s pluxy cannot read: %v", tool.ID, op, err)
	}
	return o, nil
}

func homePath(home, p string) string {
	if unc, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
		p = `\\` + unc
	}
	p = strings.TrimPrefix(p, `\\?\`)
	for _, h := range []string{home, evalOr(home)} {
		if rel, err := filepath.Rel(h, p); err == nil && filepath.IsLocal(rel) {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(p)
}

func evalOr(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func (c *Core) connectInput(ctx context.Context, tool *host.AppTool, id, model string, p toolPreview) (map[string]any, string, error) {
	served := c.ServedModels(ctx)
	switch id {
	case "codex":
		models := make([]connectModel, len(served))
		for i, m := range served {
			models[i] = connectModel{ID: m.ID, Upstream: m.Upstream, DisplayName: m.DisplayName, Extension: m.Extension}
		}
		raw, err := tool.Call(ctx, "import", codexImportInput(models), nil)
		if err != nil {
			return nil, "", err
		}
		var found struct {
			Models []json.RawMessage `json:"models"`
		}
		if err := json.Unmarshal(raw, &found); err != nil {
			return nil, "", fmt.Errorf("%s gave models pluxy cannot read: %v", tool.ID, err)
		}
		suggest := func(slugs []string) string { return SuggestClientModel("codex", slugs) }
		input, err := codexConnectInput(p.Settings, found.Models, model, suggest)
		if err != nil {
			return nil, "", err
		}
		if p.CreateFolder != nil {
			input["create_folder"] = p.CreateFolder
		}
		chosen, _ := input["model"].(string)
		return input, chosen, nil
	case "claude-code":
		ids := make([]string, len(served))
		for i, m := range served {
			ids[i] = m.ID
		}
		input, err := claudeCodeConnectInput(p.Settings, p.CreateFolder, ids, model)
		if err != nil {
			return nil, "", err
		}
		startup, _ := input["startup_model"].(string)
		if m, ok := input[startup].(string); ok && slices.Contains(claudeRoles, startup) {
			startup = m
		}
		return input, startup, nil
	}
	return nil, "", fmt.Errorf("pluxy has no connect form for %s", id)
}

func (c *Core) ConnectClient(ctx context.Context, tool, label, model string) (management.ClientConnection, error) {
	id, client, err := canonicalTool(tool)
	if err != nil {
		return management.ClientConnection{}, err
	}
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()

	listen, tlsEnable := c.setupCoreTarget()
	baseURL, err := server.LocalURL(listen, tlsEnable)
	if err != nil {
		return management.ClientConnection{}, &editError{http.StatusInternalServerError, "internal", "core's own address is not known: " + err.Error()}
	}
	home := userHomeDir()
	rec, err := c.setup.record(id)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	prog, err := c.clientTool(ctx, id, client.Name, home)
	if err != nil {
		return management.ClientConnection{}, err
	}
	p, err := previewTool(ctx, prog, map[string]any{"base_url": baseURL})
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	if rec != nil && rec.Format < toolRecordFormat && !p.Applied {
		return management.ClientConnection{}, c.forgetConnect(id, client.Name, true)
	}
	input, model, err := c.connectInput(ctx, prog, id, model, p)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}

	key, keyID, made := "", "", false
	if rec != nil && rec.KeyID != "" {
		if i := slices.IndexFunc(c.Config().ClientKeys, func(k string) bool { return c.keyID(k) == rec.KeyID }); i >= 0 {
			key, keyID = c.Config().ClientKeys[i], rec.KeyID
		}
	}
	if key == "" {
		key = "sk-" + newKey()
		label := cmp.Or(label, client.Name)
		err := c.WriteConfig("management API: client key for "+client.Name, c.edit(func(d *configdoc.Doc) error {
			if err := d.AddClientKey(key); err != nil {
				return err
			}
			return d.SetClientKeyLabel(c.keyID(key), label)
		}))
		if err != nil {
			return management.ClientConnection{}, err
		}
		keyID, made = c.keyID(key), true
	}
	next := &toolRecord{Format: toolRecordFormat, Tool: id, At: time.Now().UTC(), KeyID: keyID}
	undo := func() {
		if made {
			_ = c.setup.saveRecord(id, rec)
			c.removeClientKey(keyID, true)
		}
	}
	if err := c.setup.saveRecord(id, next); err != nil {
		undo()
		return management.ClientConnection{}, err
	}
	input["targets"] = p.Targets
	input["base_url"] = baseURL
	out, err := callTool(ctx, prog, "apply", input, map[string]string{"key": key})
	if err != nil {
		if knownRefusal(err) {
			undo()
			return management.ClientConnection{}, fileError(err)
		}
		var te *host.AppToolError
		if errors.As(err, &te) {
			return management.ClientConnection{}, fileError(err)
		}
		return management.ClientConnection{}, &editError{http.StatusServiceUnavailable, "unavailable",
			err.Error() + "; whether it wrote the files is unknown, so the client key it was given stays"}
	}
	reply := management.ClientConnection{KeyMade: made, Model: model}
	for _, t := range p.Targets {
		change := management.ClientFileUnchanged
		switch {
		case !slices.Contains(out.Changed, t.Target):
		case t.SHA256 == nil:
			change = management.ClientFileCreated
		default:
			change = management.ClientFileChanged
		}
		reply.Files = append(reply.Files, management.ClientConnectionFile{Path: homePath(home, t.Target), Change: change})
	}
	if rec != nil && rec.KeyID != "" && rec.KeyID != keyID && !c.keyInRecords(rec.KeyID) {
		c.removeClientKey(rec.KeyID, false)
	}
	log.Printf("setup: connected %s with %s: %s; its add-on keeps the files as they were, for disconnect", client.Name, prog.ID, joinPaths(reply.Files))
	coreURL := coreAddress(listen, tlsEnable)
	c.setup.refreshClient(id, home, coreURL)
	v := c.keyView(key)
	reply.Key = &v
	reply.Client = c.clientNow(id, home, coreURL)
	return reply, nil
}

func (c *Core) DisconnectClient(ctx context.Context, tool string) (management.ClientConnection, error) {
	id, client, err := canonicalTool(tool)
	if err != nil {
		return management.ClientConnection{}, err
	}
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()

	rec, err := c.setup.record(id)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	if rec == nil {
		cfg, _ := ClientSnippetFor(id, "", "", "")
		return management.ClientConnection{}, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("pluxy did not connect %s, so it keeps nothing to put back: change %s by hand", client.Name, cfg.Files[0].Path)}
	}
	home := userHomeDir()
	prog, err := c.clientTool(ctx, id, client.Name, home)
	if err != nil {
		return management.ClientConnection{}, err
	}
	listen, tlsEnable := c.setupCoreTarget()
	baseURL, err := server.LocalURL(listen, tlsEnable)
	if err != nil {
		return management.ClientConnection{}, &editError{http.StatusInternalServerError, "internal", "core's own address is not known: " + err.Error()}
	}
	p, err := previewTool(ctx, prog, map[string]any{"base_url": baseURL})
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	if !p.Applied {
		return management.ClientConnection{}, c.forgetConnect(id, client.Name, rec.Format < toolRecordFormat)
	}
	out, err := callTool(ctx, prog, "clear", map[string]any{"targets": p.Targets}, nil)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	reply := management.ClientConnection{}
	for i, t := range p.Targets {
		change := management.ClientFileUnchanged
		if slices.Contains(out.Changed, t.Target) {
			_, statErr := os.Lstat(t.Target)
			switch {
			case errors.Is(statErr, fs.ErrNotExist):
				change = management.ClientFileRemoved
			case i < len(p.Edited) && p.Edited[i]:
				change = management.ClientFileMerged
			default:
				change = management.ClientFileRestored
			}
		}
		reply.Files = append(reply.Files, management.ClientConnectionFile{Path: homePath(home, t.Target), Change: change})
	}
	if err := c.setup.saveRecord(id, nil); err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	if rec.KeyID != "" && !c.keyInRecords(rec.KeyID) {
		reply.KeyRemoved = c.removeClientKey(rec.KeyID, false)
	}
	log.Printf("setup: disconnected %s with %s: %s", client.Name, prog.ID, joinPaths(reply.Files))
	coreURL := coreAddress(listen, tlsEnable)
	c.setup.refreshClient(id, home, coreURL)
	reply.Client = c.clientNow(id, home, coreURL)
	return reply, nil
}

func (c *Core) forgetConnect(id, name string, earlier bool) error {
	cfg, _ := ClientSnippetFor(id, "", "", "")
	why := "its add-on keeps no copy of these files as they were before pluxy connected it"
	if earlier {
		kept, err := c.setup.setRecordAside(id)
		if err != nil {
			return err
		}
		why = fmt.Sprintf("an earlier pluxy connected it and kept the file as it was itself, which this pluxy cannot put back; that copy is kept, base64-encoded in files[].original, in %s", kept)
	} else if err := c.setup.saveRecord(id, nil); err != nil {
		return err
	}
	log.Printf("setup: %s is no longer counted as connected by pluxy: %s", name, why)
	return &editError{http.StatusConflict, "conflict", fmt.Sprintf(
		"pluxy cannot put %s back: %s. Change %s by hand, to what it should be without pluxy, before connecting it again; pluxy no longer counts it as connected, and its client key stays until you remove it (pluxy key list)", name, why, cfg.Files[0].Path)}
}

func (c *Core) keyInRecords(id string) bool {
	for _, tool := range connectableTools() {
		if r, err := c.setup.record(tool); err == nil && r != nil && r.KeyID == id {
			return true
		}
	}
	return false
}

func (c *Core) removeClientKey(id string, last bool) bool {
	errLast := errors.New("the last client key")
	removed := false
	err := c.WriteConfig("management API: client key removed", c.edit(func(d *configdoc.Doc) error {
		found := false
		left, err := d.RemoveClientKeys(func(k string) bool {
			drop := c.keyID(k) == id
			found = found || drop
			return drop
		})
		switch {
		case err != nil:
			return err
		case !found:
			return errNoFile
		case left == 0 && !last:
			return errLast
		}
		d.RemoveClientKeyLabel(id)
		removed = true
		return nil
	}))
	if err != nil && !errors.Is(err, errNoFile) && !errors.Is(err, errLast) {
		log.Printf("error: setup: removing the client key pluxy made for a tool: %v", err)
	}
	return err == nil && removed
}

func joinPaths(files []management.ClientConnectionFile) string {
	var parts []string
	for _, f := range files {
		parts = append(parts, f.Path+" "+f.Change)
	}
	return strings.Join(parts, ", ")
}

func (c *Core) handleConnect(m *server.Management) {
	reply := func(w http.ResponseWriter, v management.ClientConnection, err error) {
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		manage.WriteJSON(w, http.StatusOK, v)
	}
	m.Handle("POST /setup/clients/{id}/connect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Label string `json:"label"`
			Model string `json:"model"`
		}
		if !manage.ReadOptionalJSON(w, r, &req) {
			return
		}
		label := ""
		if req.Label != "" {
			var ok bool
			if label, ok = c.checkKeyLabel(w, req.Label); !ok {
				return
			}
		}
		model, err := checkClientModel(req.Model)
		if err != nil {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		v, err := c.ConnectClient(r.Context(), r.PathValue("id"), label, model)
		reply(w, v, err)
	})
	m.Handle("POST /setup/clients/{id}/disconnect", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !manage.ReadOptionalJSON(w, r, &req) {
			return
		}
		v, err := c.DisconnectClient(r.Context(), r.PathValue("id"))
		reply(w, v, err)
	})
	c.handleToolTest(m)
}
