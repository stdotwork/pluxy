package core

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/cpa"
	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/legacy"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	switchFileName   = "cpa-switch.json"
	switchBackName   = "cpa-switch-back.json"
	switchBackupDir  = "cpa-switch-backup"
	switchFileFormat = 1
	switchPortWait   = 15 * time.Second
)

type Listeners interface {
	Listen(addr string) (bound string, err error)
	Close(bound string) error
	Addrs() []string
}

type cpaControl interface {
	stop(ctx context.Context, r *cpa.Runner) (cpaStart, error)
	start(ctx context.Context, s cpaStart, logs string) error
}

type cpaStart struct {
	Unit       string   `json:"unit,omitempty"`
	WasEnabled bool     `json:"was_enabled,omitempty"`
	Exe        string   `json:"exe,omitempty"`
	Args       []string `json:"args,omitempty"`
	Cwd        string   `json:"cwd,omitempty"`
	App        string   `json:"app,omitempty"`
}

type switchRecord struct {
	Format   int             `json:"format"`
	At       time.Time       `json:"at"`
	Config   string          `json:"config"`
	AuthDir  string          `json:"auth_dir"`
	Address  string          `json:"address"`
	Before   string          `json:"before"`
	CPA      *cpaStart       `json:"cpa,omitempty"`
	Accounts []switchAccount `json:"accounts"`
}

type switchAccount struct {
	File string `json:"file"`
	ID   string `json:"id"`
}

var errAppStart = errors.New("started by a desktop app")

var sharedLoginTypes = []string{"claude", "codex", "xai", "antigravity", "kimi", "kimi-ai"}

func (c *Core) SetListeners(l Listeners) {
	c.switchMu.Lock()
	c.listeners = l
	c.switchMu.Unlock()
}

func (c *Core) switchPath() string { return filepath.Join(StateDir(c.opts.ConfigPath), switchFileName) }

func (c *Core) loadSwitch() (*switchRecord, error) {
	b, err := os.ReadFile(c.switchPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec switchRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, fmt.Errorf("%s: %w", c.switchPath(), err)
	}
	if rec.Format != switchFileFormat {
		return nil, fmt.Errorf("%s has format %d", c.switchPath(), rec.Format)
	}
	return &rec, nil
}

func (c *Core) saveSwitch(rec *switchRecord) error {
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(StateDir(c.opts.ConfigPath), 0o700); err != nil {
		return err
	}
	return private.WritePath(c.switchPath(), append(b, '\n'), private.WriteOptions{Mode: 0o600})
}

func (c *Core) cpaEnvironment() cpa.Env {
	if c.cpaEnv != nil {
		return c.cpaEnv()
	}
	return cpa.Env{Home: userHomeDir(), Proc: scanProcRoot, UID: os.Getuid()}
}

func (c *Core) switchedTo() (*management.SetupSwitched, string) {
	rec, err := c.loadSwitch()
	if err != nil || rec == nil {
		return nil, ""
	}
	return &management.SetupSwitched{At: rec.At, Address: rec.Address, Before: rec.Before}, importKey(rec.Config)
}

func (c *Core) takenAddress(listen string) bool {
	c.takenMu.Lock()
	defer c.takenMu.Unlock()
	_, ok := c.taken[listen]
	return ok
}

func (c *Core) setTaken(listen, bound string) {
	c.takenMu.Lock()
	defer c.takenMu.Unlock()
	if bound == "" {
		delete(c.taken, listen)
		return
	}
	if c.taken == nil {
		c.taken = map[string]string{}
	}
	c.taken[listen] = bound
}

type switchRun struct {
	rep  management.SwitchReport
	dry  bool
	undo []func()
}

func (r *switchRun) step(what, status, detail string) {
	r.rep.Steps = append(r.rep.Steps, management.SwitchStep{What: what, Status: status, Detail: detail})
}

func (r *switchRun) fail(what string, err error) management.SwitchReport {
	r.step(what, management.SwitchStepFailed, err.Error())
	for i := len(r.undo) - 1; i >= 0; i-- {
		r.undo[i]()
	}
	return r.rep
}

func (c *Core) SwitchFromCPA(ctx context.Context, req management.SwitchRequest) (management.SwitchReport, error) {
	c.switchMu.Lock()
	defer c.switchMu.Unlock()
	if c.listeners == nil {
		return management.SwitchReport{}, &editError{http.StatusConflict, "conflict", "this core cannot take another address while it runs"}
	}
	if rec, err := c.loadSwitch(); err != nil {
		return management.SwitchReport{}, &editError{http.StatusInternalServerError, "internal", err.Error()}
	} else if rec != nil {
		return management.SwitchReport{}, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("pluxy already took over the CLIProxyAPI setup %s on %s; switch back first", rec.Config, rec.Address)}
	}
	path, err := importPath(req.Config, "config")
	if err != nil {
		return management.SwitchReport{}, err
	}
	env := c.cpaEnvironment()
	setup, err := cpa.Load(env, path)
	if err != nil {
		return management.SwitchReport{}, &editError{http.StatusBadRequest, "invalid_request", err.Error()}
	}
	runners := cpa.Runners(env, path)
	if len(runners) > 1 {
		return management.SwitchReport{}, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("%d programs run CLIProxyAPI with %s; stop all but one, then switch", len(runners), path)}
	}
	var runner *cpa.Runner
	if len(runners) == 1 {
		runner = runners[0]
	}
	if runner != nil && runner.System {
		return management.SwitchReport{}, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("CLIProxyAPI runs as the system service %s, which only an administrator can stop: run sudo systemctl disable --now %s, then switch again", runner.Unit, runner.Unit)}
	}
	if err := c.checkAddressFree(setup.Address, runner); err != nil {
		return management.SwitchReport{}, err
	}

	run := &switchRun{dry: req.DryRun}
	run.rep = management.SwitchReport{DryRun: req.DryRun, Address: setup.Address, Steps: []management.SwitchStep{}, Advice: []string{}}
	would := func(done string) string {
		if run.dry {
			return management.SwitchStepWould
		}
		return done
	}

	authDir := setup.AuthDir
	if req.AuthDir != "" {
		if authDir, err = server.ExpandHome(req.AuthDir); err != nil {
			return management.SwitchReport{}, &editError{http.StatusBadRequest, "invalid_request", err.Error()}
		}
	}
	answers := setup.Address
	if c.boundFor(setup.Address) == "" && c.boundOnPort(setup.Address) != "" {
		answers, _ = c.setupCoreTarget()
	}
	imp, err := c.importCPA(management.SetupImportRequest{Config: path, AuthDir: authDir, DryRun: req.DryRun}, answers)
	if err != nil {
		return management.SwitchReport{}, err
	}
	run.rep.Import = &imp
	run.step("import", would(management.SwitchStepDone), fmt.Sprintf("%d brought, %d set differently, %d left out",
		len(imp.Brought), len(imp.Changed), len(imp.NotBrought)))

	if off := c.loadTurnedOff(); len(off) > 0 {
		if run.dry {
			run.step("turn the shared accounts on again", management.SwitchStepWould, strings.Join(off, ", "))
		} else {
			for _, id := range off {
				if _, err := c.creds.SetDisabled(id, false); err != nil && !errors.Is(err, cred.ErrNotFound) {
					return run.fail("turn the shared accounts on again", err), nil
				}
			}
			_ = os.Remove(filepath.Join(StateDir(c.opts.ConfigPath), switchBackName))
			run.step("turn the shared accounts on again", management.SwitchStepDone, strings.Join(off, ", ")+": switching back had turned them off")
		}
	}

	for _, need := range imp.Needs {
		what := "install " + need.Pick
		if run.dry {
			run.step(what, management.SwitchStepWould, need.Why)
			continue
		}
		if _, err := c.Install(ctx, InstallRequest{ID: need.Pick, Enable: true}); err != nil {
			if errors.Is(err, packages.ErrNotFound) {
				run.step(what, management.SwitchStepSkipped, "no registry of this core offers it, so "+need.Why+" and stay unused")
				continue
			}
			return run.fail(what, err), nil
		}
		run.step(what, management.SwitchStepDone, need.Why)
	}

	var started *cpaStart
	switch {
	case runner == nil:
		run.step("stop CLIProxyAPI", management.SwitchStepSkipped, "it is not running")
	case run.dry:
		run.step("stop CLIProxyAPI", management.SwitchStepWould, describeRunner(runner))
	default:
		s, err := c.cpaCtl.stop(ctx, runner)
		if err != nil {
			return run.fail("stop CLIProxyAPI", err), nil
		}
		started = &s
		run.undo = append(run.undo, func() { c.startCPAAgain(ctx, run, s) })
		run.step("stop CLIProxyAPI", management.SwitchStepDone, describeRunner(runner))
	}

	before, _ := c.setupCoreTarget()
	take := "answer on " + displayAddress(setup.Address)
	if c.boundFor(setup.Address) != "" {
		run.step(take, management.SwitchStepSkipped, "pluxy already answers there")
	} else if held := c.boundOnPort(setup.Address); held != "" {
		run.step(take, management.SwitchStepSkipped, "pluxy already answers on port "+portOf(held)+" of "+displayAddress(held))
		run.rep.Address = before
		run.rep.Advice = append(run.rep.Advice, "CLIProxyAPI answered on "+displayAddress(setup.Address)+"; pluxy answers on "+before+", so tools on this computer keep working. For tools on other computers, set \"listen\": \""+setup.Address+"\" in pluxy's config file and restart pluxy.")
	} else if run.dry {
		run.step(take, management.SwitchStepWould, "where CLIProxyAPI answered, so tools set up for it reach pluxy")
	} else {
		bound, err := c.listenWhenFree(ctx, setup.Address)
		if err != nil {
			return run.fail(take, err), nil
		}
		c.setTaken(setup.Address, bound)
		run.undo = append(run.undo, func() {
			c.setTaken(setup.Address, "")
			_ = c.listeners.Close(bound)
		})
		if err := c.setListen(setup.Address); err != nil {
			return run.fail(take, err), nil
		}
		run.undo = append(run.undo, func() {
			c.setTaken(before, c.boundFor(before))
			_ = c.setListen(before)
		})
		if err := checkAnswers(ctx, bound, c.Config().TLS.Enable); err != nil {
			return run.fail(take, err), nil
		}
		run.step(take, management.SwitchStepDone, "where CLIProxyAPI answered, so tools set up for it reach pluxy")
	}

	if !run.dry {
		rec := &switchRecord{Format: switchFileFormat, At: time.Now().UTC(), Config: path, AuthDir: authDir,
			Address: run.rep.Address, Before: before, CPA: started, Accounts: c.sharedLogins(authDir)}
		if err := c.saveSwitch(rec); err != nil {
			return run.fail("record the switch", err), nil
		}
		run.rep.Done = true
	}
	run.rep.Advice = append(run.rep.Advice, c.switchAdvice(setup, runner, run.rep.Address)...)
	return run.rep, nil
}

func (c *Core) SwitchBack(ctx context.Context, req management.SwitchBackRequest) (management.SwitchReport, error) {
	c.switchMu.Lock()
	defer c.switchMu.Unlock()
	rec, err := c.loadSwitch()
	if err != nil {
		return management.SwitchReport{}, &editError{http.StatusInternalServerError, "internal", err.Error()}
	}
	if rec == nil {
		return management.SwitchReport{}, &editError{http.StatusConflict, "conflict", "pluxy has not taken over a CLIProxyAPI setup"}
	}
	if c.listeners == nil {
		return management.SwitchReport{}, &editError{http.StatusConflict, "conflict", "this core cannot change its address while it runs"}
	}
	run := &switchRun{dry: req.DryRun}
	run.rep = management.SwitchReport{DryRun: req.DryRun, Address: rec.Before, Steps: []management.SwitchStep{}, Advice: []string{}}

	move := "answer on " + displayAddress(rec.Before) + " again"
	if req.DryRun {
		run.step(move, management.SwitchStepWould, "and leave "+displayAddress(rec.Address)+" to CLIProxyAPI")
	} else {
		to, err := c.moveOff(rec)
		if err != nil {
			return run.fail(move, err), nil
		}
		run.rep.Address = to
		if to != rec.Before {
			move = "answer on " + displayAddress(to)
		}
		run.step(move, management.SwitchStepDone, "and leave "+displayAddress(rec.Address)+" to CLIProxyAPI")
	}

	status := management.SwitchStepDone
	if req.DryRun {
		status = management.SwitchStepWould
	}
	if len(rec.Accounts) == 0 {
		run.step("hand the sign-ins back to CLIProxyAPI", management.SwitchStepSkipped, "no account shares a sign-in with CLIProxyAPI")
	} else {
		handed, err := c.handLoginsBack(rec, req.DryRun)
		if err != nil {
			return run.fail("hand the sign-ins back to CLIProxyAPI", err), nil
		}
		run.step("hand the sign-ins back to CLIProxyAPI", status,
			fmt.Sprintf("%d of %d auth files get the sign-in pluxy renewed since; the rest are as pluxy found them", handed, len(rec.Accounts)))
		ids := make([]string, len(rec.Accounts))
		for i, a := range rec.Accounts {
			ids[i] = a.ID
		}
		if !req.DryRun {
			var off []string
			for _, id := range ids {
				r, err := c.creds.SetDisabled(id, true)
				if errors.Is(err, cred.ErrNotFound) {
					continue
				}
				if err != nil {
					return run.fail("turn off the accounts that share a sign-in with CLIProxyAPI", err), nil
				}
				off = append(off, r.ID)
			}
			if err := c.saveTurnedOff(off); err != nil {
				return run.fail("turn off the accounts that share a sign-in with CLIProxyAPI", err), nil
			}
		}
		run.step("turn off the accounts that share a sign-in with CLIProxyAPI", status,
			strings.Join(ids, ", ")+": so pluxy and CLIProxyAPI never renew the same sign-in")
	}

	switch {
	case rec.CPA == nil:
		run.step("start CLIProxyAPI", management.SwitchStepSkipped, "it was not running when pluxy took over")
	case rec.CPA.App != "":
		run.step("start CLIProxyAPI", management.SwitchStepSkipped, "open "+rec.CPA.App+" and start its core: it ran CLIProxyAPI")
	case req.DryRun:
		run.step("start CLIProxyAPI", management.SwitchStepWould, describeStart(*rec.CPA))
	default:
		if err := c.cpaCtl.start(ctx, *rec.CPA, LogsDir(c.opts.ConfigPath)); err != nil {
			run.step("start CLIProxyAPI", management.SwitchStepFailed, err.Error())
		} else {
			run.step("start CLIProxyAPI", management.SwitchStepDone, describeStart(*rec.CPA))
		}
	}
	if !req.DryRun {
		if err := os.Remove(c.switchPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return run.fail("forget the switch", err), nil
		}
		run.rep.Done = true
	}
	return run.rep, nil
}

func (c *Core) loadTurnedOff() []string {
	b, err := os.ReadFile(filepath.Join(StateDir(c.opts.ConfigPath), switchBackName))
	if err != nil {
		return nil
	}
	var ids []string
	if json.Unmarshal(b, &ids) != nil {
		return nil
	}
	return ids
}

func (c *Core) saveTurnedOff(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return private.WritePath(filepath.Join(StateDir(c.opts.ConfigPath), switchBackName), append(b, '\n'), private.WriteOptions{Mode: 0o600})
}

func (c *Core) moveOff(rec *switchRecord) (string, error) {
	old := c.boundOnPort(rec.Address)
	to, added := rec.Before, ""
	if samePort(rec.Before, rec.Address) {
		host, _, _ := net.SplitHostPort(rec.Before)
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		bound, err := c.listeners.Listen(net.JoinHostPort(host, "0"))
		if err != nil {
			return "", err
		}
		to, added = bound, bound
		c.setTaken(to, bound)
	} else if have := c.boundFor(rec.Before); have != "" {
		c.setTaken(to, have)
	} else {
		bound, err := c.listeners.Listen(rec.Before)
		if errors.Is(err, syscall.EADDRINUSE) {
			host, _, _ := net.SplitHostPort(rec.Before)
			bound, err = c.listeners.Listen(net.JoinHostPort(host, "0"))
			to = bound
		}
		if err != nil {
			return "", err
		}
		c.setTaken(to, bound)
		added = bound
	}
	if err := c.setListen(to); err != nil {
		if added != "" {
			c.setTaken(to, "")
			_ = c.listeners.Close(added)
		}
		return "", err
	}
	c.setTaken(rec.Address, "")
	if old != "" {
		if err := c.listeners.Close(old); err != nil {
			return "", err
		}
	}
	return to, nil
}

func (c *Core) startCPAAgain(ctx context.Context, run *switchRun, s cpaStart) {
	if s.App != "" {
		run.step("start CLIProxyAPI again", management.SwitchStepSkipped, "open "+s.App+" and start its core")
		return
	}
	if err := c.cpaCtl.start(ctx, s, LogsDir(c.opts.ConfigPath)); err != nil {
		run.step("start CLIProxyAPI again", management.SwitchStepFailed, err.Error())
		return
	}
	run.step("start CLIProxyAPI again", management.SwitchStepUndone, describeStart(s))
}

func (c *Core) checkAddressFree(addr string, runner *cpa.Runner) error {
	if runner != nil || c.listeners != nil && c.boundOnPort(addr) != "" {
		return nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("another program, not this CLIProxyAPI setup, answers on %s; pluxy stops only the CLIProxyAPI it imports", addr)}
	}
	return ln.Close()
}

func (c *Core) listenWhenFree(ctx context.Context, addr string) (string, error) {
	deadline := time.Now().Add(switchPortWait)
	for {
		bound, err := c.listeners.Listen(addr)
		if err == nil {
			return bound, nil
		}
		if !errors.Is(err, syscall.EADDRINUSE) || time.Now().After(deadline) {
			return "", fmt.Errorf("taking %s: %w", addr, err)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (c *Core) setListen(addr string) error {
	return c.WriteConfig("management API: switch from CLIProxyAPI", c.edit(func(d *configdoc.Doc) error {
		return setValue(d, addr, "listen")
	}))
}

func (c *Core) boundFor(addr string) string {
	c.takenMu.Lock()
	b, ok := c.taken[addr]
	c.takenMu.Unlock()
	if ok {
		return b
	}
	for _, b := range c.listeners.Addrs() {
		if sameAddress(addr, b) {
			return b
		}
	}
	return ""
}

func displayAddress(a string) string {
	host, port, err := net.SplitHostPort(a)
	if err != nil {
		return a
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "port " + port + " on every network address"
	}
	return a
}

func (c *Core) boundOnPort(addr string) string {
	if b := c.boundFor(addr); b != "" {
		return b
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	for _, b := range c.listeners.Addrs() {
		if _, p, err := net.SplitHostPort(b); err == nil && p == port {
			return b
		}
	}
	return ""
}

func portOf(addr string) string {
	_, port, _ := net.SplitHostPort(addr)
	return port
}

func samePort(a, b string) bool {
	_, pa, errA := net.SplitHostPort(a)
	_, pb, errB := net.SplitHostPort(b)
	return errA == nil && errB == nil && pa == pb
}

func sameAddress(a, b string) bool {
	ha, pa, errA := net.SplitHostPort(a)
	hb, pb, errB := net.SplitHostPort(b)
	if errA != nil || errB != nil || pa != pb {
		return false
	}
	every := func(h string) bool { return h == "" || h == "0.0.0.0" || h == "::" }
	if every(ha) || every(hb) {
		return every(ha) && every(hb)
	}
	return strings.EqualFold(ha, hb) || (server.IsLoopbackHost(ha) && server.IsLoopbackHost(hb))
}

func checkAnswers(ctx context.Context, bound string, secure bool) error {
	host, port, err := net.SplitHostPort(bound)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	scheme := "http"
	if secure {
		scheme = "https"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	tr := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr}).Do(r)
	if err != nil {
		return fmt.Errorf("pluxy does not answer on %s: %w", bound, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("pluxy answers %s on %s", resp.Status, bound)
	}
	return nil
}

func describeRunner(r *cpa.Runner) string {
	switch {
	case r.Unit != "":
		return fmt.Sprintf("the user service %s (PID %d), which is also kept from starting at login", r.Unit, r.PID)
	case r.App != "":
		return fmt.Sprintf("the program %s started (PID %d)", r.App, r.PID)
	default:
		return fmt.Sprintf("%s (PID %d)", filepath.Base(r.Exe), r.PID)
	}
}

func describeStart(s cpaStart) string {
	if s.Unit != "" {
		if s.WasEnabled {
			return "the user service " + s.Unit + ", which starts at login again"
		}
		return "the user service " + s.Unit
	}
	return strings.Join(append([]string{s.Exe}, s.Args...), " ") + " in " + s.Cwd
}

func (c *Core) switchAdvice(s cpa.Setup, r *cpa.Runner, answers string) []string {
	var out []string
	if r != nil && r.App != "" {
		out = append(out, r.App+" starts CLIProxyAPI again when it opens. Turn off its start at login, or quit it, so it does not try to take "+displayAddress(s.Address)+" back.")
	}
	if host, _, err := net.SplitHostPort(answers); err == nil && answers == s.Address && !server.IsLoopbackHost(host) {
		out = append(out, "pluxy answers on "+displayAddress(s.Address)+" as CLIProxyAPI did, so tools on other computers keep working with the client keys they used.")
	}
	if !c.runsAsService() {
		why := "pluxy stops when this computer restarts."
		if r != nil && r.Unit != "" {
			why = "CLIProxyAPI ran as a service, but pluxy stops when this computer restarts."
		}
		out = append(out, why+" To keep it running, turn on \"Keep pluxy running when the app is closed\" under Where pluxy runs in the desktop app, or run: pluxy service install")
	}
	return out
}

func (c *Core) sharedLogins(dir string) []switchAccount {
	files, err := legacy.AuthFiles(dir)
	if err != nil {
		return []switchAccount{}
	}
	out := []switchAccount{}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil || len(b) > legacy.MaxAuthFile {
			continue
		}
		var m map[string]any
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		typ, _ := m["type"].(string)
		if !slices.Contains(sharedLoginTypes, strings.ToLower(strings.TrimSpace(typ))) {
			continue
		}
		id := legacy.AuthAccountID(f)
		for _, r := range c.creds.Records() {
			if strings.EqualFold(r.ID, id) && r.Credential.Kind == protocol.CredentialOAuth {
				out = append(out, switchAccount{File: f, ID: r.ID})
				break
			}
		}
	}
	return out
}

func (c *Core) handLoginsBack(rec *switchRecord, dry bool) (int, error) {
	handed := 0
	backup := filepath.Join(StateDir(c.opts.ConfigPath), switchBackupDir)
	for _, a := range rec.Accounts {
		var cur *protocol.Credential
		for _, r := range c.creds.Records() {
			if r.ID == a.ID {
				cr := r.Credential
				cur = &cr
				break
			}
		}
		if cur == nil {
			continue
		}
		path := filepath.Join(rec.AuthDir, a.File)
		b, err := os.ReadFile(path)
		if err != nil {
			return handed, err
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			return handed, fmt.Errorf("%s: %w", path, err)
		}
		if !loginChanged(m, cur) {
			continue
		}
		handed++
		if dry {
			continue
		}
		if err := os.MkdirAll(backup, 0o700); err != nil {
			return handed, err
		}
		if err := private.WritePath(filepath.Join(backup, a.File), b, private.WriteOptions{Mode: 0o600}); err != nil {
			return handed, err
		}
		next, err := json.MarshalIndent(withLogin(m, cur), "", "  ")
		if err != nil {
			return handed, err
		}
		if err := writeFileAtomic(path, append(next, '\n')); err != nil {
			return handed, err
		}
	}
	return handed, nil
}

func loginChanged(m map[string]any, cur *protocol.Credential) bool {
	at, _ := m["access_token"].(string)
	rt, _ := m["refresh_token"].(string)
	return at != cur.AccessToken || rt != cur.RefreshToken
}

func withLogin(m map[string]any, cur *protocol.Credential) map[string]any {
	m["access_token"] = cur.AccessToken
	m["refresh_token"] = cur.RefreshToken
	if cur.ExpiresAt > 0 {
		m["expired"] = time.Unix(cur.ExpiresAt, 0).UTC().Format(time.RFC3339)
	}
	m["last_refresh"] = time.Now().UTC().Format(time.RFC3339)
	var data map[string]any
	if len(cur.Data) > 0 && json.Unmarshal(cur.Data, &data) == nil {
		for _, k := range []string{"id_token", "account_id"} {
			if v, ok := data[k].(string); ok && v != "" {
				if _, had := m[k]; had {
					m[k] = v
				}
			}
		}
	}
	return m
}

func (c *Core) handleSetupSwitch(m *server.Management) {
	m.Handle("POST /setup/switch", func(w http.ResponseWriter, r *http.Request) {
		var req management.SwitchRequest
		if !readStrictJSON(w, r, &req) {
			return
		}
		rep, err := c.SwitchFromCPA(r.Context(), req)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, rep)
	})
	m.Handle("POST /setup/switch/back", func(w http.ResponseWriter, r *http.Request) {
		var req management.SwitchBackRequest
		if !readStrictJSON(w, r, &req) {
			return
		}
		rep, err := c.SwitchBack(r.Context(), req)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, rep)
	})
}
