package core

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/catalogue"
	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/internal/cpa"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/daycount"
	"github.com/stdotwork/pluxy/internal/events"
	"github.com/stdotwork/pluxy/internal/extconfig"
	"github.com/stdotwork/pluxy/internal/hooks"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/logfile"
	"github.com/stdotwork/pluxy/internal/network"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/proxyurl"
	"github.com/stdotwork/pluxy/internal/quotastore"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/rules"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/upheader"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/payload"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const faultWait = 3 * time.Second

type Options struct {
	ConfigPath string
	SafeMode   bool
	Host       host.Options
	Logs       *logfile.Files
	Bundled    string

	BundledDigest string

	Events *events.Bus

	Program     string
	ProgramFile os.FileInfo
}

type Revision = management.Revision

type snapshot struct {
	server.Generation
	routingRevision   link.RoutingRevision
	revision          uint64
	hash              string
	fileTLS           server.TLSFiles
	fileListen        string
	pagesFollowListen bool
	exts              map[string]*host.Managed
	loaded            map[string]string
	offInfo           map[string]*host.Checked
	themes            []packageTheme
	pkgs              packages.State
	failed            map[string]string
	pprof             *pprofListener
	rules             []packageRules
	hooks             []packageHooks
	pieces            []packagePieces
	routers           []packageRouters
	commands          []packageCommands
	routedAt          time.Time
	errorSecrets      *errorSecrets
}

type packageHooks struct {
	g   *host.Managed
	pkg *hooks.Package
}

type packageRules struct {
	id, fingerprint string
	set             *rules.Set
}

type Core struct {
	opts           Options
	started        time.Time
	quotaViews     quotaViews
	served         atomic.Pointer[server.Management]
	coreID         string
	home           *link.Home
	lender         *lender
	shared         *server.SharedKeys
	overlay        atomic.Pointer[homeOverlay]
	homeApply      chan struct{}
	homeSettingsMu sync.Mutex
	lentProviders  *lentProviders
	homeBound      *homeBound
	leaseWakeMu    sync.Mutex
	leaseWake      *time.Timer
	usageNoticeMu  sync.Mutex
	usageNotice    *time.Timer
	usageNoticed   time.Time
	node           *link.Node
	network        network.Methods
	state          *route.State
	creds          *cred.Manager
	resetting      sync.Map
	pkgDir         string
	registryClient *http.Client

	settings        *extconfig.Store
	settingsMu      sync.Mutex
	settingsRevs    sync.Map
	settingsRead    func()
	swapped         func()
	pagesPort       atomic.Int64
	listenAddr      atomic.Value
	listenWanted    atomic.Value
	agentToolsPoke  chan struct{}
	toolUpdatePoke  chan struct{}
	setup           *setupManager
	stopAsked       chan struct{}
	stopOnce        sync.Once
	restartAsked    chan struct{}
	restartOnce     sync.Once
	canRestart      atomic.Bool
	computerStart   atomic.Pointer[computerStart]
	inheritedListen atomic.Bool

	switchMu  sync.Mutex
	listeners Listeners
	takenMu   sync.Mutex
	taken     map[string]string
	cpaEnv    func() cpa.Env
	cpaCtl    cpaControl

	redactor  *configdoc.Redactor
	keyIDs    *configdoc.Redactor
	requests  *server.Requests
	logWriter *server.LogWriter

	checks  *checks
	checked *checkedStore
	lists   stateFile
	off     *turnedOff
	tags    *accountTags

	routing  *routing
	bindings *bindings

	commandSlots commandSlots
	gateUploads  atomic.Int32
	gateClones   atomic.Int32

	spending     spending
	alerts       alertStore
	usage        *usage.Store
	logs         *logfile.Files
	themes       *themeStore
	appearance   *appearanceStore
	history      *configHistory
	catalogue    *catalogue.Catalogue
	catalogueNow func() time.Time
	catalogueDue chan struct{}
	addressesDue chan struct{}

	staged      stagedKey
	keyNow      func() time.Time
	keys        *server.KeyCheck
	localKey    string
	clearWarned [sha256.Size]byte

	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
	reloadWG sync.WaitGroup
	bgMu     sync.Mutex
	bgClosed bool

	accounts       sync.Mutex
	quotaProviders map[string]string
	quotaSince     map[string]time.Time

	reloading sync.Mutex
	stopped   bool
	cur       atomic.Pointer[snapshot]
	shaping   atomic.Pointer[snapshot]
	initial   packages.State

	pkgOps sync.Mutex

	mu         sync.Mutex
	lateNotes  lateNotices
	desired    Revision
	active     Revision
	draining   []*host.Managed
	retired    []packages.Installed
	installing map[string]bool

	described   sync.Map
	upkeep      *upkeep
	self        *selfUpdater
	builtFollow chan struct{}
	signedTimes *packages.SignedTimes

	events       *events.Bus
	calls        *hostCalls
	views        packageViews
	accountViews accountViews

	counts       *daycount.Store
	quotas       *quotastore.Store
	pieces       *pieceCache
	pieceData    pieceData
	pieceTimeout time.Duration
	pieceViews   pieceViews
	suggest      suggestCache
	moved        movedState
}

func Start(opts Options) (*Core, error) {
	opts.Host.SettingsSecrets = configdoc.SettingsSecrets
	bgCtx, bgCancel := context.WithCancel(context.Background())
	c := &Core{opts: opts, started: time.Now(), state: route.NewState(), redactor: configdoc.NewRedactor(), requests: server.NewRequests(), logWriter: &server.LogWriter{}, checks: newChecks(StateDir(opts.ConfigPath)),
		bgCtx: bgCtx, bgCancel: bgCancel, agentToolsPoke: make(chan struct{}, 1), toolUpdatePoke: make(chan struct{}, 1), catalogueNow: time.Now, catalogueDue: make(chan struct{}, 1), addressesDue: make(chan struct{}, 1), keyNow: time.Now, events: cmp.Or(opts.Events, events.New()), views: packageViews{poke: make(chan struct{}, 1)},
		accountViews: accountViews{poke: make(chan struct{}, 1)}, moved: movedState{poke: make(chan struct{}, 1)}, pieces: newPieceCache(), pieceData: hostPieceData, pieceViews: newPieceViews(),
		keys: server.NewKeyCheck(), shared: &server.SharedKeys{}, homeApply: make(chan struct{}, 1), localKey: newKey(), stopAsked: make(chan struct{}), restartAsked: make(chan struct{})}
	c.lender = newLender(c)
	c.lentProviders = newLentProviders(c)
	c.homeBound = newHomeBound(c)
	c.loadPublicKey()
	c.opts.Host.HideConfigKeys = func(ev llm.Event) llm.Event {
		if s := c.cur.Load(); s != nil {
			return s.errorSecrets.clean(ev)
		}
		return ev
	}
	c.opts.Host.ProxyURL = func() string {
		if s := c.cur.Load(); s != nil {
			return s.Config.ProxyURL
		}
		return ""
	}
	c.opts.Host.Timeouts = func() *protocol.Timeouts {
		if s := c.cur.Load(); s != nil {
			return s.Config.Routing.Timeouts
		}
		return nil
	}
	c.opts.Host.Settings = c.programSettings
	c.opts.Host.StateChanged = func() {
		c.pokePackageEvents()
		c.pokeRollbacks()
		c.state.Wake()
	}
	c.opts.Host.Payload = func() *payload.Rules {
		if s := c.cur.Load(); s != nil {
			return s.Config.Payload
		}
		return nil
	}
	cfg, err := server.LoadConfig(opts.ConfigPath)
	if err != nil {
		bgCancel()
		return nil, &ConfigError{c.scrubbed(err)}
	}
	keyIDs, err := configdoc.LoadKeyID(filepath.Join(StateDir(opts.ConfigPath), "key-id.key"))
	if err != nil {
		bgCancel()
		return nil, c.scrubbed(err)
	}
	c.keyIDs = keyIDs
	u := cfg.Usage
	c.usage, err = usage.Open(usage.Options{
		Dir:       UsageDir(opts.ConfigPath),
		MaxEvents: u.MaxEvents,
		MaxAge:    time.Duration(u.MaxAgeMS) * time.Millisecond,
		KeepDays:  u.KeepDays,
	})
	if err != nil {
		bgCancel()
		return nil, c.scrubbed(err)
	}
	if c.logs = opts.Logs; c.logs == nil {
		c.logs = logfile.New(LogsDir(opts.ConfigPath))
	}
	c.themes = newThemeStore(filepath.Join(StateDir(opts.ConfigPath), "themes"))
	c.appearance = newAppearanceStore(StateDir(opts.ConfigPath))
	c.history = openConfigHistory(StateDir(opts.ConfigPath))
	c.themes.packaged = func() []packageTheme {
		if s := c.cur.Load(); s != nil {
			return s.themes
		}
		return nil
	}
	c.catalogue = catalogue.New(catalogue.Options{
		StatePath: filepath.Join(StateDir(opts.ConfigPath), "catalogue.json"),
		Declared:  c.declaredCatalogueKeys,
	})
	c.counts = daycount.Open(daycount.Options{Path: filepath.Join(StateDir(opts.ConfigPath), countersFileName), Changed: c.counterChanged})
	c.checked = newCheckedStore(StateDir(opts.ConfigPath))
	c.off = newTurnedOff(StateDir(opts.ConfigPath))
	c.tags = newAccountTags(StateDir(opts.ConfigPath))
	c.lists = newListsFile(StateDir(opts.ConfigPath))
	c.bindings = openBindings(StateDir(opts.ConfigPath))
	c.upkeep = newUpkeep(StateDir(opts.ConfigPath))
	c.self = newSelfUpdater(StateDir(opts.ConfigPath), opts.Program)
	c.signedTimes = newSignedTimes(StateDir(opts.ConfigPath))
	c.pkgDir = cfg.Packages.Dir
	c.settings = extconfig.NewStore(filepath.Join(c.pkgDir, ".settings"))
	c.calls = newHostCalls(c)
	c.requests.OnUploadLinkFull(c.uploadLinkFull)
	c.opts.Host.Host = c.calls
	c.opts.Host.ReplyQuota = c.replyQuota
	c.quotas = quotastore.Open(quotastore.Options{Dir: StateDir(c.opts.ConfigPath)})
	if c.initial, err = c.loadPackages(); err != nil {
		_ = c.usage.Close()
		bgCancel()
		return nil, err
	}
	c.initRouting()
	if err := c.spending.open(StateDir(opts.ConfigPath)); err != nil {
		_ = c.usage.Close()
		bgCancel()
		return nil, err
	}
	c.openLink()
	if err := c.reload(true, "start"); err != nil {
		bgCancel()
		c.checks.stop()
		if c.creds != nil {
			c.creds.Close()
		}
		_ = c.usage.Close()
		return nil, err
	}
	c.noteStartKeyNotices(c.cur.Load())
	c.writeLocalKey()
	start := c.cur.Load()
	inUse := len(start.pkgs) > 0 || len(start.Config.Accounts()) > 0 || len(c.creds.Records()) > 0 || len(c.creds.Broken()) > 0
	c.setup = newSetupManager(filepath.Join(StateDir(opts.ConfigPath), setupFileName), c.setupCoreTarget, inUse)
	c.setup.onRecord = c.lender.poke
	c.setup.onClients = c.node.SetToolStatus
	c.node.SetToolStatus(c.setup.found.Clients)
	c.setup.inspectAddon = c.inspectAddon
	c.setup.toolEnv = c.toolEnv
	c.cpaCtl = systemCPA{}
	c.startPackageEvents()
	c.startPieceEvents()
	c.startAccountEvents()
	c.watchClientFiles()
	c.startUpkeep()
	c.startSelfUpdate()
	c.startFollowingBuild()
	c.creds.OnChange(c.accountsChanged)
	snap := c.cur.Load()
	c.wakeForLeases(snap.routedAt)
	c.creds.OnCredentialChange(c.credentialChanged)
	c.startModelRefresh()
	c.startRouting()
	c.startMigrations()
	c.startMovedSettings()
	c.startNetwork()
	c.startLink()
	c.startAlerts()
	c.publishCoreStarted(management.CoreStartReasonStart)
	return c, nil
}

func configSecrets(cfg *server.Config, localKey string, shape func(extension string) *protocol.CredentialShape) []*protocol.Credential {
	var cs []*protocol.Credential
	for _, k := range []string{localKey, cfg.ManagementKey} {
		if k != "" && !server.IsKeyHash(k) {
			cs = append(cs, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: k})
		}
	}
	for _, k := range slices.Concat(cfg.ClientKeys, cfg.QuotaKeys, cfg.AgentKeys) {
		cs = append(cs, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: k})
	}
	for _, f := range proxyurl.Password(cfg.ProxyURL) {
		cs = append(cs, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: f})
	}
	for _, a := range cfg.Accounts() {
		cs = append(cs, shape(a.Extension).WithoutPublic(a.Credential))
		for _, f := range proxyurl.Password(a.ProxyURL) {
			cs = append(cs, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: f})
		}
		for _, v := range upheader.Forms(a.Headers) {
			cs = append(cs, &protocol.Credential{Kind: "header", APIKey: v})
		}
		for _, s := range configdoc.SettingsSecrets(a.Settings) {
			cs = append(cs, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: s})
		}
	}
	return cs
}

func configDir(configPath string) string {
	dir := filepath.Dir(configPath)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return dir
}

func LogsDir(configPath string) string {
	return filepath.Join(configDir(configPath), "logs")
}

func UsageDir(configPath string) string {
	return filepath.Join(configDir(configPath), "usage")
}

func StateDir(configPath string) string {
	return filepath.Join(configDir(configPath), "state")
}

func (c *Core) Events() *events.Bus { return c.events }

func (c *Core) Config() *server.Config { return c.cur.Load().Config }

func (c *Core) Acquire() (*server.Generation, func()) {
	s, release := c.acquire()
	return &s.Generation, release
}

func (c *Core) acquire() (*snapshot, func()) {
	for {
		s := c.cur.Load()
		held := make([]*host.Managed, 0, len(s.exts))
		ok := true
		for _, g := range s.exts {
			if !g.Acquire() {
				ok = false
				break
			}
			held = append(held, g)
		}
		release := func() {
			for _, g := range held {
				g.Release()
			}
		}
		if ok {
			return s, release
		}
		release()
		if c.cur.Load() == s {
			return s, func() {}
		}
	}
}

func (c *Core) lease(id string) (*host.Managed, func()) {
	for {
		s := c.cur.Load()
		if s == nil || s.exts[id] == nil {
			return nil, nil
		}
		g := s.exts[id]
		if g.Acquire() {
			return g, g.Release
		}
		if c.cur.Load() == s {
			return nil, nil
		}
	}
}

func (c *Core) Reload(why string) error {
	if err := c.reload(true, why); err != nil {
		return err
	}
	c.publishCoreStarted(management.CoreStartReasonReload)
	return nil
}

var errStopping = errors.New("core is stopping")

func (c *Core) reload(force bool, why string) error {
	c.reloading.Lock()
	defer c.reloading.Unlock()
	c.hashKeyInFile()
	who := "file"
	if why == "start" {
		who = "start"
	}
	return c.loadConfig(who, force, why)
}

func (c *Core) loadConfig(who string, force bool, why string) error {
	if c.stopped {
		return errStopping
	}
	b, err := private.ReadFile(c.opts.ConfigPath)
	switch {
	case err == nil && len(bytes.TrimSpace(b)) == 0:
		if !force {
			return nil
		}
		b, err = nil, errors.New("config file is empty")
	case !force && errors.Is(err, os.ErrNotExist):
		return nil
	}
	hash := ""
	if err == nil {
		hash = fileHash(b)
	}
	c.mu.Lock()
	seen := c.desired
	c.mu.Unlock()
	if !force && hash == seen.Hash {
		return nil
	}
	if err == nil {
		err = c.activate(proposal{who: who, why: why, content: b, pkgs: c.packageState()})
	}
	if err == nil {
		return nil
	}
	err = c.scrubbed(err, b)
	failed := Revision{Revision: seen.Revision + 1, Hash: hash, At: time.Now(), Error: err.Error()}
	c.mu.Lock()
	c.desired = failed
	c.mu.Unlock()
	if prev := c.cur.Load(); prev != nil {
		log.Printf("error: config revision %d (%s) not applied; revision %d stays active: %v", failed.Revision, why, prev.revision, err)
	}
	return err
}

func (c *Core) changePackages(why string, change func(packages.State), strict map[string]bool) error {
	if c.stopped {
		return errStopping
	}
	b, err := private.ReadFile(c.opts.ConfigPath)
	if err == nil && len(bytes.TrimSpace(b)) == 0 {
		err = errors.New("config file is empty")
	}
	if err == nil {
		pkgs := c.packageState().Clone()
		change(pkgs)
		err = c.activate(proposal{why: why, content: b, pkgs: pkgs, strict: strict, save: func(_, _ *snapshot) error {
			if err := packages.SaveState(c.pkgDir, pkgs); err != nil {
				return fmt.Errorf("saving the package record: %w", err)
			}
			return nil
		}})
	}
	if err != nil {
		err = c.scrubbed(err, b)
		log.Printf("error: package change (%s) refused; the active revision stays: %v", why, err)
	}
	return err
}

func (c *Core) editConfig(who, why string, edit func([]byte) ([]byte, error), verify []preparedCheck) error {
	if c.stopped {
		return errStopping
	}
	before, err := private.ReadFile(c.opts.ConfigPath)
	if err != nil {
		return fmt.Errorf("reading the config file: %w", err)
	}
	after, err := edit(before)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(after)) == 0 {
		err = errors.New("config file is empty")
	} else {
		err = c.activate(proposal{who: who, why: why, content: after, pkgs: c.packageState(), save: func(prev, next *snapshot) error {
			for _, check := range verify {
				if err := check(prev.Config, next.Config); err != nil {
					return err
				}
			}
			if err := c.checkGlobalProxyMove(prev, next); err != nil {
				return err
			}
			switch err := writeConfigIfUnchanged(c.opts.ConfigPath, before, after); {
			case errors.Is(err, errFileChanged):
				return &editError{http.StatusConflict, "conflict", "the config file changed while the change was prepared; try again"}
			case err != nil:
				return fmt.Errorf("%w: %w", errWriteConfig, err)
			}
			return nil
		}})
	}
	if err != nil {
		log.Printf("error: config change (%s) refused; the config file and the active revision stay: %s", why, c.scrub(err.Error(), before, after))
	}
	return err
}

type proposal struct {
	who, why string
	content  []byte
	pkgs     packages.State
	strict   map[string]bool
	save     func(prev, next *snapshot) error
}

func (c *Core) packageState() packages.State {
	if cur := c.cur.Load(); cur != nil {
		return cur.pkgs
	}
	return c.initial
}

func (c *Core) activate(p proposal) (err error) {
	prev, hash := c.cur.Load(), fileHash(p.content)
	c.mu.Lock()
	seen := c.desired
	rev := seen.Revision + 1
	c.desired = Revision{Revision: rev, Hash: hash, At: time.Now()}
	c.mu.Unlock()
	next, err := c.prepare(rev, hash, p.content, prev, p.pkgs, p.strict)
	if err == nil && p.save != nil {
		if err = p.save(prev, next); err != nil {
			c.discard(next, prev)
		}
	}
	if err != nil {
		c.mu.Lock()
		c.desired = seen
		c.mu.Unlock()
		return err
	}
	c.publish(next, prev, hash)
	c.shareSettings()
	c.publishConfigChange(next, prev, p.why)
	if prev != nil && next.routingRevision != 0 && next.routingRevision != prev.routingRevision {
		c.node.RoutingResult(next.routingRevision, true)
	}
	c.recordConfig(p.content, next, prev, hash, p.who, p.why)
	c.keepLastGood(p.content)
	c.catchUpSettings(next)
	c.pokeMovedSettings()
	log.Printf("config revision %d active (%s)", rev, p.why)
	for _, n := range next.Config.Notices {
		log.Print(n)
	}
	return nil
}

func (c *Core) keepListen(cfg *server.Config, prev *snapshot) {
	if prev == nil || cfg.Listen == prev.Config.Listen {
		return
	}
	if c.takenAddress(cfg.Listen) {
		return
	}
	log.Printf("config: listen %q waits for a restart; core keeps serving on %q", cfg.Listen, prev.Config.Listen)
	cfg.Listen = prev.Config.Listen
}

func pagesFollowListen(cfg *server.Config) bool {
	host, _, err := net.SplitHostPort(cfg.Listen)
	return err == nil && cfg.ExtensionPages.Listen == net.JoinHostPort(host, "0")
}

func keepPages(cfg *server.Config, prev *snapshot) {
	if prev != nil && prev.pagesFollowListen && cfg.ExtensionPages.ListenOmitted() {
		cfg.ExtensionPages.Listen = prev.Config.ExtensionPages.Listen
	}
}

func tlsChanged(a, b server.TLSFiles) bool {
	return (a.Enable || b.Enable) && a != b
}

func (c *Core) keepTLS(cfg *server.Config, prev *snapshot) {
	if prev == nil || !tlsChanged(cfg.TLS, prev.Config.TLS) {
		return
	}
	log.Printf("config: tls waits for a restart; core keeps serving with the running tls")
	cfg.TLS = prev.Config.TLS
}

func (c *Core) fixed(cfg *server.Config, prev *snapshot) error {
	if prev != nil && cfg.ExtensionPages.Listen != prev.Config.ExtensionPages.Listen {
		return fmt.Errorf("config: extension_pages.listen cannot change while core runs (%q to %q); restart core to apply it", prev.Config.ExtensionPages.Listen, cfg.ExtensionPages.Listen)
	}
	if prev != nil && cfg.CredentialsDir != prev.Config.CredentialsDir {
		return fmt.Errorf("config: credentials_dir cannot change while core runs (\"%s\" to \"%s\"); restart core to apply it", prev.Config.CredentialsDir, cfg.CredentialsDir)
	}
	if cfg.Packages.Dir != c.pkgDir {
		return fmt.Errorf("config: packages.dir cannot change while core runs (\"%s\" to \"%s\"); restart core to apply it", c.pkgDir, cfg.Packages.Dir)
	}
	if prev != nil && tlsChanged(cfg.TLS, prev.Config.TLS) {
		if err := cfg.TLS.Check(); err != nil {
			return fmt.Errorf("config: the tls for the next start does not load (%w); while it does not, no config change is saved: fix its files, or turn tls off (tls.enable false)", err)
		}
	}
	return nil
}

type extensionSpec struct {
	manifest string
	cfg      server.ExtensionConfig
	pkg      *packages.Installed
}

func (c *Core) prepare(rev uint64, hash string, b []byte, prev *snapshot, pkgs packages.State, strict map[string]bool) (*snapshot, error) {
	cfg, err := server.ParseConfig(b, c.opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	cfg.UseSharedKeys(c.shared)
	cfg.UseKeyFacts(server.KeyFacts{ID: c.keyID, Tools: c.toolsOfKey})
	if prev != nil {
		cfg.NoteClientKeysMatchingHashedManagementKey()
	}
	fileTLS, fileListen, pagesFollow := cfg.TLS, cfg.Listen, pagesFollowListen(cfg)
	keepPages(cfg, prev)
	c.keepListen(cfg, prev)
	if err := c.fixed(cfg, prev); err != nil {
		return nil, err
	}
	c.keepTLS(cfg, prev)

	if cfg.Extension.Manifest != "" {
		m, err := host.LoadManifest(cfg.Extension.Manifest)
		if err != nil && !c.opts.SafeMode {
			return nil, err
		}
		if err == nil {
			cfg.Extension.ID = m.ID
		}
	}
	routingRevision := c.overlayHome(cfg)
	next := &snapshot{revision: rev, hash: hash, routingRevision: routingRevision, fileTLS: fileTLS, fileListen: fileListen, pagesFollowListen: pagesFollow, exts: map[string]*host.Managed{}, loaded: map[string]string{}, pkgs: pkgs, failed: map[string]string{}}
	want := map[string]extensionSpec{}
	if id := cfg.Extension.ID; id != "" {
		want[id] = extensionSpec{manifest: cfg.Extension.Manifest, cfg: cfg.Extension}
	}
	for _, in := range pkgs.Sorted() {
		if !in.Enabled {
			continue
		}
		if _, dup := want[in.ID]; dup {
			err := fmt.Errorf("extension %s already runs from the config's extension.manifest; remove one of the two", in.ID)
			if strict[in.ID] {
				return nil, err
			}
			next.failed[in.ID] = err.Error()
			continue
		}
		x := cfg.Extensions[in.ID]
		x.ID = in.ID
		want[in.ID] = extensionSpec{manifest: in.Manifest(c.pkgDir), cfg: x, pkg: &in}
	}

	if !c.opts.SafeMode {
		for _, id := range slices.Sorted(maps.Keys(want)) {
			spec := want[id]
			pp, err := c.preparePackage(id, spec, rev, prev)
			if err == nil && pp.rules.set != nil {
				next.rules = append(next.rules, pp.rules)
			}
			if err == nil && len(pp.pieces.decls) > 0 {
				pp.pieces.g = pp.g
				next.pieces = append(next.pieces, pp.pieces)
			}
			switch {
			case err == nil && pp.g != nil:
				next.exts[id] = pp.g
				next.themes = append(next.themes, pp.themes...)
			case err == nil:
				next.loaded[id] = spec.manifest
				next.themes = append(next.themes, pp.themes...)
			case spec.pkg != nil && !strict[id] && (prev == nil || (prev.exts[id] == nil && prev.loaded[id] == "")):
				log.Printf("package %s %s not started: %v", id, spec.pkg.Version, err)
				next.failed[id] = err.Error()
				if pkg := stoppedHooks(id, spec.manifest, err); pkg != nil {
					next.hooks = append(next.hooks, packageHooks{pkg: pkg})
				}
				if pkg := stoppedRouters(id, spec.manifest, err); pkg != nil {
					next.routers = append(next.routers, packageRouters{pkg: pkg})
				}
				if pkg, ok := stoppedCommands(id, spec.manifest, err); ok {
					next.commands = append(next.commands, pkg)
				}
			default:
				c.discard(next, prev)
				return nil, err
			}
		}
		next.offInfo = c.describeOff(pkgs, cfg.Extensions, rev)
	}

	attempt := func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		if c.opts.SafeMode {
			return failed(safeModeEvent().Error)
		}
		g := next.exts[ext]
		if g == nil {
			return failed(&llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", ext)})
		}
		return g.Generate(ctx, a, req)
	}
	count := func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		if c.opts.SafeMode {
			return failed(safeModeEvent().Error)
		}
		g := next.exts[ext]
		if g == nil {
			return failed(&llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", ext)})
		}
		return g.CountTokens(ctx, a, req)
	}
	endpoint := func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		if c.opts.SafeMode {
			return failed(safeModeEvent().Error)
		}
		g := next.exts[ext]
		if g == nil {
			return failed(&llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", ext)})
		}
		return g.Endpoint(ctx, a, req)
	}
	openSession := func(ctx context.Context, ext string, a protocol.Account, info protocol.SessionInfo) (server.Session, *llm.Error) {
		if c.opts.SafeMode {
			return nil, safeModeEvent().Error
		}
		g := next.exts[ext]
		if g == nil {
			return nil, &llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", ext)}
		}
		s, e := g.OpenSession(ctx, a, info)
		if e != nil {
			return nil, e
		}
		return hostSession{s}, nil
	}
	info := func(ext string) protocol.Info {
		if g := next.exts[ext]; g != nil {
			return g.Info()
		}
		return protocol.Info{}
	}
	next.Generation = server.Generation{Config: cfg, Attempt: attempt, Count: count, Endpoint: endpoint, OpenSession: openSession, Info: info, KeyID: c.keyID, Requests: c.requests, Quota: c.quotaSource, AgentTools: c.agentTools,
		Started: c.requestStarted, Finished: c.requestFinished, Listening: c.events.Listening, Price: func(extension string, settings json.RawMessage, model string) (usage.Price, bool) {
			return c.catalogue.PriceFor(catalogueOf(next.exts, extension), settings, model)
		}}
	if cfg.Usage.On() {
		next.Usage = c.usage
	}
	secrets := configSecrets(cfg, c.localKey, func(extension string) *protocol.CredentialShape { return info(extension).Credential })
	next.errorSecrets = newErrorSecrets(secrets)
	next.RequestLog = &server.RequestLog{Dir: c.logs.Dir(), All: cfg.Logs.RequestLog, ErrorMaxFiles: cfg.Logs.ErrorLogs(),
		Redact: protocol.NewRedactor(secrets...), Trim: c.logs.Trim, Writer: c.logWriter}
	routing := cfg.Routing
	routing.FaultWait = faultWait
	router, err := route.New(routing, c.configured(next), attempt, c.state)
	if err != nil {
		c.discard(next, prev)
		return nil, fmt.Errorf("config: %w", err)
	}
	if c.catalogue != nil {
		router.UseCatalogue(func(extension string, settings json.RawMessage, id string) (protocol.Model, bool) {
			return c.catalogue.LookupFor(catalogueOf(next.exts, extension), settings, id)
		})
	}
	if !c.opts.SafeMode {
		router.UseCatalog(catalog(next.exts))
	}
	router.SpendBlocked = c.spendBlocked
	router.ReserveSpend = c.reserveSpend
	router.LinkChanged = server.RequestLinkChanged(c)
	next.Router = router
	if c.creds == nil {
		store, err := cred.Open(cred.FileBackend{Dir: cfg.CredentialsDir})
		if err != nil {
			c.discard(next, prev)
			return nil, err
		}
		store.UseShapes(c.shapeOf)
		for _, r := range store.List() {
			if r.Home == "" && r.Restored && r.Credential.RefreshToken != "" {
				c.home.CheckRestore(r.SignInOrigin())
			}
		}
		c.creds = cred.NewManager(store, providers{c}, cred.Options{Renewals: c.home, Reserved: c.reserved, PublicID: c.state.PublicID, Taken: c.takenByConfig,
			LinkChanged: router.LinkChanged,
			OnReauth:    func(id string) { c.state.Unban(id); c.checks.forget(id) }, OnRemove: func(id string) {
				c.state.Unban(id)
				c.state.ForgetQuota(id)
				c.quotas.Forget(id)
				c.tags.forget(id)
				c.bgWG.Go(func() { c.forgetKeyAccount(id) })
				if c.home != nil {
					c.home.ForgetAccount(id)
				}
			}})
		c.setLeaseHome(link.LinkedHome(filepath.Join(StateDir(c.opts.ConfigPath), homeLinkFile)))
	}
	var steps contrib.Steps
	for _, r := range next.rules {
		steps.Add(r.set.Steps())
	}
	if err := c.prepareHooks(next, prev); err != nil {
		c.discard(next, prev)
		return nil, err
	}
	for _, h := range next.hooks {
		steps.Add(h.pkg.Steps())
	}
	next.Contributions = contrib.New(steps)
	if err := c.prepareRouters(next, prev); err != nil {
		c.discard(next, prev)
		return nil, err
	}
	c.prepareCommands(next)
	router.UseRouters(routerSet(cfg.Routing.Strategy, next.routers))
	router.UseHold(func(ctx context.Context, ext string) (context.Context, func(), bool) {
		g := next.exts[ext]
		if g == nil {
			return ctx, nil, false
		}
		return g.Hold(ctx)
	})
	router.UseWaiting(c.lentProviders.waiting)
	router.UseContributions(next.Contributions)
	router.UsePrices(cfg.Models.Prices)
	router.UseCredentials(c.creds)
	router.UseReadings(readings{c})
	pp, err := openPprof(cfg, prev)
	if err != nil {
		c.discard(next, prev)
		return nil, err
	}
	next.pprof = pp
	return next, nil
}

type preparedPackage struct {
	g      *host.Managed
	themes []packageTheme
	rules  packageRules
	pieces packagePieces
}

func (c *Core) preparePackage(id string, spec extensionSpec, rev uint64, prev *snapshot) (preparedPackage, error) {
	known := c.checked.get(spec.manifest)
	if prev != nil && prev.exts[id] == nil {
		known = nil
	}
	contents, err := host.Inspect(spec.manifest, known)
	if err != nil {
		return preparedPackage{}, err
	}
	if spec.pkg != nil && contents.Fingerprint != spec.pkg.Fingerprint {
		return preparedPackage{}, fmt.Errorf("package %s %s: its files changed since it was installed; install it again", id, spec.pkg.Version)
	}
	if contents.Manifest.ID != id {
		return preparedPackage{}, fmt.Errorf("the manifest at %s is for %s, not %s", spec.manifest, contents.Manifest.ID, id)
	}
	rs, err := c.packageRuleSet(contents, prev)
	if err != nil {
		return preparedPackage{}, err
	}
	pp := preparedPackage{themes: packageThemes(id, contents.Themes), rules: rs,
		pieces: packagePieces{id: id, title: contents.Manifest.Title, fingerprint: contents.Fingerprint, decls: contents.Manifest.Contributions().Pieces}}
	c.calls.prepared(contents.Manifest)
	if !contents.Manifest.Runs() {
		return pp, nil
	}
	pp.g, err = c.prepareExtension(spec, rev, prev, contents, known)
	return pp, err
}

func (c *Core) describeOff(pkgs packages.State, extensions map[string]server.ExtensionConfig, rev uint64) map[string]*host.Checked {
	described := map[string]*host.Checked{}
	for _, in := range pkgs.Sorted() {
		if in.Enabled || in.Revoked != "" {
			continue
		}
		manifest := in.Manifest(c.pkgDir)
		if k := c.checked.get(manifest); k != nil && k.Info != nil && k.Fingerprint == in.Fingerprint {
			continue
		}
		if c.checked.triedBefore(manifest, in.Fingerprint) {
			continue
		}
		k, err := c.checkOff(in, extensions[in.ID], rev)
		if err != nil {
			log.Printf("package %s %s not described: %v", in.ID, in.Version, err)
		}
		if k == nil {
			c.checked.markTried(manifest, in.Fingerprint)
			continue
		}
		described[manifest] = k
	}
	return described
}

func (c *Core) checkOff(in packages.Installed, cfg server.ExtensionConfig, rev uint64) (*host.Checked, error) {
	m, err := host.LoadManifest(in.Manifest(c.pkgDir))
	if err != nil || !m.Runs() {
		return nil, err
	}
	contents, err := host.Inspect(in.Manifest(c.pkgDir), nil)
	if err != nil {
		return nil, err
	}
	if contents.Fingerprint != in.Fingerprint || contents.Manifest.ID != in.ID {
		return nil, fmt.Errorf("its files changed since it was installed; install it again")
	}
	cfg.ID = in.ID
	g, err := host.Check(contents, rev, policy(cfg), c.hostOptions(&in))
	if err != nil {
		return nil, err
	}
	defer g.Stop()
	return g.Checked(), nil
}

func (c *Core) prepareHooks(next, prev *snapshot) error {
	for _, id := range slices.Sorted(maps.Keys(next.exts)) {
		g := next.exts[id]
		m := g.Manifest()
		decls := m.Contributions().Hooks
		if len(decls) == 0 {
			continue
		}
		if prev != nil {
			if i := slices.IndexFunc(prev.hooks, func(h packageHooks) bool { return h.g == g }); i >= 0 {
				next.hooks = append(next.hooks, prev.hooks[i])
				continue
			}
		}
		pkg, err := hooks.New(id, m.Title, decls, g)
		if err != nil {
			return err
		}
		pkg.Pool = g.HookPool
		pkg.Count = c.counter(id)
		next.hooks = append(next.hooks, packageHooks{g: g, pkg: pkg})
	}
	slices.SortFunc(next.hooks, func(a, b packageHooks) int { return strings.Compare(a.pkg.ID, b.pkg.ID) })
	return nil
}

type notRunning struct{ cause error }

func (n notRunning) Hook(context.Context, time.Duration, protocol.HookCall, []byte) (protocol.HookResult, []byte, *hooks.Error) {
	return protocol.HookResult{}, nil, hooks.Errorf(hooks.Failed, "the package's program is not running: %v", n.cause)
}

func (n notRunning) Route(context.Context, time.Duration, protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
	return protocol.RouteResult{}, hooks.Errorf(hooks.Failed, "the package's program is not running: %v", n.cause)
}

func stoppedHooks(id, manifest string, cause error) *hooks.Package {
	m, err := host.LoadManifest(manifest)
	if err != nil || m.ID != id {
		return nil
	}
	decls := m.Contributions().Hooks
	if len(decls) == 0 {
		return nil
	}
	pkg, err := hooks.New(id, m.Title, decls, notRunning{cause})
	if err != nil {
		return nil
	}
	return pkg
}

func (c *Core) counter(pkg string) func(counter string, n int64) {
	return func(counter string, n int64) { c.counts.Add(pkg, counter, n) }
}

func (c *Core) packageRuleSet(contents *host.Contents, prev *snapshot) (packageRules, error) {
	rs := packageRules{id: contents.Manifest.ID, fingerprint: contents.Fingerprint}
	if prev != nil {
		for _, p := range prev.rules {
			if p.id == rs.id && p.fingerprint == rs.fingerprint {
				return p, nil
			}
		}
	}
	set, err := contents.Manifest.RuleSet()
	if set != nil {
		set.Count = c.counter(rs.id)
	}
	rs.set = set
	return rs, err
}

func (c *Core) prepareExtension(spec extensionSpec, rev uint64, prev *snapshot, contents *host.Contents, known *host.Checked) (*host.Managed, error) {
	if prev != nil {
		if g := prev.exts[contents.Manifest.ID]; g != nil && g.Path() == spec.manifest && g.Fingerprint() == contents.Fingerprint {
			if g.Refused() {
				known = nil
			} else if !g.InQuarantine() {
				return g, nil
			}
		}
	}
	p := policy(spec.cfg)
	opts := c.hostOptions(spec.pkg)
	if g, ok := host.Ready(contents, known, rev, p, opts); ok {
		return g, nil
	}
	g, err := host.Check(contents, rev, p, opts)
	if err != nil {
		return nil, err
	}
	g.Park()
	return g, nil
}

func (c *Core) discard(next, prev *snapshot) {
	if next == nil {
		return
	}
	for id, g := range next.exts {
		if prev == nil || prev.exts[id] != g {
			g.Stop()
		}
	}
	if next.pprof != nil && (prev == nil || prev.pprof != next.pprof) {
		next.pprof.close()
	}
}

func (c *Core) publish(next, prev *snapshot, hash string) {
	if prev != nil {
		next.Config.TrackAccountEdits(prev.Config, next.revision)
	}
	c.accounts.Lock()
	defer c.accounts.Unlock()
	next.routedAt = time.Now()
	c.shaping.Store(next)
	defer c.lentProviders.poke()
	accounts := c.routed(next, next.routedAt)
	if err := next.Router.SetAccounts(accounts, sameAccount); err != nil {
		log.Printf("updating accounts: %v", err)
	}
	if prev == nil && !c.opts.SafeMode {
		c.seedLists(next)
	}
	if prev != nil {
		next.Router.CarryLists(prev.Router, sameAccountAndCred)
		c.state.Retain(prev.Router, next.Router, sameAccount)
		for _, id := range rekeyed(prev.Router.Accounts(), next.Router.Accounts()) {
			c.state.Unban(id)
		}
		known := func(id string) bool { _, ok := c.account(next, id); return ok }
		c.state.RetainBans(known)
	}
	known := func(id string) bool { _, ok := c.account(next, id); return ok }
	c.retainQuotaProviders(next)
	c.state.RetainPins(known)
	for id, g := range next.exts {
		g.SetPolicy(runningPolicy(c.extensionConfig(next, id), g.Manifest(), g.Info()))
	}
	if !c.opts.SafeMode {
		var off []string
		for _, p := range next.pkgs {
			if !p.Enabled {
				off = append(off, p.Manifest(c.pkgDir))
			}
		}
		c.checked.keep(next.exts, off, next.offInfo)
	}
	u := next.Config.Usage
	c.usage.SetLimits(u.MaxEvents, time.Duration(u.MaxAgeMS)*time.Millisecond)
	c.usage.SetKeepDays(u.KeepDaysValue())
	if err := c.logs.Configure(next.Config.Logs.ToFile, next.Config.Logs.MaxTotalSizeMB); err != nil {
		log.Printf("logs: %v", err)
	}
	c.settingsMu.Lock()
	c.mu.Lock()
	c.themes.swap(func() { c.cur.Store(next) }, next.themes)
	if prev != nil && toolAddonsDiffer(prev.pkgs, next.pkgs) {
		c.toolAddonsChanged()
	}
	var inConfig []string
	for _, a := range next.Config.Accounts() {
		inConfig = append(inConfig, a.ID)
	}
	c.off.keepOnly(inConfig)
	c.tags.keepConfigured(inConfig)
	c.active = Revision{Revision: next.revision, Hash: hash, At: time.Now()}
	c.desired.Error = ""
	var old []*host.Managed
	if prev != nil {
		for id, g := range prev.exts {
			if next.exts[id] != g {
				old = append(old, g)
			}
		}
	}
	c.draining = append(c.draining, old...)
	c.mu.Unlock()
	if c.swapped != nil {
		c.swapped()
	}
	for _, g := range old {
		g.Detach()
	}
	c.settingsMu.Unlock()
	if prev == nil && c.routing != nil {
		c.loadRouting(c.routing)
	}
	swapPprof(next, prev)
	if prev != nil && c.setup != nil && !maps.Equal(prev.Config.Tools.Env, next.Config.Tools.Env) {
		c.setup.refreshClients(c.setupCoreTarget())
	}
	c.checkAccounts(next, inService(accounts))
	c.logUnservedSteps(next)
	for _, g := range old {
		g.Drain(func() {
			c.mu.Lock()
			if i := slices.Index(c.draining, g); i >= 0 {
				c.draining = slices.Delete(c.draining, i, i+1)
			}
			c.mu.Unlock()
			c.sweep()
		})
	}
	c.sweep()
	c.pieces.retain(next.pieces)
	if prev == nil || !samePackages(prev.pkgs, next.pkgs) {
		c.suggest.drop()
	}
	if prev == nil && !c.opts.SafeMode {
		c.counts.Retain(func(id string) bool { _, ok := next.pkgs[id]; return ok || id == next.Config.Extension.ID })
	}
	c.pokePackageEvents()
	c.pokePieceEvents()
	c.pokeCatalogue()
	switch {
	case prev == nil:
	case !c.keys.Same(prev.Config.ManagementKey, next.Config.ManagementKey):
		c.events.Disconnect()
	case prev.Config.ManagementAllowRemote && !next.Config.ManagementAllowRemote:
		c.events.DisconnectRemote()
	}
	c.calls.published(next)
	c.pokeAccountEvents()
	c.lender.poke()
	c.pokeAddresses()
}

func (c *Core) logUnservedSteps(s *snapshot) {
	chains := s.Config.Routing.Chains
	if len(chains) == 0 {
		return
	}
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		for _, name := range slices.Sorted(maps.Keys(chains)) {
			if err := s.Router.CheckSteps(c.bgCtx, chains[name]); err != nil && c.bgCtx.Err() == nil {
				log.Printf("routing.chains.%s: %v", name, err)
			}
		}
	}()
}

func (c *Core) extensionConfig(s *snapshot, id string) server.ExtensionConfig {
	if s.Config.Extension.ID == id {
		return s.Config.Extension
	}
	return s.Config.Extensions[id]
}

func (c *Core) configured(s *snapshot) []route.Account {
	var out []route.Account
	for _, a := range s.Config.Accounts() {
		if c.opts.SafeMode || s.exts[a.Extension] != nil {
			if c.off.has(a.ID) {
				a.Held = route.HealthDisabled
			}
			a.QuotaOnly = a.QuotaOnly || c.quotaReader(s, a.Extension)
			out = append(out, c.configDefaults(s, a))
		}
	}
	return out
}

func (c *Core) shapeOf(extension string) *protocol.CredentialShape {
	return credentialShapeOf(c.shaping.Load(), extension)
}

func (c *Core) configDefaults(s *snapshot, a route.Account) route.Account {
	if a.Credential != nil {
		if signedIn := credentialShapeOf(s, a.Extension).SignInToken(*a.Credential); signedIn.Kind != a.Credential.Kind {
			a.Credential = &signedIn
		}
	}
	return c.extensionConfig(s, a.Extension).AccountDefaults(a)
}

func (c *Core) routed(s *snapshot, now time.Time) []route.Account {
	accounts := c.configured(s)
	all := s.Config.Accounts()
	records := c.creds.Records()
	lentIDs := map[string]string{}
	for _, r := range records {
		if r.Home != "" && r.PublicID != "" {
			lentIDs[r.ID] = r.PublicID
		}
	}
	c.state.SetLentPublicIDs(lentIDs)
	for _, r := range records {
		held := ""
		switch {
		case r.Disabled:
			held = route.HealthDisabled
		case c.creds.Serves(r):
		case r.State == cred.StateReauth:
			held = route.HealthNeedsLogin
		case r.State == cred.StateHeld:
			held = route.HealthBanned
		default:
			continue
		}
		if waiting, _ := c.creds.WaitingForHome(r, now); waiting && held == "" {
			held = route.HealthWaitingForHome
		}
		if s.exts[r.Extension] == nil {
			continue
		}
		if c.heldBy(all, r.ID) || c.heldBy(all, c.state.PublicID(r.ID)) {
			if held == "" {
				log.Printf("account %s is both in the config and added by login; using the config's", route.LogName(r.ID, r.Name()))
			}
			continue
		}
		a := r.Account
		a.ID, a.Credential, a.Managed, a.Kind, a.Extension, a.Held, a.Name, a.Lent = r.ID, nil, true, r.Credential.Kind, r.Extension, held, r.Name(), r.Home != ""
		a.HomeID = r.HomeID
		a.QuotaOnly = a.QuotaOnly || c.quotaReader(s, r.Extension)
		accounts = append(accounts, c.extensionConfig(s, r.Extension).AccountDefaults(a))
	}
	return accounts
}

func (c *Core) quotaReader(s *snapshot, extension string) bool {
	info := c.programInfo(s, extension)
	return info != nil && host.ReadsOnlyQuota(*info)
}

func (c *Core) programInfo(s *snapshot, extension string) *protocol.Info {
	if g := s.exts[extension]; g != nil {
		info := g.Info()
		return &info
	}
	p, ok := s.pkgs[extension]
	if !ok {
		return nil
	}
	manifest := p.Manifest(c.pkgDir)
	k := s.offInfo[manifest]
	if k == nil {
		k = c.checked.get(manifest)
	}
	if k == nil || k.Info == nil || k.Fingerprint != p.Fingerprint {
		return nil
	}
	return k.Info
}

func (c *Core) readsOnlyQuota(extension string) bool {
	s := c.cur.Load()
	return s != nil && c.quotaReader(s, extension)
}

func inService(accounts []route.Account) []route.Account {
	return slices.DeleteFunc(slices.Clone(accounts), func(a route.Account) bool { return a.Held != "" })
}

func (c *Core) accountsChanged() {
	defer c.pokeAccountEvents()
	defer c.lender.poke()
	defer c.lentProviders.poke()
	defer c.homeBound.poke()
	c.accounts.Lock()
	defer c.accounts.Unlock()
	s := c.cur.Load()
	now := time.Now()
	accounts := c.routed(s, now)
	if err := s.Router.SetAccounts(accounts, sameAccount); err != nil {
		log.Printf("updating accounts: %v", err)
	}
	c.retainQuotaProviders(s)
	c.state.RetainPins(func(id string) bool { _, ok := c.account(s, id); return ok })
	c.wakeForLeases(now)
	c.checkAccounts(s, inService(accounts))
}

func (c *Core) setConfigAccountOff(id string, turn cred.Switch, check func(cred.Switch) error) (cred.Switch, error) {
	saved, err := c.off.set(id, turn, c.reserved, check)
	if !errors.Is(err, cred.ErrConflict) {
		c.accountsChanged()
	}
	return saved, err
}

func (c *Core) reserved(id string) bool {
	s := c.cur.Load()
	return s != nil && slices.ContainsFunc(s.Config.Accounts(), func(a route.Account) bool { return a.ID == id })
}

func (c *Core) takenByConfig(id string) bool {
	s := c.cur.Load()
	return s != nil && c.heldBy(s.Config.Accounts(), id)
}

func (c *Core) heldBy(accounts []route.Account, id string) bool {
	return slices.ContainsFunc(accounts, func(a route.Account) bool { return c.holds(a.ID, id) })
}

func (c *Core) holds(held, id string) bool {
	return strings.EqualFold(held, id) || c.state.PublicID(held) == id
}

func sameAccount(old, cur *route.Account) bool {
	return old.Extension == cur.Extension && sameJSON(old.Settings, cur.Settings)
}

func rekeyed(prev, next []route.Account) []string {
	var out []string
	for i := range next {
		cur := &next[i]
		if cur.Credential == nil {
			continue
		}
		j := slices.IndexFunc(prev, func(a route.Account) bool { return a.ID == cur.ID })
		if j >= 0 && prev[j].Credential != nil && !reflect.DeepEqual(prev[j].Credential, cur.Credential) {
			out = append(out, cur.ID)
		}
	}
	return out
}

func sameAccountAndCred(old, cur *route.Account) bool {
	return sameAccount(old, cur) && reflect.DeepEqual(old.Credential, cur.Credential)
}

func sameJSON(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	decode := func(raw json.RawMessage) (any, bool) {
		if len(raw) == 0 {
			return nil, true
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var v any
		return v, d.Decode(&v) == nil
	}
	x, okx := decode(a)
	y, oky := decode(b)
	return okx && oky && reflect.DeepEqual(x, y)
}

func runningPolicy(x server.ExtensionConfig, m *host.Manifest, info protocol.Info) host.Policy {
	p := policy(x)
	if x.IdleStopMS == nil && slices.Equal(host.KindsServed(m.Kinds(), info), []string{host.KindPiece}) {
		p.IdleStop = 2 * time.Minute
	}
	return p
}

func policy(x server.ExtensionConfig) host.Policy {
	p := host.DefaultPolicy()
	ms := func(v int64) time.Duration { return time.Duration(v) * time.Millisecond }
	if x.IdleStopMS != nil {
		p.IdleStop = ms(*x.IdleStopMS)
	}
	if x.DrainTimeoutMS != nil {
		p.DrainTimeout = ms(*x.DrainTimeoutMS)
	}
	r := x.Restart
	if r.BackoffMS > 0 {
		p.RestartBackoff = ms(r.BackoffMS)
	}
	if r.MaxBackoffMS > 0 {
		p.RestartBackoffMax = ms(r.MaxBackoffMS)
	}
	if r.QuarantineAfter > 0 {
		p.QuarantineAfter = r.QuarantineAfter
	}
	if r.StableMS > 0 {
		p.StableAfter = ms(r.StableMS)
	}
	return p
}

const renewalsAtStop = 8 * time.Second

func (c *Core) Stop() {
	c.stopLink()
	c.bgCancel()
	c.leaseWakeMu.Lock()
	if c.leaseWake != nil {
		c.leaseWake.Stop()
	}
	c.leaseWakeMu.Unlock()
	if c.upkeep != nil {
		c.upkeep.running.Wait()
	}
	c.moved.running.Wait()
	c.reloadWG.Wait()
	c.reloading.Lock()
	defer c.reloading.Unlock()
	c.stopped = true
	c.events.Close()
	c.bgMu.Lock()
	c.bgClosed = true
	c.bgMu.Unlock()
	c.checks.stop()
	if c.setup != nil {
		c.setup.stop()
	}
	c.stopRouting()
	c.creds.FinishRenewals(renewalsAtStop)
	c.mu.Lock()
	gens := append([]*host.Managed(nil), c.draining...)
	c.mu.Unlock()
	if s := c.cur.Load(); s != nil {
		for _, g := range s.exts {
			gens = append(gens, g)
		}
	}
	var wg sync.WaitGroup
	for _, g := range gens {
		wg.Go(g.Stop)
	}
	wg.Wait()
	if err := packages.ClearTrials(c.pkgDir); err != nil {
		log.Printf("removing the files of packages on trial: %v", err)
	}
	c.bgWG.Wait()
	_ = c.logWriter.Wait(context.Background())
	if s := c.cur.Load(); s != nil && s.pprof != nil {
		s.pprof.close()
	}
	c.creds.Close()
	c.counts.Close()
	c.quotas.Close()
	if c.usage != nil {
		if err := c.usage.Close(); err != nil {
			log.Printf("usage: %v", err)
		}
	}
	c.removeLocalKey()
}

func (c *Core) keyID(k string) string {
	if c.keyIDs != nil {
		return c.keyIDs.ID(k)
	}
	return c.redactor.ID(k)
}

type ExtensionStatus = management.ExtensionStatus

type Status = management.Status

func (c *Core) Status() Status {
	version, commit, built := buildinfo.Get()
	c.mu.Lock()
	firstRun := c.setup == nil || c.setup.isFirstRun()
	s := Status{SafeMode: c.opts.SafeMode, FirstRun: firstRun, Desired: c.desired, Active: c.active, Extensions: []ExtensionStatus{},
		Version: version, Commit: commit, Built: built, ManagementAPI: management.APIVersion, CoreID: c.coreID, StartedAt: c.started}
	draining := append([]*host.Managed(nil), c.draining...)
	cur := c.cur.Load()
	var late []string
	if c.lateNotes.snap == cur {
		late = c.lateNotes.notices
	}
	c.mu.Unlock()
	if cur != nil {
		listen, _ := c.networkListen()
		s.Listen = c.shownListen(listen)
		s.ListenAfterRestart = pendingListen(cur, s.Listen)
		s.CanRestart = c.canRestart.Load()
		if start := c.computerStart.Load(); start != nil {
			s.StartsWithComputer, s.ServiceCommand, s.CanStartWith = &start.starts, start.command, start.set != nil
		}
		var undone []string
		if n := c.self.undoneNotice(); n != "" {
			undone = []string{n}
		}
		s.Trouble = c.stateTrouble()
		if notices := slices.Concat(s.Trouble, cur.Config.Notices, late, undone); len(notices) > 0 {
			s.Notices = notices
		}
		for _, id := range slices.Sorted(maps.Keys(cur.exts)) {
			s.Extensions = append(s.Extensions, ExtensionStatus{Status: cur.exts[id].Status(), Current: true})
		}
		for _, r := range cur.rules {
			s.Rules = append(s.Rules, r.set.Status())
		}
		for _, h := range cur.hooks {
			s.Hooks = append(s.Hooks, h.pkg.Status())
		}
		s.Routers, s.Strategy = routerStatus(cur.Config.Routing.Strategy, cur.routers)
	}
	for _, g := range draining {
		s.Extensions = append(s.Extensions, ExtensionStatus{Status: g.Status()})
	}
	if c.home != nil {
		s.LinkRequests = c.home.Waiting()
	}
	return s
}

type failedStream struct{ ev llm.Event }

func failed(e *llm.Error) route.Stream {
	return &failedStream{llm.Event{Type: llm.EventError, Error: e}}
}

func (s *failedStream) Next() llm.Event { return s.ev }
func (s *failedStream) Close()          {}

type hostSession struct{ *host.Session }

func (s hostSession) Turn(ctx context.Context, a protocol.Account, req llm.Request) server.Stream {
	return s.Session.Turn(ctx, a, req)
}

type providers struct{ c *Core }

func (p providers) Running() []string {
	s := p.c.cur.Load()
	if s == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(s.exts))
}

func (p providers) Provider(id string) cred.Provider {
	if s := p.c.cur.Load(); s == nil || s.exts[id] == nil {
		return nil
	}
	return provider{c: p.c, id: id}
}

type provider struct {
	c  *Core
	id string
}

func (p provider) Info() protocol.Info {
	if s := p.c.cur.Load(); s != nil && s.exts[p.id] != nil {
		return s.exts[p.id].Info()
	}
	return protocol.Info{ID: p.id}
}

func (p provider) Login(ctx context.Context, account protocol.Account, login protocol.Login) cred.LoginCall {
	g, release := p.c.lease(p.id)
	if g == nil {
		return &failedLogin{protocol.Reply{Event: unavailableEvent(p.id)}}
	}
	return &leasedLogin{LoginCall: g.Login(ctx, account, login), release: release}
}

func (p provider) Refresh(ctx context.Context, account protocol.Account, reason string) (*protocol.Credential, *llm.Error) {
	g, release := p.c.lease(p.id)
	if g == nil {
		return nil, unavailableEvent(p.id).Error
	}
	defer release()
	return g.Refresh(ctx, account, reason)
}

func (p provider) LoginFile(ctx context.Context, existing *protocol.Account, login protocol.Login) (*protocol.FileAccount, *llm.Error) {
	g, release := p.c.lease(p.id)
	if g == nil {
		return nil, unavailableEvent(p.id).Error
	}
	defer release()
	return g.LoginFile(ctx, existing, login)
}

func safeModeEvent() llm.Event {
	return llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionUnavailable, Message: "core is in safe mode: no extension runs"}}
}

func unavailableEvent(id string) llm.Event {
	return llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", id)}}
}

type leasedLogin struct {
	*host.LoginCall
	release func()
	once    sync.Once
}

func (l *leasedLogin) Close() {
	l.LoginCall.Close()
	l.once.Do(l.release)
}

type failedLogin struct{ final protocol.Reply }

func (l *failedLogin) Next() protocol.Reply { return l.final }
func (l *failedLogin) Send(map[string]string) error {
	return fmt.Errorf("the login is not running: %w", net.ErrClosed)
}
func (l *failedLogin) Close() {}
