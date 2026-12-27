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
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const (
	toolRecordFormat      = 1
	toolRecordAgentFormat = 2
	toolRecordsDir        = "tools"
	toolDataDir           = "tool-data"
)

var errAddonNotInstalled = errors.New("the add-on is not installed")

type errNotOurs struct{ why string }

func (e *errNotOurs) Error() string { return e.why }

var clientPackages = map[string]string{
	"claude-code":    "pluxy/claude-code",
	"codex":          "pluxy/codex-setup",
	"opencode":       "pluxy/opencode",
	"pi":             "pluxy/pi-setup",
	"omp":            "pluxy/omp-setup",
	"claude-desktop": "pluxy/claude-desktop",
	"grok-build":     "pluxy/grok-setup",
	"hermes":         "pluxy/hermes-setup",
	"gemini-cli":     "pluxy/gemini-setup",
	"aider":          "pluxy/aider-setup",
	"crush":          "pluxy/crush-setup",
	"kilo":           "pluxy/kilo-setup",
}

func isToolAddon(pkg string) bool {
	for _, addon := range clientPackages {
		if addon == pkg {
			return true
		}
	}
	return false
}

func connectToolID(tool string) (string, bool) {
	id, ok := clientSnippetID(tool)
	return id, ok && connectable(id)
}

type toolRecord struct {
	Format int       `json:"format"`
	Tool   string    `json:"tool"`
	At     time.Time `json:"at"`
	KeyID  string    `json:"key_id,omitempty"`

	AddonInstalled bool `json:"addon_installed,omitempty"`

	AgentTools     *agentToolsRecord `json:"agent_tools,omitempty"`
	AgentToolsOnly bool              `json:"agent_tools_only,omitempty"`

	Build  string            `json:"build,omitempty"`
	Update *toolUpdateRecord `json:"update,omitempty"`

	Files []legacyToolFile `json:"files,omitempty"`
}

func connectable(tool string) bool {
	_, ok := clientPackages[tool]
	return ok
}

func (m *setupManager) toolsDir() private.Dir {
	return private.Dir{Path: filepath.Join(filepath.Dir(m.statePath), toolRecordsDir)}
}

func (m *setupManager) record(tool string) (*toolRecord, error) {
	b, err := private.ReadFile(filepath.Join(m.toolsDir().Path, tool+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseToolRecord(tool, b)
}

func parseToolRecord(tool string, b []byte) (*toolRecord, error) {
	var r toolRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("reading what pluxy kept of connecting %s: %v", tool, err)
	}
	if r.Format > toolRecordAgentFormat || r.Tool != tool {
		return nil, fmt.Errorf("what pluxy kept of connecting %s has format %d; this pluxy does not read it", tool, r.Format)
	}
	return &r, nil
}

func (m *setupManager) hasRecord(tool string) bool {
	_, err := os.Lstat(filepath.Join(m.toolsDir().Path, tool+".json"))
	return err == nil
}

func (m *setupManager) saveRecord(tool string, r *toolRecord) error {
	err := m.writeRecord(tool, r)
	if m.onRecord != nil {
		m.onRecord()
	}
	return err
}

func (m *setupManager) writeRecord(tool string, r *toolRecord) error {
	m.recordsMu.Lock()
	defer func() {
		m.keyTools.Store(nil)
		m.recordsMu.Unlock()
	}()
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

func (m *setupManager) refreshClient(ctx context.Context, tool, home, coreURL string) {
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
	found := &m.found.Clients[i]
	m.inspectClient(ctx, spec, home, coreURL).writeTo(found)
	if err := m.saveLocked(); err != nil {
		log.Printf("error: setup: saving %s: %v", m.statePath, err)
	}
}

func (m *setupManager) markConnect(clients []management.SetupClient) {
	for i := range clients {
		c := &clients[i]
		c.CanConnect = connectable(c.ID) && c.State != management.ClientStateRefused && c.State != management.ClientStateUnchecked
		var rec *toolRecord
		recorded := connectable(c.ID) && m.hasRecord(c.ID)
		if recorded {
			rec, _ = m.record(c.ID)
		}
		c.ConnectedByPluxy = recorded && (rec == nil || !rec.AgentToolsOnly)
		c.AgentTools = agentToolsState(c.ID, rec)
		c.Update = m.updateOf(c.ID, rec)
	}
}

func canonicalTool(tool string) (string, management.SetupClient, error) {
	id, ok := connectToolID(tool)
	if !ok {
		return "", management.SetupClient{}, &editError{http.StatusNotFound, "not_found",
			fmt.Sprintf("pluxy cannot connect %q itself (it can connect: %s)", tool, strings.Join(connectableTools(), ", "))}
	}
	spec, _ := clientSpecByID(id)
	return id, management.SetupClient{ID: id, Name: spec.name}, nil
}

func connectableTools() []string {
	var out []string
	for _, spec := range clientSpecs {
		if connectable(spec.id) {
			out = append(out, spec.id)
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
		case slices.Contains(fileRefusalCodes, te.Code):
			return &editError{http.StatusUnprocessableEntity, "refused", te.Message}
		}
		return &editError{http.StatusServiceUnavailable, "unavailable", te.Message}
	}
	return err
}

var fileRefusalCodes = []string{"invalid_request", "refused", "conflict", "not_found", "permission"}

func refusesTheFile(err error) bool {
	var te *host.AppToolError
	return errors.As(err, &te) && !te.Unknown && slices.Contains(fileRefusalCodes, te.Code)
}

func knownRefusal(err error) bool {
	var te *host.AppToolError
	return errors.As(err, &te) && !te.Unknown
}

func (c *Core) clientNow(ctx context.Context, tool, home, coreURL string) management.SetupClient {
	spec, _ := clientSpecByID(tool)
	client := management.SetupClient{ID: tool, Name: spec.name}
	_, _, _, found := c.setup.snapshot()
	if i := slices.IndexFunc(found.Clients, func(x management.SetupClient) bool { return x.ID == tool }); i >= 0 {
		client = found.Clients[i]
	}
	c.setup.inspectClient(ctx, spec, home, coreURL).writeTo(&client)
	list := []management.SetupClient{client}
	c.setup.markConnect(list)
	return list[0]
}

func (c *Core) showClientNow(ctx context.Context, tool, home, coreURL string) management.SetupClient {
	c.setup.refreshClient(ctx, tool, home, coreURL)
	client := c.clientNow(ctx, tool, home, coreURL)
	c.publishClientChanged(client)
	return client
}

type addonUse int

const (
	connecting addonUse = iota
	disconnecting
	takingAgentToolsOut
)

func (u addonUse) undoes() bool { return u != connecting }

func (u addonUse) does(name string) string {
	switch u {
	case disconnecting:
		return "disconnects " + name
	case takingAgentToolsOut:
		return "takes its agent tools out of " + name
	}
	return "connects " + name
}

func (u addonUse) to(name string) string {
	switch u {
	case disconnecting:
		return "disconnect " + name
	case takingAgentToolsOut:
		return "take pluxy's agent tools out of " + name
	}
	return "connect " + name
}

func (u addonUse) again() string {
	if u == disconnecting {
		return "disconnect again"
	}
	return "try again"
}

func (c *Core) byHand(u addonUse, tool, name string) string {
	if u == takingAgentToolsOut {
		return fmt.Sprintf("take pluxy's agent tools out of %s's own files by hand", name)
	}
	return fmt.Sprintf("put %s back by hand", c.toolFilePath(tool))
}

func (c *Core) clientTool(ctx context.Context, tool, name, home string, install bool) (*host.AppTool, error) {
	return c.addonProgram(ctx, tool, name, home, install, connecting)
}

func (c *Core) addonProgram(ctx context.Context, tool, name, home string, install bool, use addonUse) (*host.AppTool, error) {
	pkg := clientPackages[tool]
	in, ok := c.cur.Load().pkgs[pkg]
	if !ok && use.undoes() && c.homeOfPackage(pkg) != "" {
		return nil, c.homeAddonMissing(tool, name, pkg, use)
	}
	if !ok && !install {
		return nil, errAddonNotInstalled
	}
	if !ok && c.homeOfPackage(pkg) != "" {
		return nil, c.homeAddonConflict(name, pkg)
	}
	if !ok {
		if _, err := c.installPackage(ctx, InstallRequest{ID: pkg, Registry: server.BundledRegistry, Enable: true}, true); err != nil {
			return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf(
				"pluxy connects %s with its add-on %s, which is not installed, and it could not be installed from the packages that come with pluxy (%v): install it with pluxy ext install %s", name, pkg, err, pkg)}
		}
		if in, ok = c.cur.Load().pkgs[pkg]; !ok {
			return nil, &editError{http.StatusConflict, "conflict", fmt.Sprintf("%s was installed and is gone again; try again", pkg)}
		}
	}
	switch {
	case in.Revoked != "":
		return nil, c.revokedAddon(tool, name, pkg, in, use)
	case !in.Enabled && !use.undoes():
		if c.homeOfPackage(pkg) != "" {
			return nil, c.homeAddonConflict(name, pkg)
		}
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
	b, err := private.ReadFile(program)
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
		Folders:       c.toolEnv().Pairs(),
		Data:          filepath.Join(filepath.Dir(c.setup.statePath), toolDataDir, pub, pname),
		Log:           log.Writer(),
	}, nil
}

type toolPreview struct {
	Applied      bool            `json:"applied"`
	CanUndo      bool            `json:"can_undo"`
	SettingsLeft bool            `json:"settings_left"`
	Targets      []toolTarget    `json:"targets"`
	Edited       []bool          `json:"edited"`
	Settings     json.RawMessage `json:"settings"`
	Config       json.RawMessage `json:"config"`
	Pi           json.RawMessage `json:"pi"`
	CreateFolder any             `json:"create_folder"`
}

func (p toolPreview) readBack() json.RawMessage {
	for _, raw := range []json.RawMessage{p.Settings, p.Config, p.Pi} {
		if len(raw) > 0 {
			return raw
		}
	}
	return nil
}

func hasOperation(tool *host.AppTool, id string) bool {
	return slices.ContainsFunc(tool.App.Operations, func(o host.AppOperation) bool { return o.ID == id })
}

func foldersMissing(tool *host.AppTool, err error) bool {
	var te *host.AppToolError
	return errors.As(err, &te) && !te.Unknown && te.Code == "not_found" && hasOperation(tool, "folders")
}

func previewMaking(ctx context.Context, tool *host.AppTool, input map[string]any) (toolPreview, error) {
	p, err := previewTool(ctx, tool, input)
	if !foldersMissing(tool, err) {
		return p, err
	}
	if _, err := tool.Call(ctx, "folders", map[string]any{}, nil); err != nil {
		return toolPreview{}, err
	}
	return previewTool(ctx, tool, input)
}

type changedFiles struct{ settings, agentTools []string }

func filesChangedBy(ctx context.Context, tool *host.AppTool) (changedFiles, error) {
	raw, err := tool.Call(ctx, "status", map[string]any{}, nil)
	if err != nil {
		return changedFiles{}, err
	}
	var status struct {
		Sets map[string]struct {
			Targets []toolTarget `json:"targets"`
		} `json:"sets"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		return changedFiles{}, fmt.Errorf("%s gave a status pluxy cannot read: %v", tool.ID, err)
	}
	var files changedFiles
	for set, s := range status.Sets {
		for _, t := range s.Targets {
			if set == agentToolsSet {
				files.agentTools = append(files.agentTools, t.Target)
			} else {
				files.settings = append(files.settings, t.Target)
			}
		}
	}
	return files, nil
}

func anyLeft(files []string) bool {
	return slices.ContainsFunc(files, func(f string) bool {
		_, err := os.Lstat(f)
		return !errors.Is(err, fs.ErrNotExist)
	})
}

func settingsGone(ctx context.Context, tool *host.AppTool, p toolPreview, previewErr error) bool {
	var now toolSettings
	if previewErr == nil && (json.Unmarshal(p.readBack(), &now) != nil || now.State != stateNotConfigured) {
		return false
	}
	files, err := filesChangedBy(ctx, tool)
	if err != nil || anyLeft(files.settings) {
		return false
	}
	return len(files.settings) > 0 || foldersMissing(tool, previewErr) || p.CreateFolder != nil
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
	Outcome string       `json:"outcome"`
	Warning string       `json:"warning"`
	Changed []string     `json:"changed"`
	Targets []toolTarget `json:"targets"`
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
	return homePathOn(runtime.GOOS, home, os.Getenv("LOCALAPPDATA"), p)
}

func homePathOn(goos, home, localAppData, p string) string {
	if unc, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
		p = `\\` + unc
	}
	p = strings.TrimPrefix(p, `\\?\`)
	var inLocal string
	var underLocal bool
	if local := strings.TrimSpace(localAppData); goos == "windows" && filepath.IsAbs(local) {
		inLocal, underLocal = pathUnder(local, p)
	}
	inHome, underHome := pathUnder(home, p)
	switch {
	case underLocal && (!underHome || len(inLocal) < len(inHome)):
		return `%LOCALAPPDATA%\` + strings.ReplaceAll(inLocal, "/", `\`)
	case underHome:
		return displayPathOn(goos, "~/"+inHome)
	}
	return filepath.Clean(p)
}

func pathUnder(dir, p string) (string, bool) {
	for _, d := range []string{dir, evalOr(dir)} {
		if rel, err := filepath.Rel(d, p); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}

func evalOr(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func (c *Core) connectInput(ctx context.Context, tool *host.AppTool, id, model string, p toolPreview, rec *toolRecord) (map[string]any, string, []management.ClientModelChange, error) {
	served := c.modelsForTool(ctx, id)
	switch id {
	case "codex":
		entries := c.codexEntries(ctx)
		models := codexConnectModels(served, entries)
		asked := codexImportInput(models)
		withCodexEntries(asked["models"], entries)
		raw, err := tool.Call(ctx, "import", asked, nil)
		if err != nil {
			return nil, "", nil, err
		}
		var found struct {
			Models []json.RawMessage `json:"models"`
		}
		if err := json.Unmarshal(raw, &found); err != nil {
			return nil, "", nil, fmt.Errorf("%s gave models pluxy cannot read: %v", tool.ID, err)
		}
		settings, err := renewCodexModels(p.Settings, found.Models)
		if err != nil {
			return nil, "", nil, err
		}
		suggest := func(slugs, own []string) string {
			return cmp.Or(firstListedCodexModel(found.Models, own), SuggestClientModel("codex", slugs, own))
		}
		input, err := codexConnectInput(settings, p.CreateFolder, models, found.Models, model, suggest)
		if err != nil {
			return nil, "", nil, err
		}
		withEntriesOf(input["models"], asked["models"])
		chosen, _ := input["model"].(string)
		return input, chosen, nil, nil
	case "claude-code":
		ids, own := claudeCodeServed(served)
		input, changes, err := claudeCodeConnectInput(p.Settings, p.CreateFolder, ids, own, model)
		if err != nil {
			return nil, "", nil, err
		}
		var before claudeReadBack
		if json.Unmarshal(p.Settings, &before) == nil && windowWasDefault(before.MaxContextTokens, rec) {
			input["max_context_tokens"] = claudeCodeWindow(input, served)
		}
		s := c.cur.Load()
		input["picker"] = claudeCodePicker(served, func(ext string) string { return c.providerTitle(s, ext) })
		startup, _ := input["startup_model"].(string)
		if m, ok := input[startup].(string); ok && slices.Contains(claudeRoles, startup) {
			startup = m
		}
		return input, startup, changes, nil
	}
	input, chosen, err := c.toolConnectInput(id, model, p, served)
	return input, chosen, nil, err
}

func (c *Core) ClaudeCodeModels(ctx context.Context, settings json.RawMessage) (management.ClaudeCodeModels, error) {
	served := c.modelsForTool(ctx, "claude-code")
	ids, own := claudeCodeServed(served)
	choice, err := claudeCodeChoice(settings, ids, own, "")
	if err != nil {
		return management.ClaudeCodeModels{}, err
	}
	roles := map[string]any{}
	reply := management.ClaudeCodeModels{
		Models:        map[string]string{},
		StartupModel:  strings.TrimSpace(choice.startup),
		SubagentModel: strings.TrimSpace(choice.subagent),
		Replaced:      choice.changes,
	}
	for _, r := range claudeRoles {
		reply.Models[r] = strings.TrimSpace(choice.models[r])
		roles[r] = reply.Models[r]
	}
	reply.MaxContextTokens = claudeCodeWindow(roles, served)
	if choice.preselecting {
		reply.Preselected = strings.TrimSpace(choice.preselected)
	}
	return reply, nil
}

type connectRequest struct {
	label      string
	model      string
	agentTools *bool
	mayWrite   func([]toolTarget) error
	renew      *approvedUpdate
}

func (c *Core) ConnectClient(ctx context.Context, tool, label, model string, agentTools *bool) (management.ClientConnection, error) {
	return c.connectClient(ctx, tool, connectRequest{label: label, model: model, agentTools: agentTools})
}

func (c *Core) connectClient(ctx context.Context, tool string, req connectRequest) (management.ClientConnection, error) {
	id, client, err := canonicalTool(tool)
	if err != nil {
		return management.ClientConnection{}, err
	}
	if req.agentTools != nil && *req.agentTools && !agentToolsSupported(id) {
		return management.ClientConnection{}, unsupportedAgentTools(client.Name)
	}
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	return c.connectClientLocked(ctx, id, client, req)
}

func (c *Core) connectClientLocked(ctx context.Context, id string, client management.SetupClient, req connectRequest) (management.ClientConnection, error) {
	model, agentTools := req.model, req.agentTools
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
	if rec != nil && rec.Format < toolRecordFormat {
		if err := c.carryOverOrExplain(ctx, id, client.Name); err != nil {
			return management.ClientConnection{}, err
		}
		if rec, err = c.setup.record(id); err != nil {
			return management.ClientConnection{}, fileError(err)
		}
	}
	if err := c.checkAskedModel(ctx, id, model); err != nil {
		return management.ClientConnection{}, err
	}
	if err := c.requireModel(ctx, id, client.Name, model, rec != nil && !rec.AgentToolsOnly); err != nil {
		return management.ClientConnection{}, err
	}
	_, had := c.cur.Load().pkgs[clientPackages[id]]
	prog, err := c.clientTool(ctx, id, client.Name, home, true)
	if err != nil {
		return management.ClientConnection{}, err
	}
	installed := !had || (rec != nil && rec.AddonInstalled)
	keep := false
	defer func() {
		if !had && !keep {
			c.removeAddon(id)
		}
	}()
	hadTools := rec != nil && rec.AgentTools != nil
	wantTools := agentToolsSupported(id) && (agentTools == nil && (rec == nil || hadTools) || agentTools != nil && *agentTools)
	var toolFiles []management.ClientConnectionFile
	var stuck error
	if hadTools {
		if toolFiles, stuck = c.clearAgentTools(ctx, prog, client.Name); stuck == nil {
			rec.AgentTools, rec.Format = nil, toolRecordFormat
			if err := c.setup.saveRecord(id, rec); err != nil {
				return management.ClientConnection{}, err
			}
		}
	}
	connected := false
	defer func() {
		if hadTools && stuck == nil && !connected {
			c.putBackAgentTools(ctx, prog, id, client.Name)
		}
	}()
	p, err := previewMaking(ctx, prog, map[string]any{"base_url": baseURL})
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	input, model, replaced, err := c.connectInput(ctx, prog, id, model, p, rec)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}

	key, keyID, made := c.recordedKey(rec), "", false
	if key != "" {
		keyID = rec.KeyID
	} else {
		key = "sk-" + newKey()
		keyID, made = c.keyID(key), true
	}
	next := &toolRecord{Format: toolRecordFormat, Tool: id, At: time.Now().UTC(), KeyID: keyID, AddonInstalled: installed, Build: c.toolBuild(id)}
	if stuck != nil {
		next.AgentTools, next.Format = rec.AgentTools, toolRecordAgentFormat
	}
	if err := c.setup.saveRecord(id, next); err != nil {
		return management.ClientConnection{}, err
	}
	undo := func(cause error) error {
		restoreErr := c.setup.saveRecord(id, rec)
		if made {
			c.removeClientKey(keyID, true)
		}
		return connectionFailure(client.Name, cause, restoreErr)
	}
	if made {
		label := cmp.Or(req.label, client.Name)
		err := c.WriteConfig("added a client key for "+client.Name, c.edit(func(d *configdoc.Doc) error {
			if err := d.AddClientKey(key); err != nil {
				return err
			}
			return d.SetClientKeyLabel(keyID, label)
		}))
		if err != nil {
			_ = c.setup.saveRecord(id, rec)
			return management.ClientConnection{}, err
		}
	}
	input["targets"] = p.Targets
	input["base_url"] = baseURL
	if err := c.mayConnect(ctx, prog, req, p.Targets, input, key); err != nil {
		return management.ClientConnection{}, undo(err)
	}
	if req.renew != nil {
		input["renewal"] = renewalRenew
		next.At = rec.At
		next.Update = &toolUpdateRecord{At: time.Now().UTC(), Summary: req.renew.summary, Changes: req.renew.changes, More: req.renew.more, Seen: req.renew.asked}
		if err := c.setup.saveRecord(id, next); err != nil {
			return management.ClientConnection{}, undo(err)
		}
	}
	out, err := callTool(ctx, prog, "apply", input, map[string]string{"key": key})
	keep = err == nil || !knownRefusal(err)
	if err != nil {
		if knownRefusal(err) {
			return management.ClientConnection{}, undo(fileError(err))
		}
		c.showClientNow(context.WithoutCancel(ctx), id, home, coreAddress(listen, tlsEnable))
		var te *host.AppToolError
		if errors.As(err, &te) {
			return management.ClientConnection{}, fileError(err)
		}
		return management.ClientConnection{}, &editError{http.StatusServiceUnavailable, "unavailable",
			err.Error() + "; whether it wrote the files is unknown, so the client key it was given stays"}
	}
	connected = true
	c.setup.forgetOffer(id)
	if id == "pi" {
		if out.Warning != "" {
			log.Print("setup: Pi is connected, but pluxy could not finish removing the old Pi plugin")
		}
		c.followPiPlugin(ctx, prog, baseURL)
	}
	reply := management.ClientConnection{KeyMade: made, Model: model, Files: connectedFiles(home, p.Targets, out), Replaced: replaced}
	if rec != nil && rec.KeyID != "" && rec.KeyID != keyID && !c.keyInRecords(rec.KeyID) {
		c.removeClientKey(rec.KeyID, false)
	}
	if wantTools {
		entry, files, err := c.applyAgentTools(ctx, prog, client.Name)
		if err != nil {
			reply.AgentToolsProblem = err.Error()
			if stuck != nil {
				reply.AgentToolsProblem = agentToolsKept(home, next.AgentTools, stuck)
			}
			log.Printf("setup: connected %s, but adding pluxy's agent tools failed: %s", client.Name, reply.AgentToolsProblem)
		} else {
			next.AgentTools, next.Format = entry, toolRecordAgentFormat
			if err := c.setup.saveRecord(id, next); err != nil {
				return management.ClientConnection{}, err
			}
			toolFiles = files
		}
	} else if stuck != nil {
		reply.AgentToolsProblem = agentToolsLeft(id, home, next.AgentTools, stuck)
		log.Printf("setup: connected %s, but taking pluxy's agent tools out failed: %s", client.Name, reply.AgentToolsProblem)
	}
	reply.Files = mergeFiles(reply.Files, toolFiles)
	log.Printf("setup: connected %s with %s: %s; its add-on keeps the files as they were, for disconnect", client.Name, prog.ID, joinPaths(reply.Files))
	v := c.keyView(key)
	reply.Key = &v
	reply.Client = c.showClientNow(ctx, id, home, coreAddress(listen, tlsEnable))
	return reply, nil
}

func (c *Core) recordedKey(rec *toolRecord) string {
	if rec == nil || rec.KeyID == "" {
		return ""
	}
	keys := c.Config().ClientKeys
	if i := slices.IndexFunc(keys, func(k string) bool { return c.keyID(k) == rec.KeyID }); i >= 0 {
		return keys[i]
	}
	return ""
}

func connectionFailure(tool string, cause, restoreErr error) error {
	if restoreErr == nil {
		return cause
	}
	reason := "the connection failed"
	if errors.Is(cause, errPlanChanged) {
		reason = errPlanChanged.msg
	}
	msg := reason + ". pluxy could not restore the previous connection record for " + tool
	combined := errors.Join(cause, restoreErr)
	var edit *editError
	if errors.As(cause, &edit) {
		combined = errors.Join(&editError{edit.status, edit.code, msg}, combined)
	}
	return &scrubbedError{msg, combined}
}

func (c *Core) mayConnect(ctx context.Context, prog *host.AppTool, req connectRequest, targets []toolTarget, input map[string]any, key string) error {
	if req.mayWrite != nil {
		if err := req.mayWrite(targets); err != nil {
			return err
		}
	}
	if req.renew == nil {
		return nil
	}
	plan, err := planUpdate(ctx, prog, input, key)
	if err != nil {
		return fileError(err)
	}
	if plan.id() != req.renew.plan {
		return errPlanChanged
	}
	return nil
}

func connectedFiles(home string, previewed []toolTarget, out toolOutcome) []management.ClientConnectionFile {
	targets := previewed
	if len(out.Targets) > 0 {
		targets = out.Targets
	}
	var files []management.ClientConnectionFile
	for _, t := range targets {
		change := management.ClientFileUnchanged
		switch {
		case !slices.Contains(out.Changed, t.Target):
		case t.SHA256 == nil:
			change = management.ClientFileCreated
		default:
			change = management.ClientFileChanged
		}
		files = append(files, management.ClientConnectionFile{Path: homePath(home, t.Target), Change: change})
	}
	for _, t := range previewed {
		left := !slices.ContainsFunc(targets, func(n toolTarget) bool { return n.Target == t.Target })
		if !left || !slices.Contains(out.Changed, t.Target) {
			continue
		}
		change := management.ClientFileRestored
		if _, err := os.Lstat(t.Target); errors.Is(err, fs.ErrNotExist) {
			change = management.ClientFileRemoved
		}
		files = append(files, management.ClientConnectionFile{Path: homePath(home, t.Target), Change: change})
	}
	return files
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
		return management.ClientConnection{}, c.nothingToUndo(ctx, id, client.Name)
	}
	if rec.AgentToolsOnly {
		return c.setAgentToolsOnly(ctx, id, client.Name, rec, false)
	}
	if rec.Format < toolRecordFormat {
		if err := c.carryOverOrExplain(ctx, id, client.Name); err != nil {
			return management.ClientConnection{}, err
		}
		if rec, err = c.setup.record(id); err != nil || rec == nil {
			return management.ClientConnection{}, fileError(cmp.Or(err, errors.New("the record is gone")))
		}
	}
	home := userHomeDir()
	prog, err := c.addonProgram(ctx, id, client.Name, home, true, disconnecting)
	if err != nil {
		return management.ClientConnection{}, err
	}
	listen, tlsEnable := c.setupCoreTarget()
	baseURL, err := server.LocalURL(listen, tlsEnable)
	if err != nil {
		return management.ClientConnection{}, &editError{http.StatusInternalServerError, "internal", "core's own address is not known: " + err.Error()}
	}
	var toolFiles []management.ClientConnectionFile
	var left *toolRecord
	reply := management.ClientConnection{Files: []management.ClientConnectionFile{}}
	if rec.AgentTools != nil {
		var stuck error
		if toolFiles, stuck = c.clearAgentTools(ctx, prog, client.Name); stuck != nil {
			left = &toolRecord{Format: toolRecordAgentFormat, Tool: id, At: rec.At, AddonInstalled: rec.AddonInstalled, AgentTools: rec.AgentTools, AgentToolsOnly: true}
			reply.AgentToolsProblem = agentToolsLeft(id, home, rec.AgentTools, stuck)
		} else {
			rec.AgentTools, rec.Format = nil, toolRecordFormat
			if err := c.setup.saveRecord(id, rec); err != nil {
				return management.ClientConnection{}, err
			}
		}
	}
	var out toolOutcome
	input := map[string]any{"base_url": baseURL}
	p, err := previewTool(ctx, prog, input)
	gone := (err != nil || !p.Applied) && settingsGone(ctx, prog, p, err)
	if err != nil && !gone {
		p, err = previewMaking(ctx, prog, input)
	}
	switch {
	case gone:
		p = toolPreview{}
	case err != nil:
		return management.ClientConnection{}, fileError(err)
	case !p.Applied && !p.CanUndo:
		err := c.forgetConnect(id, client.Name, left)
		c.publishClientChanged(c.clientNow(ctx, id, home, coreAddress(listen, tlsEnable)))
		return management.ClientConnection{}, err
	default:
		if out, err = callTool(ctx, prog, "clear", map[string]any{"targets": p.Targets}, nil); err != nil {
			return management.ClientConnection{}, fileError(err)
		}
	}
	for i, t := range p.Targets {
		change := management.ClientFileUnchanged
		if slices.Contains(out.Changed, t.Target) {
			_, statErr := os.Lstat(t.Target)
			switch {
			case errors.Is(statErr, fs.ErrNotExist):
				change = management.ClientFileRemoved
			case !p.Applied || i < len(p.Edited) && p.Edited[i]:
				change = management.ClientFileMerged
			default:
				change = management.ClientFileRestored
			}
		}
		reply.Files = append(reply.Files, management.ClientConnectionFile{Path: homePath(home, t.Target), Change: change})
	}
	reply.Files = mergeFiles(reply.Files, toolFiles)
	if err := c.setup.saveRecord(id, left); err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	c.setup.forgetOffer(id)
	if rec.KeyID != "" && !c.keyInRecords(rec.KeyID) {
		reply.KeyRemoved = c.removeClientKey(rec.KeyID, false)
	}
	if left != nil {
		log.Printf("setup: disconnecting %s, taking pluxy's agent tools out failed: %s", client.Name, reply.AgentToolsProblem)
	} else if rec.AddonInstalled {
		c.removeAddon(id)
	}
	log.Printf("setup: disconnected %s with %s: %s", client.Name, prog.ID, joinPaths(reply.Files))
	reply.Client = c.showClientNow(ctx, id, home, coreAddress(listen, tlsEnable))
	return reply, nil
}

func (c *Core) nothingToUndo(ctx context.Context, id, name string) error {
	why := fmt.Sprintf("pluxy has nothing to undo for %s: it never connected it, so %s stays as it is", name, c.toolFilePath(id))
	listen, tlsEnable := c.setupCoreTarget()
	if spec, ok := clientSpecByID(id); ok {
		if c.setup.inspectClient(ctx, spec, userHomeDir(), coreAddress(listen, tlsEnable)).state == stateConfigured {
			why = fmt.Sprintf("pluxy has nothing to undo for %s: it never connected it. %s points at pluxy through settings made outside pluxy; to stop that, change %s by hand",
				name, name, c.toolFilePath(id))
		}
	}
	return &editError{http.StatusConflict, "conflict", why}
}

func (c *Core) homeAddonConflict(name, pkg string) error {
	home, on := c.homePackageState(pkg)
	next := "turn it on there, and this device installs it and turns it on too"
	if on {
		next = "your home has it turned on, so this device installs it and turns it on by itself: connect again once it has (pluxy ext list)"
	}
	return &editError{http.StatusConflict, "conflict", fmt.Sprintf(
		"pluxy connects %s with its add-on %s, which is managed on your home %s while this pluxy is linked to it: %s", name, pkg, home, next)}
}

func (c *Core) homeAddonMissing(tool, name, pkg string, use addonUse) error {
	home, on := c.homePackageState(pkg)
	next := fmt.Sprintf("your home has it turned off, so this device does not install it: turn it on there and this device installs it, then %s, or %s", use.again(), c.byHand(use, tool, name))
	if on {
		next = fmt.Sprintf("your home has it turned on, so this device installs it by itself: %s once it has (pluxy ext list)", use.again())
	}
	return &editError{http.StatusConflict, "conflict", fmt.Sprintf(
		"pluxy %s with its add-on %s, which this device does not have and which is managed on your home %s while this pluxy is linked to it: %s", use.does(name), pkg, home, next)}
}

func (c *Core) revokedAddon(tool, name, pkg string, in packages.Installed, use addonUse) error {
	home, onHome := c.homeEntry(pkg)
	if home == "" {
		return &editError{http.StatusConflict, "conflict", fmt.Sprintf("%s %s was revoked (%s): update it to %s", pkg, in.Version, in.Revoked, use.to(name))}
	}
	var next string
	switch {
	case onHome.Version == "":
		next = fmt.Sprintf("your home has not told this device which version it runs (a home on an older pluxy does not, nor does one that runs it as a trial), so this device cannot follow it: remove the add-on on your home (pluxy ext remove %s there), after which this device keeps its copy as its own and can update it (pluxy ext update --check looks for an update)", pkg)
	case onHome.Version == in.Version:
		next = fmt.Sprintf("update it on your home (pluxy ext update %s there): this device then installs the version your home runs", pkg)
	default:
		next = fmt.Sprintf("your home runs %s, which this device installs once a registry this device uses offers it (core's log says why it has not)", onHome.Version)
	}
	if in.Pinned && onHome.Version != "" {
		next = fmt.Sprintf("this device keeps it because it is pinned here: pluxy ext unpin %s lets this device follow its home, and %s", pkg, next)
	}
	if use.undoes() {
		next += ", or " + c.byHand(use, tool, name)
	}
	return &editError{http.StatusConflict, "conflict", fmt.Sprintf(
		"%s %s was revoked (%s), and it is managed on your home %s while this pluxy is linked to it, so this device cannot update it itself: %s", pkg, in.Version, in.Revoked, home, next)}
}

func (c *Core) removeAddon(tool string) {
	pkg := clientPackages[tool]
	err := c.removePackage(pkg, false, true)
	var held *homePackageError
	switch {
	case errors.As(err, &held):
		log.Printf("setup: %s stays installed although connecting %s installed it: it is managed on your home %s while this pluxy is linked to it", pkg, tool, held.home)
	case err != nil:
		log.Printf("setup: removing %s, which connecting %s installed: %v", pkg, tool, err)
	}
}

func (c *Core) toolFilePath(id string) string {
	spec, _ := clientSpecByID(id)
	env, home := c.toolEnv(), userHomeDir()
	if spec.file != "" {
		return spec.shown(env, home)
	}
	if cfg, ok := ClientSnippetFor(id, "", "", ""); ok && len(cfg.Files) > 0 {
		return cfg.Files[0].Path
	}
	return spec.display
}

func (c *Core) forgetConnect(id, name string, left *toolRecord) error {
	if err := c.setup.saveRecord(id, left); err != nil {
		return err
	}
	why := "its add-on keeps no copy of these files as they were before pluxy connected it"
	log.Printf("setup: %s is no longer counted as connected by pluxy: %s", name, why)
	return &editError{http.StatusConflict, "conflict", fmt.Sprintf(
		"pluxy cannot put %s back: %s. Change %s by hand, to what it should be without pluxy, before connecting it again; pluxy no longer counts it as connected, and its client key stays until you remove it (pluxy key list)", name, why, c.toolFilePath(id))}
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
	err := c.WriteConfig("removed a client key", c.edit(func(d *configdoc.Doc) error {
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
		d.ForgetClientKey(id)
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
		respond.JSON(w, http.StatusOK, v)
	}
	m.Handle("POST /setup/clients/{id}/connect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Label      string `json:"label"`
			Model      string `json:"model"`
			AgentTools *bool  `json:"agent_tools"`
		}
		if !respond.ReadOptional(w, r, &req) {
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
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		v, err := c.ConnectClient(r.Context(), r.PathValue("id"), label, model, req.AgentTools)
		reply(w, v, err)
	})
	m.Handle("POST /setup/clients/{id}/models", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Settings json.RawMessage `json:"settings"`
		}
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		if len(req.Settings) == 0 {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "settings is missing")
			return
		}
		id, _, err := canonicalTool(r.PathValue("id"))
		if err == nil && id != "claude-code" {
			err = &editError{http.StatusNotFound, "not_found", "pluxy chooses models ahead of a connect for claude-code only"}
		}
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		v, err := c.ClaudeCodeModels(r.Context(), req.Settings)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, v)
	})
	m.Handle("GET /setup/clients/codex/models", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.CodexModels(r.Context()))
	})
	m.Handle("POST /setup/clients/{id}/disconnect", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		v, err := c.DisconnectClient(r.Context(), r.PathValue("id"))
		reply(w, v, err)
	})
	c.handleAgentTools(m)
	c.handleToolUpdates(m)
	c.handleToolTest(m)
}
