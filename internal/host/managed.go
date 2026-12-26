package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/hooks"
	"github.com/stdotwork/pluxy/internal/nostart"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	StateStarting    = "starting"
	StateActive      = "active"
	StateIdle        = "idle"
	StateCrashed     = "crashed"
	StateQuarantined = "quarantined"
	StateDraining    = "draining"
	StateStopped     = "stopped"
)

type Policy struct {
	IdleStop          time.Duration
	DrainTimeout      time.Duration
	RestartBackoff    time.Duration
	RestartBackoffMax time.Duration
	QuarantineAfter   int
	StableAfter       time.Duration
}

func DefaultPolicy() Policy {
	return Policy{
		IdleStop:          10 * time.Minute,
		DrainTimeout:      10 * time.Minute,
		RestartBackoff:    time.Second,
		RestartBackoffMax: time.Minute,
		QuarantineAfter:   5,
		StableAfter:       10 * time.Minute,
	}
}

func Fingerprint(manifestPath string) (string, error) {
	c, err := ReadContents(manifestPath)
	if err != nil {
		return "", err
	}
	return c.Fingerprint, nil
}

type Contents struct {
	Path        string
	Manifest    *Manifest
	Fingerprint string
	UIFiles     map[string]string
	Themes      []Theme
	Stamps      []Stamp
}

func ReadContents(manifestPath string) (*Contents, error) {
	m, err := LoadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	paths := []string{manifestPath}
	if m.Runs() {
		prog, err := m.Program()
		if err != nil {
			return nil, err
		}
		paths = append(paths, prog)
	} else if _, ok := m.AppTool(); ok {
		prog, err := m.AppProgram()
		if err != nil {
			return nil, err
		}
		paths = append(paths, prog)
	}
	ui, err := m.uiFiles()
	if err != nil {
		return nil, err
	}
	themeFiles, err := m.ThemeFiles()
	if err != nil {
		return nil, err
	}
	stamps, err := stampFiles(manifestPath, m, ui, themeFiles)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	for _, p := range paths {
		b, err := private.ReadFile(p)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(h, "%d:", len(b))
		h.Write(b)
	}
	files := map[string]string{}
	for _, name := range ui {
		b, err := private.ReadFile(filepath.Join(m.UIDir(), filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(b)
		files[name] = hex.EncodeToString(sum[:])
		fmt.Fprintf(h, "ui %d:%s %d:", len(name), name, len(b))
		h.Write(b)
	}
	themes, err := m.readThemes(themeFiles)
	if err != nil {
		return nil, err
	}
	for i, t := range themes {
		name := themeFiles[i]
		fmt.Fprintf(h, "theme %d:%s %d:", len(name), name, len(t.Raw))
		h.Write(t.Raw)
	}
	return &Contents{Path: manifestPath, Manifest: m, Fingerprint: "sha256:" + hex.EncodeToString(h.Sum(nil)), UIFiles: files, Themes: themes, Stamps: stamps}, nil
}

type Managed struct {
	path        string
	fingerprint string
	stamps      []Stamp
	uiFiles     map[string]string
	manifest    *Manifest
	resident    bool
	hookStart   atomic.Bool
	info        protocol.Info
	generation  uint64
	opts        Options
	logf        func(format string, args ...any)
	clock       func() time.Time

	mu        sync.Mutex
	policy    Policy
	ext       *Extension
	state     string
	starting  chan struct{}
	probing   bool
	leases    int
	calls     int
	inUse     *sync.WaitGroup
	holds     int
	usedAt    time.Time
	idleSeq   uint64
	idle      *time.Timer
	restart   *time.Timer
	crashes   []time.Time
	cooldowns int
	restarts  int
	lastErr   string
	retryAt   time.Time
	startedAt time.Time
	refused   bool
	draining  bool
	drained   chan struct{}
	retired   bool
	stopping  map[*Extension]bool
	sessions  map[*Session]bool

	loadSettings func(m *Manifest) (Settings, error)
	settings     *Settings
	settingsSeq  uint64
	startSeq     uint64
}

func Prepare(manifestPath string, generation uint64, policy Policy, opts Options) (*Managed, error) {
	c, err := ReadContents(manifestPath)
	if err != nil {
		return nil, err
	}
	return Check(c, generation, policy, opts)
}

func Check(c *Contents, generation uint64, policy Policy, opts Options) (*Managed, error) {
	g := newManaged(c, generation, policy, opts)
	ext, err := Start(c.Path, g.opts)
	if err != nil {
		return nil, err
	}
	g.info = ext.Info()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running(ext, false)
	return g, nil
}

func Ready(c *Contents, known *Checked, generation uint64, policy Policy, opts Options) (*Managed, bool) {
	if c.Manifest.Resident() || !known.describes(c, offered(opts)) {
		return nil, false
	}
	g := newManaged(c, generation, policy, opts)
	g.info, g.state = *known.Info, StateIdle
	return g, true
}

func newManaged(c *Contents, generation uint64, policy Policy, opts Options) *Managed {
	g := &Managed{path: c.Path, fingerprint: c.Fingerprint, stamps: c.Stamps, uiFiles: c.UIFiles, manifest: c.Manifest, resident: c.Manifest.Resident(),
		generation: generation, opts: opts, logf: log.Printf, policy: policy, state: StateStarting, inUse: &sync.WaitGroup{}, stopping: map[*Extension]bool{}, loadSettings: opts.Settings}
	g.opts.Settings, g.opts.generation = g.programSettings, generation
	return g
}

func offered(opts Options) []int {
	if len(opts.Versions) == 0 {
		return []int{protocol.Version}
	}
	return opts.Versions
}

func (g *Managed) Checked() *Checked {
	g.mu.Lock()
	stamps := g.stamps
	g.mu.Unlock()
	info := g.info
	return &Checked{CoreMinor: protocol.Minor, Fingerprint: g.fingerprint, Stamps: stamps, UIFiles: g.uiFiles, Versions: offered(g.opts), Info: &info}
}

func (g *Managed) Refused() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.refused
}

func (g *Managed) Park() {
	g.mu.Lock()
	if g.resident || g.ext == nil || g.calls > 0 || g.holds > 0 || g.draining || g.retired {
		g.mu.Unlock()
		return
	}
	g.stopRunning(StateIdle, "")
}

func (g *Managed) unchanged() error {
	g.mu.Lock()
	known := &Checked{Fingerprint: g.fingerprint, Stamps: g.stamps, UIFiles: g.uiFiles}
	g.mu.Unlock()
	c, err := Inspect(g.path, known)
	if err != nil {
		return err
	}
	if c.Fingerprint != g.fingerprint {
		return fmt.Errorf("extension %s: its files changed since generation %d was prepared; install the package again (an extension run from a manifest takes a config reload)", g.manifest.ID, g.generation)
	}
	g.mu.Lock()
	g.stamps = c.Stamps
	g.mu.Unlock()
	return nil
}

func sameInfo(a, b protocol.Info) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

func (g *Managed) programSettings(m *Manifest) (Settings, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.settings == nil {
		s := Settings{Values: noSettings}
		if g.loadSettings != nil {
			var err error
			if s, err = g.loadSettings(m); err != nil {
				return Settings{}, err
			}
		}
		g.settings = &s
	}
	g.startSeq = g.settingsSeq
	return *g.settings, nil
}

func (g *Managed) Configure(s Settings) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.settings = &s
	g.settingsSeq++
	if g.ext != nil {
		g.ext.configure(s)
	}
}

func (g *Managed) Detach() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ext != nil {
		g.ext.detach()
	}
}

func (g *Managed) SettingsRev() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.settings == nil {
		return 0
	}
	return g.settings.Rev
}

func (g *Managed) Path() string { return g.path }

func (g *Managed) Fingerprint() string { return g.fingerprint }

func (g *Managed) Manifest() *Manifest { return g.manifest }

func (g *Managed) UIFiles() map[string]string { return g.uiFiles }

func (g *Managed) Info() protocol.Info { return g.info }

func (g *Managed) State() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state
}

func (g *Managed) InQuarantine() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state == StateQuarantined || g.probing
}

func (g *Managed) SetPolicy(p Policy) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.policy = p
	g.armIdle()
}

func (g *Managed) Acquire() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.retired || g.draining {
		return false
	}
	g.leases++
	return true
}

func (g *Managed) Release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.leases--
	if g.leases == 0 && g.draining && g.drained != nil {
		close(g.drained)
		g.drained = nil
	}
}

func (g *Managed) beginCall(ctx context.Context) func() {
	use := !nostart.In(ctx)
	g.mu.Lock()
	g.calls++
	inUse := g.inUse
	inUse.Add(1)
	if use {
		g.idleSeq++
		g.usedAt = time.Now()
	}
	g.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.calls--
			inUse.Done()
			if use {
				g.usedAt = time.Now()
			}
			g.armIdle()
		})
	}
}

func (g *Managed) Hold(ctx context.Context) (context.Context, func(), bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ext == nil && g.starting == nil {
		return ctx, nil, false
	}
	g.holds++
	var once sync.Once
	return nostart.With(ctx), func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.holds--
			g.armIdle()
		})
	}, true
}

func (g *Managed) Generate(ctx context.Context, account protocol.Account, req llm.Request) *Stream {
	end := g.beginCall(ctx)
	ext, e := g.ensure(ctx)
	if e != nil {
		end()
		s := &Stream{}
		s.fail(e)
		return s
	}
	s := ext.Generate(ctx, account, req)
	s.whenClosed(end)
	return s
}

func (g *Managed) Hook(ctx context.Context, budget time.Duration, call protocol.HookCall, body []byte) (protocol.HookResult, []byte, *hooks.Error) {
	end := g.beginCall(ctx)
	defer end()
	g.mu.Lock()
	ext, starting := g.ext, g.starting != nil
	g.mu.Unlock()
	if ext == nil {
		if !starting && g.hookStart.CompareAndSwap(false, true) {
			go func() {
				defer g.hookStart.Store(false)
				_, _ = g.ensure(context.Background())
			}()
		}
		return protocol.HookResult{}, nil, hooks.Errorf(hooks.Failed, "the package's program is not running")
	}
	return ext.Hook(ctx, budget, call, body)
}

func (g *Managed) Route(ctx context.Context, budget time.Duration, call protocol.RouteCall) (protocol.RouteResult, *hooks.Error) {
	end := g.beginCall(ctx)
	defer end()
	g.mu.Lock()
	ext, starting := g.ext, g.starting != nil
	g.mu.Unlock()
	if ext == nil {
		if !starting && g.hookStart.CompareAndSwap(false, true) {
			go func() {
				defer g.hookStart.Store(false)
				_, _ = g.ensure(context.Background())
			}()
		}
		return protocol.RouteResult{}, hooks.Errorf(hooks.Failed, "the package's program is not running")
	}
	return ext.Route(ctx, budget, call)
}

func (g *Managed) HookPool() (open, idle, waiting int) {
	g.mu.Lock()
	ext := g.ext
	g.mu.Unlock()
	if ext == nil || ext.hooks == nil {
		return 0, 0, 0
	}
	return ext.hooks.stats()
}

func (g *Managed) CountTokens(ctx context.Context, account protocol.Account, req llm.Request) *Stream {
	if !CountsTokens(g.info) {
		return cannotCount(g.manifest.ID)
	}
	end := g.beginCall(ctx)
	ext, e := g.ensure(ctx)
	if e != nil {
		end()
		s := &Stream{}
		s.fail(e)
		return s
	}
	s := ext.CountTokens(ctx, account, req)
	s.whenClosed(end)
	return s
}

func (g *Managed) Endpoint(ctx context.Context, account protocol.Account, req llm.Request) *Stream {
	if !ServesEndpoints(g.info) {
		return servesNoEndpoints(g.manifest.ID, req)
	}
	end := g.beginCall(ctx)
	ext, e := g.ensure(ctx)
	if e != nil {
		end()
		s := &Stream{}
		s.fail(e)
		return s
	}
	s := ext.Endpoint(ctx, account, req)
	s.whenClosed(end)
	return s
}

func (g *Managed) OpenSession(ctx context.Context, account protocol.Account, info protocol.SessionInfo) (*Session, *llm.Error) {
	if !HoldsSessions(g.info) {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Message: fmt.Sprintf("extension %s holds no sessions", g.manifest.ID)}
	}
	if !g.Acquire() {
		return nil, g.unavailable("generation %d is being replaced", g.generation)
	}
	end := g.beginCall(ctx)
	release := func() {
		end()
		g.Release()
	}
	ext, e := g.ensure(ctx)
	if e != nil {
		release()
		return nil, e
	}
	s, e := ext.OpenSession(ctx, account, info)
	if e != nil {
		release()
		return nil, e
	}
	g.mu.Lock()
	if g.draining {
		g.mu.Unlock()
		s.Close()
		release()
		return nil, g.unavailable("generation %d is being replaced", g.generation)
	}
	if g.sessions == nil {
		g.sessions = map[*Session]bool{}
	}
	g.sessions[s] = true
	g.mu.Unlock()
	s.OnClose(func() {
		g.mu.Lock()
		delete(g.sessions, s)
		g.mu.Unlock()
		release()
	})
	return s, nil
}

func (g *Managed) Login(ctx context.Context, account protocol.Account, login protocol.Login) *LoginCall {
	end := g.beginCall(ctx)
	ext, e := g.ensure(ctx)
	if e != nil {
		end()
		l := &LoginCall{ctx: ctx}
		l.fail(e)
		return l
	}
	l := ext.Login(ctx, account, login)
	l.whenClosed(end)
	return l
}

func (g *Managed) Refresh(ctx context.Context, account protocol.Account, reason string) (*protocol.Credential, *llm.Error) {
	defer g.beginCall(ctx)()
	ext, e := g.ensure(ctx)
	if e != nil {
		return nil, e
	}
	return ext.Refresh(ctx, account, reason)
}

func (g *Managed) unavailable(msg string, args ...any) *llm.Error {
	return &llm.Error{Code: llm.CodeExtensionUnavailable,
		Message: fmt.Sprintf("extension %s %s: ", g.manifest.ID, g.manifest.Version) + fmt.Sprintf(msg, args...)}
}

func (g *Managed) ensure(ctx context.Context) (*Extension, *llm.Error) {
	for {
		g.mu.Lock()
		switch {
		case g.ext != nil:
			ext := g.ext
			g.mu.Unlock()
			return ext, nil
		case g.retired || g.state == StateStopped:
			g.mu.Unlock()
			return nil, g.unavailable("this generation has stopped")
		case g.refused:
			e := g.unavailable("could not start: %s", g.lastErr)
			g.mu.Unlock()
			return nil, e
		case g.state == StateQuarantined:
			wait := max(g.retryAt.Sub(g.now()), 0)
			e := g.unavailable("quarantined after repeated crashes (last: %s); core tries to start it again in %s, and a config reload starts it now",
				g.lastErr, wait.Round(time.Millisecond))
			e.RetryAfterMS = wait.Milliseconds() + 1
			g.mu.Unlock()
			return nil, e
		case g.starting != nil:
			ch := g.starting
			g.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return nil, &llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"}
			}
		case g.state == StateCrashed && g.now().Before(g.retryAt):
			wait := g.retryAt.Sub(g.now())
			e := g.unavailable("crashed (%s); restarting in %s", g.lastErr, wait.Round(time.Millisecond))
			e.RetryAfterMS = wait.Milliseconds() + 1
			g.mu.Unlock()
			return nil, e
		}
		if nostart.In(ctx) {
			g.mu.Unlock()
			return nil, nostart.Refusal(fmt.Sprintf("extension %s %s is not running, and background work does not start it", g.manifest.ID, g.manifest.Version))
		}
		restart := g.state == StateCrashed
		g.mu.Unlock()
		if !g.start(restart, false) {
			g.mu.Lock()
			e := g.unavailable("could not start: %s", g.lastErr)
			g.mu.Unlock()
			return nil, e
		}
	}
}

func (g *Managed) start(restart, probe bool) bool {
	g.mu.Lock()
	if g.ext != nil {
		g.mu.Unlock()
		return true
	}
	if ch := g.starting; ch != nil {
		g.mu.Unlock()
		<-ch
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.ext != nil
	}
	if g.retired || g.refused || g.state == StateStopped || g.state == StateQuarantined && !probe {
		g.mu.Unlock()
		return false
	}
	if g.restart != nil {
		g.restart.Stop()
		g.restart = nil
	}
	ch := make(chan struct{})
	g.starting, g.probing = ch, probe
	g.setState(StateStarting)
	g.mu.Unlock()

	var ext *Extension
	var err error
	refusal := g.unchanged()
	if refusal == nil {
		ext, err = Start(g.path, g.opts)
	}
	if err == nil && refusal == nil && !sameInfo(ext.Info(), g.info) {
		ext.Stop()
		ext, refusal = nil, fmt.Errorf("extension %s: it describes itself differently from when it was checked; reload the config to check it again", g.manifest.ID)
	}

	g.mu.Lock()
	if err == nil && refusal == nil && g.retired {
		g.mu.Unlock()
		ext.Stop()
		g.mu.Lock()
	}
	g.starting, g.probing = nil, false
	close(ch)
	defer g.mu.Unlock()
	switch {
	case refusal != nil:
		g.refused, g.lastErr = true, refusal.Error()
		g.setState(StateCrashed)
		g.logf("error: extension %s %s not started: %s", g.manifest.ID, g.manifest.Version, g.lastErr)
		return false
	case err != nil:
		g.crashed(err.Error(), 0)
		return false
	case g.retired:
		return false
	}
	g.running(ext, restart)
	return true
}

func (g *Managed) setState(state string) {
	if g.state == state {
		return
	}
	g.state = state
	if g.opts.StateChanged != nil {
		go g.opts.StateChanged()
	}
}

func (g *Managed) now() time.Time {
	if g.clock != nil {
		return g.clock()
	}
	return time.Now()
}

func (g *Managed) running(ext *Extension, restart bool) {
	g.ext, g.startedAt, g.usedAt = ext, g.now(), time.Now()
	if g.draining {
		g.setState(StateDraining)
	} else {
		g.setState(StateActive)
	}
	if restart {
		g.restarts++
	}
	switch {
	case g.draining:
		ext.detach()
	case g.settings != nil && g.settingsSeq != g.startSeq:
		ext.configure(*g.settings)
	}
	go func() {
		select {
		case <-ext.Exited():
			g.exited(ext)
		case <-ext.cutOff:
			g.replace(ext)
		}
	}()
	g.armIdle()
}

func (g *Managed) replace(ext *Extension) {
	g.mu.Lock()
	if g.ext != ext {
		g.mu.Unlock()
		return
	}
	ext.detach()
	if ran := g.now().Sub(g.startedAt); ran < g.policy.StableAfter && !g.draining && !g.retired {
		g.crashed(fmt.Sprintf("lost its socket %s, so no new request reaches process %d", ext.socket, ext.PID()), ran)
		g.stopRunning(g.state, "")
		return
	}
	state := StateIdle
	if g.draining {
		state = StateDraining
	} else if g.resident {
		go g.start(false, false)
	}
	g.stopRunning(state, fmt.Sprintf("error: extension %s %s: its socket %s was removed while it ran, so no new request reaches process %d; core stops it once the requests it runs end, and starts a new one",
		g.manifest.ID, g.manifest.Version, ext.socket, ext.PID()))
}

func (g *Managed) exited(ext *Extension) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ext != ext {
		return
	}
	g.ext = nil
	reason := "exited"
	if err := ext.ExitError(); err != nil {
		reason = "exited: " + err.Error()
	}
	if f := ext.Failure(); f != "" {
		reason = f + "; " + reason
	}
	g.crashed(reason, g.now().Sub(g.startedAt))
}

func (g *Managed) crashed(reason string, ran time.Duration) {
	now := g.now()
	if ran >= g.policy.StableAfter {
		g.ranStable()
	}
	g.forgetOldCrashes(now)
	g.crashes = append(g.crashes, now)
	g.lastErr = reason
	if g.retired || g.draining {
		g.setState(StateStopped)
		g.logf("extension %s %s (generation %d) %s while draining", g.manifest.ID, g.manifest.Version, g.generation, reason)
		return
	}
	if g.cooldowns > 0 || len(g.crashes) >= max(g.policy.QuarantineAfter, 1) {
		g.quarantine(now)
		return
	}
	backoff := doubled(g.policy.RestartBackoff, len(g.crashes)-1, g.policy.RestartBackoffMax)
	g.retryAt = now.Add(backoff)
	g.setState(StateCrashed)
	g.logf("error: extension %s %s %s; restarting in %s", g.manifest.ID, g.manifest.Version, reason, backoff)
	g.restart = time.AfterFunc(backoff, func() { g.start(true, false) })
}

func (g *Managed) ranStable() { g.crashes, g.cooldowns = nil, 0 }

func (g *Managed) forgetOldCrashes(now time.Time) {
	if g.ext != nil && now.Sub(g.startedAt) >= g.policy.StableAfter {
		g.ranStable()
	}
	g.crashes = slices.DeleteFunc(g.crashes, func(at time.Time) bool { return now.Sub(at) >= g.policy.StableAfter })
}

func (g *Managed) quarantine(now time.Time) {
	cooldown := doubled(g.policy.RestartBackoffMax, g.cooldowns, max(g.policy.StableAfter, g.policy.RestartBackoffMax))
	if g.cooldowns == 0 {
		g.logf("error: extension %s %s quarantined after %d crashes within %s (last: %s); trying one start in %s",
			g.manifest.ID, g.manifest.Version, len(g.crashes), g.policy.StableAfter, g.lastErr, cooldown)
	} else {
		g.logf("error: extension %s %s quarantined again: it crashed before running %s since its last quarantine (last: %s); trying one start in %s",
			g.manifest.ID, g.manifest.Version, g.policy.StableAfter, g.lastErr, cooldown)
	}
	g.cooldowns++
	g.retryAt = now.Add(cooldown)
	g.setState(StateQuarantined)
	g.restart = time.AfterFunc(cooldown, func() { g.start(true, true) })
}

func doubled(d time.Duration, times int, most time.Duration) time.Duration {
	for range times {
		if d >= most {
			break
		}
		d *= 2
	}
	return min(d, most)
}

func (g *Managed) armIdle() {
	g.idleSeq++
	if g.idle != nil {
		g.idle.Stop()
		g.idle = nil
	}
	if g.policy.IdleStop <= 0 || g.ext == nil || g.calls > 0 || g.holds > 0 || g.draining || g.retired || g.resident {
		return
	}
	seq := g.idleSeq
	g.idle = time.AfterFunc(max(time.Until(g.usedAt.Add(g.policy.IdleStop)), 0), func() { g.idleStop(seq) })
}

func (g *Managed) idleStop(seq uint64) {
	g.mu.Lock()
	if seq != g.idleSeq || g.calls > 0 || g.holds > 0 || g.ext == nil || g.draining || g.retired {
		g.mu.Unlock()
		return
	}
	if g.now().Sub(g.startedAt) >= g.policy.StableAfter {
		g.ranStable()
	}
	g.stopRunning(StateIdle, fmt.Sprintf("extension %s %s idle for %s; stopped until a request needs it", g.manifest.ID, g.manifest.Version, g.policy.IdleStop))
}

func (g *Managed) stopRunning(state, note string) {
	ext, inUse := g.ext, g.inUse
	g.ext, g.inUse = nil, &sync.WaitGroup{}
	g.idleSeq++
	if g.idle != nil {
		g.idle.Stop()
		g.idle = nil
	}
	g.setState(state)
	g.stopping[ext] = true
	g.mu.Unlock()
	if note != "" {
		g.logf("%s", note)
	}
	inUse.Wait()
	ext.Stop()
	g.mu.Lock()
	delete(g.stopping, ext)
	g.mu.Unlock()
}

func (g *Managed) Drain(done func()) {
	g.mu.Lock()
	if g.retired || g.draining {
		g.mu.Unlock()
		go done()
		return
	}
	g.draining = true
	g.idleSeq++
	if g.restart != nil {
		g.restart.Stop()
		g.restart = nil
	}
	sessions := make([]*Session, 0, len(g.sessions))
	for s := range g.sessions {
		sessions = append(sessions, s)
	}
	if g.ext != nil || g.leases > 0 {
		g.setState(StateDraining)
	}
	if g.ext != nil {
		g.ext.detach()
	}
	var drained chan struct{}
	if g.leases > 0 {
		drained = make(chan struct{})
		g.drained = drained
	}
	timeout, leases := g.policy.DrainTimeout, g.leases
	g.mu.Unlock()
	for _, s := range sessions {
		s.CloseWhenIdle()
	}

	go func() {
		defer done()
		if drained != nil {
			g.logf("extension %s %s (generation %d) draining %d requests", g.manifest.ID, g.manifest.Version, g.generation, leases)
			t := time.NewTimer(timeout)
			select {
			case <-drained:
				t.Stop()
			case <-t.C:
				g.mu.Lock()
				left := g.leases
				g.mu.Unlock()
				g.logf("extension %s %s (generation %d) still had %d requests at its %s drain deadline; stopping it",
					g.manifest.ID, g.manifest.Version, g.generation, left, timeout)
			}
		}
		g.Stop()
	}()
}

func (g *Managed) Stop() {
	g.mu.Lock()
	g.retired, g.draining = true, true
	g.idleSeq++
	for _, t := range []**time.Timer{&g.restart, &g.idle} {
		if *t != nil {
			(*t).Stop()
			*t = nil
		}
	}
	if g.ext != nil {
		g.stopping[g.ext] = true
		g.ext = nil
	}
	g.setState(StateStopped)
	exts := make([]*Extension, 0, len(g.stopping))
	for e := range g.stopping {
		exts = append(exts, e)
	}
	starting := g.starting
	g.mu.Unlock()
	for _, e := range exts {
		e.Stop()
	}
	g.mu.Lock()
	for _, e := range exts {
		delete(g.stopping, e)
	}
	g.mu.Unlock()
	if starting != nil {
		<-starting
	}
}

func (g *Managed) Exited() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state == StateStopped && g.starting == nil && len(g.stopping) == 0
}

type Status struct {
	ID             string     `json:"id"`
	Version        string     `json:"version"`
	Generation     uint64     `json:"generation"`
	State          string     `json:"state"`
	PID            int        `json:"pid,omitempty"`
	Restarts       int        `json:"restarts"`
	Crashes        int        `json:"crashes_in_a_row"`
	LastError      string     `json:"last_error,omitempty"`
	RetryAt        *time.Time `json:"retry_at,omitempty"`
	ActiveRequests int        `json:"active_requests"`
}

func (s Status) Failing() bool {
	return s.State == StateCrashed || s.State == StateQuarantined || s.State == StateStopped
}

func (g *Managed) Status() Status {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.forgetOldCrashes(g.now())
	s := Status{ID: g.manifest.ID, Version: g.manifest.Version, Generation: g.generation, State: g.state,
		Restarts: g.restarts, Crashes: len(g.crashes), LastError: g.lastErr, ActiveRequests: g.calls}
	if g.ext != nil {
		s.PID = g.ext.PID()
	}
	if g.restart != nil && (g.state == StateCrashed || g.state == StateQuarantined) {
		at := g.retryAt
		s.RetryAt = &at
	}
	return s
}
