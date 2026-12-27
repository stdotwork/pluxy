package core

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/cpa"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/keptfile"
	"github.com/stdotwork/pluxy/internal/legacy"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/network"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/internal/toolenv"
	"github.com/stdotwork/pluxy/management"
)

const (
	setupFileFormat    = 0
	setupFileName      = "setup.json"
	setupProbeTimeout  = 4 * time.Second
	maxSetupProbeBytes = 64 << 10
)

type setupStateFile struct {
	Format    int                                   `json:"format"`
	FirstRun  bool                                  `json:"first_run"`
	ScannedAt *time.Time                            `json:"scanned_at,omitempty"`
	Found     management.SetupFound                 `json:"found"`
	Imported  map[string]management.SetupLastImport `json:"imported,omitempty"`
	Declined  []string                              `json:"declined,omitempty"`
	Skipped   []string                              `json:"skipped,omitempty"`

	UpdateCheckAsked bool `json:"update_check_asked,omitempty"`
}

type setupManager struct {
	statePath  string
	file       *keptfile.File
	coreTarget func() (listen string, tlsEnable bool)
	timeout    time.Duration

	inspectAddon clientInspector
	toolEnv      func() toolenv.Env

	toolsMu sync.Mutex
	stamps  map[string]fileStamp

	recordsMu sync.Mutex
	keyTools  atomic.Pointer[map[string][]string]
	onRecord  func()
	onClients func([]management.SetupClient)

	offersMu sync.Mutex
	offers   map[string]management.ClientUpdate

	mu        sync.Mutex
	stopped   bool
	firstRun  bool
	scanning  bool
	rescan    bool
	scannedAt *time.Time
	found     management.SetupFound
	imported  map[string]management.SetupLastImport
	declined  []string
	skipped   []string
	statesFor string

	updateCheckAsked bool

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newSetupManager(statePath string, coreTarget func() (string, bool), inUse bool) *setupManager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &setupManager{
		statePath: statePath,
		file: keptfile.New(statePath, "what was set up", "pluxy looks for tools and sign-ins again",
			func(b []byte) error { _, err := parseSetup(b); return err }),
		coreTarget: coreTarget,
		timeout:    setupProbeTimeout,
		firstRun:   !inUse,
		stamps:     map[string]fileStamp{},
		found: management.SetupFound{
			Clients: []management.SetupClient{},
			SignIns: []management.SetupSignIn{},
			Imports: []management.SetupImport{},
		},
		ctx:    ctx,
		cancel: cancel,
	}
	m.load()
	return m
}

func parseSetup(b []byte) (setupStateFile, error) {
	var f setupStateFile
	if err := json.Unmarshal(b, &f); err != nil {
		return f, err
	}
	return f, keptfile.Version(f.Format, setupFileFormat)
}

func (m *setupManager) load() {
	b, err := m.file.Load()
	if err != nil {
		return
	}
	f, _ := parseSetup(b)
	m.firstRun = f.FirstRun
	m.scannedAt = f.ScannedAt
	if f.Found.Clients != nil {
		m.found.Clients = f.Found.Clients
	}
	if f.Found.SignIns != nil {
		m.found.SignIns = f.Found.SignIns
	}
	if f.Found.Imports != nil {
		m.found.Imports = f.Found.Imports
	}
	m.found.Core = f.Found.Core
	m.imported = f.Imported
	m.declined = f.Declined
	m.skipped = orderedSetupSteps(f.Skipped)
	m.updateCheckAsked = f.UpdateCheckAsked
}

func (m *setupManager) saveLocked() error {
	if m.onClients != nil {
		m.onClients(m.found.Clients)
	}
	return m.file.SaveJSON(setupStateFile{
		Format:    setupFileFormat,
		FirstRun:  m.firstRun,
		ScannedAt: m.scannedAt,
		Found:     m.found,
		Imported:  m.imported,
		Declined:  m.declined,
		Skipped:   m.skipped,

		UpdateCheckAsked: m.updateCheckAsked,
	})
}

func saveSetupFieldLocked[T any](m *setupManager, field *T, next T) error {
	before := *field
	*field = next
	if err := m.saveLocked(); err != nil {
		*field = before
		return err
	}
	return nil
}

func (m *setupManager) isFirstRun() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.firstRun
}

func (m *setupManager) updateCheckAnswered() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.updateCheckAsked
}

func (m *setupManager) answerUpdateCheck() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return saveSetupFieldLocked(m, &m.updateCheckAsked, true)
}

func (m *setupManager) declinedSet() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]bool, len(m.declined))
	for _, id := range m.declined {
		out[id] = true
	}
	return out
}

func (m *setupManager) recordDeclined(add, remove []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(m.declined), func(id string) bool { return slices.Contains(remove, id) })
	for _, id := range add {
		if !slices.Contains(next, id) {
			next = append(next, id)
		}
	}
	slices.Sort(next)
	if slices.Equal(next, m.declined) {
		return nil
	}
	return saveSetupFieldLocked(m, &m.declined, next)
}

func orderedSetupSteps(steps []string) []string {
	var out []string
	for _, step := range management.SetupSteps {
		if slices.Contains(steps, step) {
			out = append(out, step)
		}
	}
	return out
}

func (m *setupManager) skippedSteps() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string{}, m.skipped...)
}

func (m *setupManager) skipStep(step string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.Contains(m.skipped, step) {
		return nil
	}
	next := orderedSetupSteps(append(slices.Clone(m.skipped), step))
	return saveSetupFieldLocked(m, &m.skipped, next)
}

func (m *setupManager) markDone() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return saveSetupFieldLocked(m, &m.firstRun, false)
}

func (m *setupManager) refreshClients(listen string, tlsEnable bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.scannedAt == nil {
		return
	}
	m.statesFor = coreAddress(listen, tlsEnable)
	refreshed := refreshCoreState(m.ctx, m.found, listen, tlsEnable, m.inspectClient)
	if slices.Equal(refreshed.Clients, m.found.Clients) && refreshed.Core == m.found.Core {
		return
	}
	m.found = refreshed
	if err := m.saveLocked(); err != nil {
		log.Printf("error: setup: saving %s: %v", m.statePath, err)
	}
}

func (m *setupManager) listening(listen string, tlsEnable bool) {
	m.mu.Lock()
	if m.scannedAt == nil {
		first := m.firstRun
		m.mu.Unlock()
		if first {
			m.triggerScan()
		}
		return
	}
	defer m.mu.Unlock()
	statesFor := coreAddress(listen, tlsEnable)
	if m.found.Core.Listen == listen && m.statesFor == statesFor {
		return
	}
	m.statesFor = statesFor
	refreshed := refreshCoreState(m.ctx, m.found, listen, tlsEnable, m.inspectClient)
	if slices.Equal(refreshed.Clients, m.found.Clients) && refreshed.Core == m.found.Core {
		return
	}
	m.found = refreshed
	if err := m.saveLocked(); err != nil {
		log.Printf("error: setup: saving %s: %v", m.statePath, err)
	}
}

func (m *setupManager) triggerScan() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return
	}
	if m.scanning {
		m.rescan = true
		return
	}
	m.scanning = true
	m.wg.Add(1)
	go m.runLoop()
}

func (m *setupManager) runLoop() {
	defer m.wg.Done()
	for {
		listen, tlsEnable := m.coreTarget()
		found := scanMachine(m.ctx, filepath.Dir(m.statePath), listen, tlsEnable, m.timeout, m.inspectClient)
		m.mu.Lock()
		if m.ctx.Err() != nil {
			m.scanning, m.rescan = false, false
			m.mu.Unlock()
			return
		}
		now := time.Now().UTC()
		refreshed := refreshCoreState(m.ctx, found, listen, tlsEnable, m.inspectClient)
		if m.ctx.Err() != nil {
			m.scanning, m.rescan = false, false
			m.mu.Unlock()
			return
		}
		m.found = refreshed
		m.scannedAt = &now
		m.statesFor = coreAddress(listen, tlsEnable)
		if err := m.saveLocked(); err != nil {
			log.Printf("error: setup: saving %s: %v", m.statePath, err)
		}
		if !m.rescan {
			m.scanning = false
			m.mu.Unlock()
			return
		}
		m.rescan = false
		m.mu.Unlock()
	}
}

func (m *setupManager) snapshot() (firstRun, scanning bool, scannedAt *time.Time, found management.SetupFound) {
	m.mu.Lock()
	firstRun, scanning = m.firstRun, m.scanning
	var at *time.Time
	if m.scannedAt != nil {
		t := *m.scannedAt
		at = &t
	}
	f := m.found
	f.Clients = slices.Clone(f.Clients)
	f.SignIns = slices.Clone(f.SignIns)
	f.Imports = slices.Clone(f.Imports)
	imported := maps.Clone(m.imported)
	m.mu.Unlock()
	for i, r := range f.Imports {
		if rec, ok := imported[importKey(r.Config)]; ok {
			f.Imports[i].LastImport = &rec
		}
	}
	return firstRun, scanning, at, f
}

func importKey(config string) string {
	p, err := server.ExpandHome(config)
	if err != nil {
		p = config
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func (m *setupManager) recordImport(config string, rec management.SetupLastImport) error {
	key := importKey(config)
	m.mu.Lock()
	defer m.mu.Unlock()
	next := maps.Clone(m.imported)
	if next == nil {
		next = map[string]management.SetupLastImport{}
	}
	next[key] = rec
	return saveSetupFieldLocked(m, &m.imported, next)
}

func (m *setupManager) stop() {
	m.cancel()
	m.mu.Lock()
	m.stopped = true
	m.mu.Unlock()
	m.wg.Wait()
}

func (c *Core) SetListenAddr(addr string) {
	if addr == "" {
		return
	}
	c.listenAddr.Store(addr)
	select {
	case c.agentToolsPoke <- struct{}{}:
	default:
	}
	if c.setup != nil {
		c.setup.listening(c.setupCoreTarget())
	}
}

func (c *Core) SetListenWanted(addr string) { c.listenWanted.Store(addr) }

func (c *Core) shownListen(bound string) string {
	wanted, _ := c.listenWanted.Load().(string)
	shown, _ := network.DisplayListen(wanted, bound)
	return shown
}

func (c *Core) liveImports(imports []management.SetupImport) {
	switched, key := c.switchedTo()
	env := c.cpaEnvironment()
	for i := range imports {
		im := &imports[i]
		path, err := server.ExpandHome(im.Config)
		if err != nil {
			continue
		}
		im.Running = nil
		if rs := cpa.Runners(env, path); len(rs) > 0 {
			r := rs[0]
			im.Running = &management.SetupRunning{PID: r.PID, Unit: r.Unit, System: r.System, App: r.App}
		}
		if switched != nil && importKey(im.Config) == key {
			im.Switched = switched
		}
	}
}

func (c *Core) setupCoreTarget() (string, bool) {
	cfg := c.Config()
	listen := cfg.Listen
	if bound, ok := c.listenAddr.Load().(string); ok && bound != "" {
		if chost, cport, err := net.SplitHostPort(listen); err == nil && (cport == "" || cport == "0") {
			if _, bport, err := net.SplitHostPort(bound); err == nil && bport != "" && bport != "0" {
				listen = net.JoinHostPort(chost, bport)
			}
		} else if listen == "" {
			listen = bound
		}
	}
	return listen, cfg.TLS.Enable
}

func (c *Core) staleClients() []management.StaleClient {
	if c.setup == nil {
		return nil
	}
	_, _, _, found := c.setup.snapshot()
	c.setup.markConnect(found.Clients)
	var stale []management.StaleClient
	if t3 := c.staleQuotaSource(); t3 != nil {
		stale = append(stale, *t3)
	}
	for _, cl := range found.Clients {
		if cl.State != management.ClientStateNeedsUpdate {
			continue
		}
		stale = append(stale, management.StaleClient{
			ID:               cl.ID,
			Name:             cl.Name,
			Config:           cl.Config,
			CanConnect:       cl.CanConnect,
			ConnectedByPluxy: cl.ConnectedByPluxy,
		})
	}
	return stale
}

func (c *Core) Setup(ctx context.Context) management.Setup {
	firstRun, scanning, scannedAt, found := c.setup.snapshot()
	c.liveImports(found.Imports)
	if scannedAt != nil {
		found.SignIns = scanSignIns(userHomeDir())
	}
	listen, _ := c.networkListen()
	if listen != "" {
		found.Core = setupCoreInfo(c.shownListen(listen))
	}
	c.setup.markConnect(found.Clients)
	regs := c.Registries(ctx)
	s := c.cur.Load()
	return management.Setup{
		FirstRun:   firstRun,
		Scanning:   scanning,
		ScannedAt:  scannedAt,
		Found:      found,
		Picks:      buildSetupPicks(regs, s.pkgs, found, c.setup.declinedSet()),
		Pools:      setupPools(s.Router.Accounts()),
		Registries: len(regs),

		UpdateCheck:      c.Config().Packages.UpdateCheck,
		UpdateCheckAsked: c.setup.updateCheckAnswered(),

		Skipped: c.setup.skippedSteps(),
	}
}

func (c *Core) SetUpdateCheck(on bool, check versionCheck) error {
	if c.Config().Packages.UpdateCheck != on {
		err := c.writeConfig("", check, fmt.Sprintf("setup: packages.update_check %v", on), c.edit(func(d *configdoc.Doc) error {
			return d.Set(configdoc.Bool(on), "packages", "update_check")
		}))
		if err != nil {
			return err
		}
	}
	return c.setup.answerUpdateCheck()
}

func (c *Core) StartSetupScan(ctx context.Context) management.Setup {
	c.setup.triggerScan()
	s := c.Setup(ctx)
	s.Scanning = true
	return s
}

var consentDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func checkSetupConsents(picks []string, consents []management.SetupConsent) error {
	seen := make(map[string]bool, len(consents))
	for i, cn := range consents {
		switch {
		case !slices.Contains(picks, cn.ID):
			return fmt.Errorf("consents[%d]: id %q is not one of picks", i, cn.ID)
		case seen[cn.ID]:
			return fmt.Errorf("consents[%d]: id %q has more than one consent", i, cn.ID)
		case !consentDigestPattern.MatchString(cn.ExpectSHA256):
			return fmt.Errorf("consents[%d] (%s): expect_sha256 must be 64 lowercase hex characters", i, cn.ID)
		case cn.Version != "" && !host.ValidVersion(cn.Version):
			return fmt.Errorf("consents[%d] (%s): version %q is not a valid version", i, cn.ID, cn.Version)
		}
		seen[cn.ID] = true
	}
	return nil
}

func (c *Core) ApplySetup(ctx context.Context, picks []string, allowUnverified bool, consents []management.SetupConsent) management.SetupApplyReply {
	if len(picks) > len(consents) {
		c.recordDeclinedPicks(ctx, picks)
	}
	results := make([]management.SetupApplyResult, 0, len(picks))
	for _, id := range picks {
		req := InstallRequest{ID: id, Enable: true, AllowUnverified: allowUnverified}
		if i := slices.IndexFunc(consents, func(cn management.SetupConsent) bool { return cn.ID == id }); i >= 0 {
			req.AllowUnverified, req.Version, req.ExpectSHA256 = true, consents[i].Version, consents[i].ExpectSHA256
		}
		if p, ok := c.cur.Load().pkgs[id]; ok && p.Enabled && c.homeOfPackage(id) != "" {
			v, _ := c.packageView(id)
			results = append(results, management.SetupApplyResult{ID: id, Status: management.SetupApplyDone, Package: &v})
			continue
		}
		v, err := c.installPackage(ctx, req, true)
		if err != nil {
			res := management.SetupApplyResult{
				ID:     id,
				Status: management.SetupApplyError,
				Error:  err.Error(),
			}
			var gate *packages.UnverifiedError
			if errors.As(err, &gate) {
				res.Status, res.Gate = management.SetupApplyUnverified, &gate.Gate
			}
			if v.ID != "" {
				res.Package = &v
			}
			results = append(results, res)
			continue
		}
		results = append(results, management.SetupApplyResult{
			ID:      id,
			Status:  management.SetupApplyDone,
			Package: &v,
		})
	}
	return management.SetupApplyReply{Results: results}
}

func (c *Core) recordDeclinedPicks(ctx context.Context, requested []string) {
	_, _, _, found := c.setup.snapshot()
	offered := buildSetupPicks(c.Registries(ctx), c.cur.Load().pkgs, found, c.setup.declinedSet())
	var passedOver []string
	if slices.ContainsFunc(offered, func(p management.SetupPick) bool {
		return p.Kind == packages.KindProvider && slices.Contains(requested, p.ID)
	}) {
		for _, p := range offered {
			if p.Kind == packages.KindProvider && p.Suggested && !p.Installed && !slices.Contains(requested, p.ID) {
				passedOver = append(passedOver, p.ID)
			}
		}
	}
	if err := c.setup.recordDeclined(passedOver, requested); err != nil {
		log.Printf("error: setup: saving %s: %v", c.setup.statePath, err)
	}
}

func setupPools(accounts []route.Account) []management.SetupPool {
	out := []management.SetupPool{}
	for _, p := range route.AccountPools(accounts) {
		out = append(out, management.SetupPool{Provider: p.Extension, Kind: p.Kind, Accounts: p.Accounts})
	}
	return out
}

func (c *Core) DoneSetup() (management.SetupDoneReply, error) {
	if err := c.setup.markDone(); err != nil {
		return management.SetupDoneReply{}, err
	}
	return management.SetupDoneReply{FirstRun: false}, nil
}

func (c *Core) handleSetup(m *server.Management) {
	m.Handle("GET /setup", func(w http.ResponseWriter, r *http.Request) {
		c.checkClientFiles(r.Context())
		respond.JSON(w, http.StatusOK, c.Setup(r.Context()))
	})
	m.Handle("POST /setup/scan", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.StartSetupScan(r.Context()))
	})
	m.Handle("POST /setup/apply", func(w http.ResponseWriter, r *http.Request) {
		var req management.SetupApplyRequest
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		if len(req.Picks) == 0 && req.UpdateCheck == nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "picks must name at least one package, or update_check must be given")
			return
		}
		if err := checkSetupConsents(req.Picks, req.Consents); err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		check := c.ifMatchCheck(r)
		if err := c.checkOnDisk(check); err != nil {
			c.writeChangeError(w, err)
			return
		}
		if req.UpdateCheck != nil {
			if err := c.SetUpdateCheck(*req.UpdateCheck, check); err != nil {
				c.writeChangeError(w, err)
				return
			}
		}
		reply := management.SetupApplyReply{Results: []management.SetupApplyResult{}}
		if len(req.Picks) > 0 {
			reply = c.ApplySetup(r.Context(), req.Picks, req.AllowUnverified, req.Consents)
		}
		if req.UpdateCheck != nil {
			on := c.Config().Packages.UpdateCheck
			reply.UpdateCheck = &on
		}
		respond.JSON(w, http.StatusOK, reply)
	})
	m.Handle("POST /setup/done", func(w http.ResponseWriter, r *http.Request) {
		reply, err := c.DoneSetup()
		if err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		respond.JSON(w, http.StatusOK, reply)
	})
	m.Handle("POST /setup/skip", func(w http.ResponseWriter, r *http.Request) {
		var req management.SetupSkipRequest
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		if !slices.Contains(management.SetupSteps, req.Step) {
			respond.Error(w, http.StatusBadRequest, "invalid_request",
				fmt.Sprintf("step %q is not a setup step; use one of: %s", req.Step, strings.Join(management.SetupSteps, ", ")))
			return
		}
		if err := c.setup.skipStep(req.Step); err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		respond.JSON(w, http.StatusOK, c.Setup(r.Context()))
	})
	m.Handle("GET /setup/clients/{id}/paste", func(w http.ResponseWriter, r *http.Request) {
		rawID := r.PathValue("id")
		id, ok := clientSnippetID(rawID)
		if !ok {
			respond.Error(w, http.StatusNotFound, "not_found",
				fmt.Sprintf("no settings to paste for coding tool %q (supported: %s)", rawID, strings.Join(ClientSnippetTools, ", ")))
			return
		}
		model, err := checkClientModel(r.URL.Query().Get("model"))
		if err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		if err := c.checkAskedModel(r.Context(), id, model); err != nil {
			c.writeChangeError(w, err)
			return
		}
		key := "<client-key>"
		if keyID := r.URL.Query().Get("key_id"); keyID != "" {
			keys := c.Config().ClientKeys
			i := slices.IndexFunc(keys, func(k string) bool { return c.keyView(k).ID == keyID })
			if i < 0 {
				respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no client key %q", keyID))
				return
			}
			v := c.keyView(keys[i])
			key = fmt.Sprintf("<client-key:%s (%s)>", v.ID, v.Masked)
		}
		listen, tlsEnable := c.setupCoreTarget()
		baseURL, err := server.LocalURL(listen, tlsEnable)
		if err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", "core's own address is not known: "+err.Error())
			return
		}
		if !server.FromThisMachine(r) {
			baseURL, err = server.ReachedURL(r)
			if err != nil {
				respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
				return
			}
		}
		if model == "" && connectable(id) && c.setup.hasRecord(id) {
			spec, _ := clientSpecByID(id)
			if _, read, err := c.readTool(r.Context(), id, spec.name, userHomeDir()); err == nil {
				model = checkedFileModel(read.fileModel(id))
			}
		}
		choice := c.clientModel(r.Context(), id, model)
		snip, _ := clientSnippet(id, baseURL, key, cmp.Or(choice.model, ModelPlaceholder), choice.names, choice.tiers)
		if server.FromThisMachine(r) {
			snip = clientSnippetIn(snip, c.toolEnv(), userHomeDir(), runtime.GOOS)
		}
		reply := management.ClientPaste{Tool: snip.Tool, Name: snip.Name, BaseURL: baseURL, Key: key, Note: snip.Note,
			Model: choice.model, Models: choice.names, ModelGroups: choice.groups}
		for _, f := range snip.Files {
			reply.Files = append(reply.Files, management.ClientPasteFile{Path: f.Path, Content: f.Content})
		}
		respond.JSON(w, http.StatusOK, reply)
	})
}

func buildSetupPicks(regs []management.Registry, installed packages.State, found management.SetupFound, declined map[string]bool) []management.SetupPick {
	byID := map[string]management.RegistryPackage{}
	var order []string
	for _, reg := range regs {
		for _, p := range reg.Packages {
			if !slices.Contains(p.Suggest, packages.SuggestSetup) {
				continue
			}
			if _, seen := byID[p.ID]; !seen {
				byID[p.ID] = p
				order = append(order, p.ID)
			}
		}
	}
	rank := map[string]int{}
	for i, id := range packages.SetupPickOrder {
		rank[id] = i
	}
	slices.SortFunc(order, func(a, b string) int {
		ra, oka := rank[a]
		rb, okb := rank[b]
		switch {
		case oka && okb:
			return cmp.Compare(ra, rb)
		case oka:
			return -1
		case okb:
			return 1
		}
		ka, kb := byID[a].Kind, byID[b].Kind
		if ka != kb {
			if ka == packages.KindProvider {
				return -1
			}
			if kb == packages.KindProvider {
				return 1
			}
		}
		return strings.Compare(a, b)
	})

	clientInstalled := map[string]string{}
	for _, c := range found.Clients {
		if c.Installed {
			clientInstalled[c.ID] = c.State
		}
	}
	signInProviders := map[string]bool{}
	for _, s := range found.SignIns {
		signInProviders[s.Provider] = true
	}

	picks := make([]management.SetupPick, 0, len(order))
	for _, id := range order {
		pkg := byID[id]
		_, isInstalled := installed[id]
		suggested, because := suggestPick(id, clientInstalled, signInProviders)
		passedOver := declined[id] && !isInstalled
		if passedOver {
			suggested, because = false, ""
		}
		picks = append(picks, management.SetupPick{
			ID:        pkg.ID,
			Kind:      pkg.Kind,
			Title:     pkg.Title,
			Summary:   pkg.Summary,
			Installed: isInstalled,
			Suggested: suggested,
			Because:   because,
			Declined:  passedOver,
		})
	}
	return picks
}

type setupSuggestion struct {
	pick, client, signIn, because string
	setsUp                        bool
}

var setupSuggestions = append([]setupSuggestion{
	{pick: "pluxy/claude", client: "claude-code", signIn: "pluxy/claude", because: "Claude Code is installed and signed in on this computer"},
	{pick: "pluxy/claude", client: "claude-code", because: "Claude Code is installed on this computer"},
	{pick: "pluxy/claude", signIn: "pluxy/claude", because: "Claude Code is signed in on this computer"},
	{pick: "pluxy/codex", client: "codex", signIn: "pluxy/codex", because: "Codex is installed and signed in on this computer"},
	{pick: "pluxy/codex", client: "codex", because: "Codex is installed on this computer"},
	{pick: "pluxy/codex", signIn: "pluxy/codex", because: "Codex is signed in on this computer"},
}, addOnSuggestions()...)

func addOnSuggestions() []setupSuggestion {
	var out []setupSuggestion
	for _, spec := range clientSpecs {
		if pkg, ok := clientPackages[spec.id]; ok {
			out = append(out, setupSuggestion{pick: pkg, client: spec.id, because: spec.name + " is installed on this computer", setsUp: true})
		}
	}
	return out
}

func suggestPick(id string, clients map[string]string, signIns map[string]bool) (bool, string) {
	for _, r := range setupSuggestions {
		state, installed := clients[r.client]
		if r.pick != id || r.client != "" && !installed || r.signIn != "" && !signIns[r.signIn] {
			continue
		}
		if r.setsUp && state == management.ClientStateRefused {
			continue
		}
		return true, r.because
	}
	return false, ""
}

func userHomeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func setupCoreInfo(listen string) management.SetupCore {
	return management.SetupCore{
		Listen:               listen,
		ReachableFromNetwork: isReachableFromNetwork(listen),
		OS:                   runtime.GOOS,
	}
}

func isReachableFromNetwork(listen string) bool {
	if listen == "" {
		return false
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		host = listen
	}
	return !thismachine.IsLoopback(strings.TrimSpace(host))
}

func coreAddress(listen string, tlsEnable bool) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	if host == "" {
		host = "0.0.0.0"
	}
	scheme := "http"
	if tlsEnable {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

type clientInspector func(ctx context.Context, spec clientProbeSpec, home, coreURL string) toolReading

func (m *setupManager) env() toolenv.Env {
	if m.toolEnv == nil {
		return toolenv.New(nil)
	}
	return m.toolEnv()
}

func (m *setupManager) inspectClient(ctx context.Context, spec clientProbeSpec, home, coreURL string) toolReading {
	env := m.env()
	switch {
	case spec.badFolder(env, home):
		return toolReading{config: spec.display, state: stateRefused}
	case m.inspectAddon == nil:
		return toolReading{config: spec.shown(env, home), state: stateNotConfigured}
	}
	return m.inspectAddon(ctx, spec, home, coreURL)
}

func refreshCoreState(ctx context.Context, found management.SetupFound, listen string, tlsEnable bool, inspect clientInspector) management.SetupFound {
	found.Core = setupCoreInfo(listen)
	home := userHomeDir()
	coreURL := coreAddress(listen, tlsEnable)
	found.Clients = slices.Clone(found.Clients)
	for i := range found.Clients {
		c := &found.Clients[i]
		if spec, ok := clientSpecByID(c.ID); ok {
			inspect(ctx, spec, home, coreURL).writeTo(c)
		}
	}
	return found
}

func clientSpecByID(id string) (clientProbeSpec, bool) {
	i := slices.IndexFunc(clientSpecs, func(s clientProbeSpec) bool { return s.id == id })
	if i < 0 {
		return clientProbeSpec{}, false
	}
	return clientSpecs[i], true
}

type clientProbeSpec struct {
	id        string
	name      string
	program   string
	paths     func(home string) []string
	apps      func(home string) []string
	noVersion bool
	display   string
	file      string
}

func (s clientProbeSpec) shown(env toolenv.Env, home string) string {
	if s.file == "" {
		return s.display
	}
	folder, err := toolenv.Folder(s.id, env, home, runtime.GOOS)
	if err != nil {
		return s.display
	}
	return homePath(home, clientConfigPath(folder, s.file))
}

func (s clientProbeSpec) badFolder(env toolenv.Env, home string) bool {
	if s.file == "" {
		return false
	}
	_, err := toolenv.Folder(s.id, env, home, runtime.GOOS)
	return err != nil
}

var clientSpecs = []clientProbeSpec{
	{
		id:      "claude-code",
		name:    "Claude Code",
		program: "claude",
		paths: func(home string) []string {
			exe := exeName("claude")
			return []string{
				filepath.Join(home, ".local", "bin", exe),
				filepath.Join(home, ".claude", "local", exe),
			}
		},
		display: displayPath("~/.claude/settings.json"),
		file:    "settings.json",
	},
	{
		id:      "codex",
		name:    "Codex",
		program: "codex",
		paths: func(home string) []string {
			return []string{filepath.Join(home, ".local", "bin", exeName("codex"))}
		},
		display: displayPath("~/.codex/config.toml"),
		file:    "config.toml",
	},
	{
		id:      "opencode",
		name:    "OpenCode",
		program: "opencode",
		paths: func(home string) []string {
			return []string{filepath.Join(home, ".opencode", "bin", exeName("opencode"))}
		},
		display: displayPath("~/.config/opencode/opencode.jsonc"),
		file:    "opencode.jsonc",
	},
	{
		id:      "pi",
		name:    "Pi",
		program: "pi",
		paths: func(home string) []string {
			if runtime.GOOS == "windows" {
				return nil
			}
			return []string{
				filepath.Join(home, ".pi", "agent", "bin", "pi"),
				filepath.Join(home, ".local", "bin", "pi"),
			}
		},
		display: displayPath("~/.pi/agent/pluxy.json"),
		file:    piConfigFile,
	},
	{
		id:      "omp",
		name:    "Oh My Pi",
		program: "omp",
		paths: func(home string) []string {
			exe := exeName("omp")
			paths := []string{filepath.Join(home, ".bun", "bin", exe)}
			if runtime.GOOS != "windows" {
				paths = append(paths, filepath.Join(home, ".local", "bin", exe))
			} else if local := os.Getenv("LOCALAPPDATA"); local != "" && filepath.IsAbs(local) {
				paths = append(paths, filepath.Join(local, "omp", exe))
			}
			return paths
		},
		display: displayPath("~/.omp/agent/models.yml"),
		file:    "models.yml",
	},
	{
		id:        "claude-desktop",
		name:      "Claude Desktop",
		program:   "claude-desktop",
		paths:     func(string) []string { return nil },
		apps:      func(home string) []string { return claudeDesktopApps(runtime.GOOS, home, os.Getenv("LOCALAPPDATA")) },
		noVersion: true,
		display:   claudeDesktopConfigDisplay(runtime.GOOS),
	},
	{
		id:      "grok-build",
		name:    "Grok Build",
		program: "grok",
		paths:   func(home string) []string { return grokPaths(runtime.GOOS, home) },
		display: displayPath("~/.grok/config.toml"),
		file:    "config.toml",
	},
	{
		id:      "hermes",
		name:    "Hermes Agent",
		program: "hermes",
		paths:   func(home string) []string { return hermesPaths(runtime.GOOS, home, os.Getenv("LOCALAPPDATA")) },
		display: hermesConfigDisplay(runtime.GOOS),
		file:    "config.yaml",
	},
	{
		id:      "gemini-cli",
		name:    "Gemini CLI",
		program: "gemini",
		paths:   func(home string) []string { return homeBinPaths(runtime.GOOS, home, "gemini") },
		display: displayPath("~/.gemini/.env"),
		file:    ".env",
	},
	{
		id:      "aider",
		name:    "Aider",
		program: "aider",
		paths:   func(home string) []string { return homeBinPaths(runtime.GOOS, home, "aider") },
		display: displayPath("~/.aider.conf.yml"),
	},
	{
		id:      "crush",
		name:    "Crush",
		program: "crush",
		paths:   func(home string) []string { return homeBinPaths(runtime.GOOS, home, "crush") },
		display: displayPath("~/.config/crush/crush.json"),
		file:    "crush.json",
	},
	{
		id:      "kilo",
		name:    "Kilo CLI",
		program: "kilo",
		paths:   func(home string) []string { return homeBinPaths(runtime.GOOS, home, "kilo") },
		display: displayPath("~/.config/kilo/kilo.jsonc"),
		file:    "kilo.jsonc",
	},
}

func homeBinPaths(goos, home, name string) []string {
	if home == "" {
		return nil
	}
	if goos == "windows" {
		name += ".exe"
	}
	return []string{filepath.Join(home, ".local", "bin", name)}
}

func claudeDesktopApps(goos, home, localAppData string) []string {
	switch goos {
	case "darwin":
		if home == "" {
			return nil
		}
		return []string{
			filepath.Join("/Applications", "Claude.app"),
			filepath.Join(home, "Applications", "Claude.app"),
		}
	case "windows":
		local := strings.TrimSpace(localAppData)
		if !filepath.IsAbs(local) {
			if home == "" {
				return nil
			}
			local = filepath.Join(home, "AppData", "Local")
		}
		return []string{
			filepath.Join(local, "Claude-3p"),
			filepath.Join(local, "Packages", "Claude_pzs8sxrjxfjjc"),
			filepath.Join(local, "AnthropicClaude"),
		}
	}
	return nil
}

func claudeDesktopConfigDisplay(goos string) string {
	return claudeDesktopDisplay(goos, "claude_desktop_config.json")
}

func grokPaths(goos, home string) []string {
	if home == "" {
		return nil
	}
	name := "grok"
	if goos == "windows" {
		name += ".exe"
	}
	return []string{filepath.Join(home, ".grok", "bin", name)}
}

func hermesPaths(goos, home, localAppData string) []string {
	if goos != "windows" {
		if home == "" {
			return nil
		}
		return []string{filepath.Join(home, ".local", "bin", "hermes")}
	}
	local := strings.TrimSpace(localAppData)
	if !filepath.IsAbs(local) {
		if home == "" {
			return nil
		}
		local = filepath.Join(home, "AppData", "Local")
	}
	return []string{filepath.Join(local, "hermes", "bin", "hermes.exe")}
}

func hermesConfigDisplay(goos string) string {
	if goos == "windows" {
		return `%LOCALAPPDATA%\hermes\config.yaml`
	}
	return "~/.hermes/config.yaml"
}

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func scanMachine(ctx context.Context, scratch, listen string, tlsEnable bool, timeout time.Duration, inspect clientInspector) management.SetupFound {
	home := userHomeDir()
	coreURL := coreAddress(listen, tlsEnable)
	clients := make([]management.SetupClient, len(clientSpecs))

	var wg sync.WaitGroup
	for i, spec := range clientSpecs {
		wg.Go(func() {
			var installed bool
			var version string
			if prog := findProgram(spec.program, spec.paths(home)); prog != "" {
				installed = true
				if !spec.noVersion {
					version = probeVersion(ctx, prog, scratch, timeout)
				}
			} else if spec.apps != nil {
				installed = slices.ContainsFunc(spec.apps(home), isDir)
			}
			clients[i] = management.SetupClient{ID: spec.id, Name: spec.name, Installed: installed, Version: version}
			inspect(ctx, spec, home, coreURL).writeTo(&clients[i])
		})
	}
	wg.Wait()

	return management.SetupFound{
		Clients: clients,
		SignIns: scanSignIns(home),
		Imports: scanImports(home),
		Core:    setupCoreInfo(listen),
	}
}

var systemToolFolders = func() []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return []string{"/opt/homebrew/bin", "/usr/local/bin"}
}

func findProgram(name string, knownPaths []string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, p := range knownPaths {
		if isExecutableFile(p) {
			return p
		}
	}
	for _, dir := range systemToolFolders() {
		if p := filepath.Join(dir, exeName(name)); isExecutableFile(p) {
			return p
		}
	}
	return ""
}

func withSystemToolFolders(env []string) []string {
	dirs := slices.DeleteFunc(systemToolFolders(), func(d string) bool { return !isDir(d) })
	if len(dirs) == 0 {
		return env
	}
	out := slices.Clone(env)
	for i, kv := range out {
		if k, v, _ := strings.Cut(kv, "="); k == "PATH" {
			have := filepath.SplitList(v)
			for _, d := range dirs {
				if !slices.Contains(have, d) {
					have = append(have, d)
				}
			}
			out[i] = "PATH=" + strings.Join(have, string(os.PathListSeparator))
			return out
		}
	}
	return append(out, "PATH="+strings.Join(dirs, string(os.PathListSeparator)))
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isExecutableFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}

var versionPattern = regexp.MustCompile(`\bv?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?)\b`)

func probeVersion(ctx context.Context, program, scratch string, timeout time.Duration) string {
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		log.Printf("setup: %v", err)
		return ""
	}
	dir, err := os.MkdirTemp(scratch, ".probe-")
	if err != nil {
		log.Printf("setup: %v", err)
		return ""
	}
	defer os.RemoveAll(dir)

	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(pctx, program, "--version")
	cmd.Dir = dir
	cmd.Env = probeEnv(withSystemToolFolders(os.Environ()), dir)
	cmd.WaitDelay = 200 * time.Millisecond
	configureProbeCmd(cmd)

	var out bytes.Buffer
	lw := &limitedBuffer{buf: &out, limit: maxSetupProbeBytes}
	cmd.Stdout = lw
	cmd.Stderr = lw
	if err := cmd.Run(); err != nil {
		return ""
	}
	return parseVersionOutput(out.String())
}

func probeEnv(env []string, dir string) []string {
	set := []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME",
		"XDG_STATE_HOME", "XDG_CACHE_HOME", "CODEX_HOME", "TMPDIR", "TMP", "TEMP"}
	out := make([]string, 0, len(env)+len(set)+1)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		k = strings.ToUpper(k)
		if slices.Contains(set, k) || strings.HasPrefix(k, "XDG_") && strings.HasSuffix(k, "_HOME") {
			continue
		}
		out = append(out, kv)
	}
	for _, k := range set {
		out = append(out, k+"="+dir)
	}
	return append(out, "MISE_OFFLINE=1")
}

type limitedBuffer struct {
	buf   *bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	rem := l.limit - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = l.buf.Write(p[:rem])
		} else {
			_, _ = l.buf.Write(p)
		}
	}
	return len(p), nil
}

func parseVersionOutput(out string) string {
	if m := versionPattern.FindStringSubmatch(out); len(m) >= 2 {
		return m[1]
	}
	return ""
}

var scanProcRoot string

func scanImports(home string) []management.SetupImport {
	out := []management.SetupImport{}
	if home == "" {
		return out
	}
	for _, f := range cpa.Find(cpa.Env{Home: home, Proc: scanProcRoot, UID: os.Getuid()}) {
		im := management.SetupImport{
			Kind:     "cliproxyapi",
			Config:   shortenHome(f.Config, home),
			AuthDir:  shortenHome(f.AuthDir, home),
			Accounts: cpaAccounts(f.Config, f.AuthDir),
			Address:  f.Address,
		}
		if r := f.Runner; r != nil {
			im.Running = &management.SetupRunning{PID: r.PID, Unit: r.Unit, System: r.System, App: r.App}
		}
		out = append(out, im)
	}
	return out
}

func cpaAccounts(config, authDir string) int {
	n, opts := 0, legacy.DefaultImportOptions
	if b, err := readImportConfig(config); err == nil {
		if res, err := legacy.ImportConfig(b, filepath.Dir(config)); err == nil {
			n, opts = len(res.Accounts), res.Import
		}
	}
	if files, _, err := legacy.ReadAuthDir(authDir, opts, time.Now()); err == nil {
		n += len(files)
	}
	return n
}

func shortenHome(path, home string) string {
	if short, ok := underHome(path, home); ok {
		return short
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		if short, ok := underHome(path, resolved); ok {
			return short
		}
	}
	return path
}

func underHome(path, home string) (string, bool) {
	if path == home {
		return "~", true
	}
	rest, ok := strings.CutPrefix(path, home+string(filepath.Separator))
	return "~/" + filepath.ToSlash(rest), ok
}
