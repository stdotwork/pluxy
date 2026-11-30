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
	"strings"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/cpa"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	switchFileName   = "cpa-switch.json"
	switchBackName   = "cpa-switch-back.json"
	switchBackupDir  = "cpa-switch-backup"
	switchFileFormat = 2
	switchPortWait   = 15 * time.Second
	switchUndoWait   = 30 * time.Second
)

type Listeners interface {
	Listen(addr string) (bound string, err error)
	Close(bound string) error
	Addrs() []string
}

type cpaControl interface {
	stop(ctx context.Context, env cpa.Env, r *cpa.Runner) (cpaStart, error)
	start(ctx context.Context, s cpaStart, logs, addr string) error
}

type cpaStart struct {
	Unit       string   `json:"unit,omitempty"`
	WasEnabled bool     `json:"was_enabled,omitempty"`
	Idle       bool     `json:"idle,omitempty"`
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

var errAppStart = errors.New("started by a desktop app")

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
	undo []func(ctx context.Context)
}

func (r *switchRun) step(what, status, detail string) {
	r.rep.Steps = append(r.rep.Steps, management.SwitchStep{What: what, Status: status, Detail: detail})
}

func (r *switchRun) onFail(f func(ctx context.Context)) { r.undo = append(r.undo, f) }

func (r *switchRun) fail(ctx context.Context, what string, err error) management.SwitchReport {
	r.step(what, management.SwitchStepFailed, err.Error())
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), switchUndoWait)
	defer cancel()
	for i := len(r.undo) - 1; i >= 0; i-- {
		r.undo[i](ctx)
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
	asked, err := importPath(req.Config, "config")
	if err != nil {
		return management.SwitchReport{}, err
	}
	env := c.cpaEnvironment()
	setup, err := cpa.Load(env, asked)
	if err != nil {
		return management.SwitchReport{}, &editError{http.StatusBadRequest, "invalid_request", err.Error()}
	}
	path := setup.Config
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
	if err := c.checkSameScheme(setup); err != nil {
		return management.SwitchReport{}, err
	}
	if err := c.checkAddressFree(setup.Address, runner); err != nil {
		return management.SwitchReport{}, err
	}

	run := &switchRun{dry: req.DryRun}
	run.rep = management.SwitchReport{DryRun: req.DryRun, Address: setup.Address, Steps: []management.SwitchStep{}, Advice: []string{}}

	authDir := setup.AuthDir
	if req.AuthDir != "" {
		if authDir, err = server.ExpandHome(req.AuthDir); err != nil {
			return management.SwitchReport{}, &editError{http.StatusBadRequest, "invalid_request", err.Error()}
		}
	}
	authDir = canonicalDir(authDir)
	answers := setup.Address
	if c.boundFor(setup.Address) == "" && c.boundOnPort(setup.Address) != "" {
		answers, _ = c.setupCoreTarget()
	}
	importReq := management.SetupImportRequest{Config: path, AuthDir: authDir, DryRun: true}
	imp, err := c.importCPA(importReq, answers)
	if err != nil {
		return management.SwitchReport{}, err
	}
	if run.dry {
		c.reportImport(run, imp)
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
			return run.fail(ctx, what, err), nil
		}
		run.step(what, management.SwitchStepDone, need.Why)
	}

	started, failed := c.stopCPA(ctx, run, env, setup, runner)
	if failed {
		return run.rep, nil
	}

	known := c.loadTurnedOff()[authDir]
	var linked []linkedLogin
	if run.dry {
		if _, notes, err := c.linkLogins(authDir, known); err == nil {
			run.rep.Advice = append(run.rep.Advice, notes...)
		}
		if len(known) > 0 {
			run.step("turn the shared accounts on again", management.SwitchStepWould, strings.Join(accountIDs(known), ", "))
		}
	} else {
		importReq.DryRun = false
		if imp, err = c.importCPA(importReq, answers); err != nil {
			return run.fail(ctx, "import", err), nil
		}
		c.reportImport(run, imp)
		var notes []string
		if linked, notes, err = c.linkLogins(authDir, known); err != nil {
			return run.fail(ctx, "find the accounts that share a sign-in with CLIProxyAPI", err), nil
		}
		run.rep.Advice = append(run.rep.Advice, notes...)
		run.onFail(func(ctx context.Context) {
			if off, err := c.turnOffShared(ctx, authDir, linkedAccounts(linked)); err != nil {
				run.step("turn off the accounts that share a sign-in with CLIProxyAPI", management.SwitchStepFailed, err.Error())
			} else if len(off) > 0 {
				run.step("turn off the accounts that share a sign-in with CLIProxyAPI", management.SwitchStepUndone,
					strings.Join(off, ", ")+": so pluxy and CLIProxyAPI never renew the same sign-in")
			}
		})
	}

	before, _ := c.setupCoreTarget()
	if failed := c.takeAddress(ctx, run, setup.Address, before); failed {
		return run.rep, nil
	}

	if !run.dry {
		on, notes, err := c.turnOnShared(ctx, authDir, known, linked)
		if err != nil {
			return run.fail(ctx, "turn the shared accounts on again", err), nil
		}
		if len(on) > 0 {
			run.step("turn the shared accounts on again", management.SwitchStepDone, strings.Join(on, ", ")+": switching back had turned them off")
		}
		run.rep.Advice = append(run.rep.Advice, notes...)
		rec := &switchRecord{Format: switchFileFormat, At: time.Now().UTC(), Config: path, AuthDir: authDir,
			Address: run.rep.Address, Before: before, CPA: started, Accounts: linkedAccounts(linked)}
		if err := c.saveSwitch(rec); err != nil {
			return run.fail(ctx, "record the switch", err), nil
		}
		run.rep.Done = true
	}
	run.rep.Advice = append(run.rep.Advice, c.switchAdvice(setup, runner, run.rep.Address)...)
	return run.rep, nil
}

func (c *Core) reportImport(run *switchRun, imp management.ImportReport) {
	status := management.SwitchStepDone
	if run.dry {
		status = management.SwitchStepWould
	}
	run.rep.Import = &imp
	run.step("import", status, fmt.Sprintf("%d brought, %d set differently, %d left out",
		len(imp.Brought), len(imp.Changed), len(imp.NotBrought)))
}

func (c *Core) stopCPA(ctx context.Context, run *switchRun, env cpa.Env, setup cpa.Setup, runner *cpa.Runner) (*cpaStart, bool) {
	const what = "stop CLIProxyAPI"
	switch {
	case runner == nil && setup.Unit == "":
		run.step(what, management.SwitchStepSkipped, "it is not running")
		return nil, false
	case runner == nil && run.dry:
		run.step(what, management.SwitchStepWould, "it is not running; keep the user service "+setup.Unit+" from starting at login if it would")
		return nil, false
	case runner == nil:
		s, err := c.cpaCtl.stop(ctx, env, &cpa.Runner{Unit: setup.Unit})
		if err != nil {
			run.fail(ctx, what, err)
			return nil, true
		}
		if !s.WasEnabled {
			run.step(what, management.SwitchStepSkipped, "it is not running")
			return nil, false
		}
		s.Idle = true
		run.onFail(func(ctx context.Context) { c.startCPAAgain(ctx, run, s, setup.Address) })
		run.step(what, management.SwitchStepDone, "it is not running; the user service "+setup.Unit+" no longer starts at login")
		return &s, false
	case run.dry:
		run.step(what, management.SwitchStepWould, describeRunner(runner))
		return nil, false
	}
	s, err := c.cpaCtl.stop(ctx, env, runner)
	if err != nil {
		if s.Exe != "" {
			run.onFail(func(ctx context.Context) { c.startCPAAgain(ctx, run, s, setup.Address) })
		}
		run.fail(ctx, what, err)
		return nil, true
	}
	st := &s
	run.onFail(func(ctx context.Context) { c.startCPAAgain(ctx, run, *st, setup.Address) })
	detail := describeRunner(runner)
	if setup.Unit != "" && runner.Unit == "" {
		u, err := c.cpaCtl.stop(ctx, env, &cpa.Runner{Unit: setup.Unit})
		if err != nil {
			run.fail(ctx, what, err)
			return nil, true
		}
		if u.WasEnabled {
			st.Unit, st.WasEnabled, st.Idle = u.Unit, true, true
			detail += "; the user service " + setup.Unit + " no longer starts at login"
		}
	}
	run.step(what, management.SwitchStepDone, detail)
	return st, false
}

func (c *Core) takeAddress(ctx context.Context, run *switchRun, addr, before string) bool {
	take := "answer on " + displayAddress(addr)
	if c.boundFor(addr) != "" {
		run.step(take, management.SwitchStepSkipped, "pluxy already answers there")
		return false
	}
	if held := c.boundOnPort(addr); held != "" {
		run.step(take, management.SwitchStepSkipped, "pluxy already answers on port "+portOf(held)+" of "+displayAddress(held))
		run.rep.Address = before
		run.rep.Advice = append(run.rep.Advice, "CLIProxyAPI answered on "+displayAddress(addr)+"; pluxy answers on "+before+", so tools on this computer keep working. For tools on other computers, set \"listen\": \""+addr+"\" in pluxy's config file and restart pluxy.")
		return false
	}
	if run.dry {
		run.step(take, management.SwitchStepWould, "where CLIProxyAPI answered, so tools set up for it reach pluxy")
		return false
	}
	bound, err := c.listenWhenFree(ctx, addr)
	if err != nil {
		run.fail(ctx, take, err)
		return true
	}
	c.setTaken(addr, bound)
	run.onFail(func(context.Context) {
		c.setTaken(addr, "")
		_ = c.listeners.Close(bound)
	})
	if err := c.setListen(addr); err != nil {
		run.fail(ctx, take, err)
		return true
	}
	run.onFail(func(context.Context) {
		c.setTaken(before, c.boundFor(before))
		_ = c.setListen(before)
	})
	if err := checkAnswers(ctx, bound, c.Config().TLS.Enable); err != nil {
		run.fail(ctx, take, err)
		return true
	}
	run.step(take, management.SwitchStepDone, "where CLIProxyAPI answered, so tools set up for it reach pluxy")
	return false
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
	status := management.SwitchStepDone
	if req.DryRun {
		status = management.SwitchStepWould
	}

	const handBack = "hand the sign-ins back to CLIProxyAPI"
	plan, err := c.planHandBack(rec)
	if err != nil {
		return run.fail(ctx, handBack, err), nil
	}

	move := "answer on " + displayAddress(rec.Before) + " again"
	if req.DryRun {
		run.step(move, management.SwitchStepWould, "and leave "+displayAddress(rec.Address)+" to CLIProxyAPI")
	} else {
		to, err := c.moveOff(rec)
		if err != nil {
			return run.fail(ctx, move, err), nil
		}
		run.onFail(func(ctx context.Context) {
			if err := c.moveBack(ctx, rec, to); err != nil {
				run.step("answer on "+displayAddress(rec.Address)+" again", management.SwitchStepFailed, err.Error())
				return
			}
			run.rep.Address = rec.Address
			run.step("answer on "+displayAddress(rec.Address)+" again", management.SwitchStepUndone, "pluxy keeps CLIProxyAPI's place; switch back again once the failed step is fixed")
		})
		run.rep.Address = to
		if to != rec.Before {
			move = "answer on " + displayAddress(to)
		}
		run.step(move, management.SwitchStepDone, "and leave "+displayAddress(rec.Address)+" to CLIProxyAPI")
	}

	if len(rec.Accounts) == 0 {
		run.step(handBack, management.SwitchStepSkipped, "no account shares a sign-in with CLIProxyAPI")
	} else {
		const turnOff = "turn off the accounts that share a sign-in with CLIProxyAPI"
		if !req.DryRun {
			off, err := c.turnOffShared(ctx, rec.AuthDir, rec.Accounts)
			run.onFail(func(context.Context) {
				if on, err := c.turnOnAgain(rec.AuthDir, off); err != nil {
					run.step(turnOff, management.SwitchStepFailed, err.Error())
				} else if len(on) > 0 {
					run.step(turnOff, management.SwitchStepUndone, strings.Join(on, ", "))
				}
			})
			if err != nil {
				return run.fail(ctx, turnOff, err), nil
			}
		}
		run.step(turnOff, status, strings.Join(accountIDs(rec.Accounts), ", ")+": so pluxy and CLIProxyAPI never renew the same sign-in")
		handed := plan.renewed()
		if !req.DryRun {
			if handed, err = c.handLoginsBack(rec, plan); err != nil {
				if serr := c.saveSwitch(rec); serr != nil {
					err = fmt.Errorf("%w; recording the files already written: %v", err, serr)
				}
				return run.fail(ctx, handBack, err), nil
			}
		}
		detail := fmt.Sprintf("%d of %d auth files get the sign-in pluxy renewed since; the rest are as pluxy found them", handed, plan.files())
		if n := plan.changedSince(); n > 0 {
			detail += fmt.Sprintf(" (%d changed since the switch, so pluxy left them alone)", n)
		}
		run.step(handBack, status, detail)
	}

	startFailed := false
	switch {
	case rec.CPA == nil:
		run.step("start CLIProxyAPI", management.SwitchStepSkipped, "it was not running when pluxy took over")
	case rec.CPA.App != "":
		run.step("start CLIProxyAPI", management.SwitchStepSkipped, "open "+rec.CPA.App+" and start its core: it ran CLIProxyAPI")
	case req.DryRun:
		run.step("start CLIProxyAPI", management.SwitchStepWould, describeStart(*rec.CPA))
	default:
		if err := c.cpaCtl.start(ctx, *rec.CPA, LogsDir(c.opts.ConfigPath), rec.Address); err != nil {
			startFailed = true
			run.step("start CLIProxyAPI", management.SwitchStepFailed, err.Error())
			run.rep.Advice = append(run.rep.Advice, "pluxy left "+displayAddress(rec.Address)+" and the shared sign-ins to CLIProxyAPI, but CLIProxyAPI did not start: start "+describeStart(*rec.CPA)+" yourself.")
		} else {
			run.step("start CLIProxyAPI", management.SwitchStepDone, describeStart(*rec.CPA))
		}
	}
	if !req.DryRun {
		if err := os.Remove(c.switchPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			run.step("forget the switch", management.SwitchStepFailed, err.Error())
			return run.rep, nil
		}
		run.rep.Done = !startFailed
	}
	return run.rep, nil
}

func (c *Core) moveOff(rec *switchRecord) (string, error) {
	old := c.boundOnPort(rec.Address)
	to, added := rec.Before, ""
	if samePort(rec.Before, rec.Address) {
		host, _, _ := net.SplitHostPort(rec.Before)
		if everyHost(host) {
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

func (c *Core) moveBack(ctx context.Context, rec *switchRecord, to string) error {
	bound := c.boundFor(rec.Address)
	if bound == "" {
		var err error
		if bound, err = c.listenWhenFree(ctx, rec.Address); err != nil {
			return err
		}
	}
	c.setTaken(rec.Address, bound)
	if err := c.setListen(rec.Address); err != nil {
		return err
	}
	if to != rec.Before && !sameAddress(to, rec.Address) {
		c.setTaken(to, "")
		_ = c.listeners.Close(to)
	}
	return nil
}

func (c *Core) startCPAAgain(ctx context.Context, run *switchRun, s cpaStart, addr string) {
	if s.App != "" {
		run.step("start CLIProxyAPI again", management.SwitchStepSkipped, "open "+s.App+" and start its core")
		return
	}
	if err := c.cpaCtl.start(ctx, s, LogsDir(c.opts.ConfigPath), addr); err != nil {
		run.step("start CLIProxyAPI again", management.SwitchStepFailed, err.Error())
		return
	}
	run.step("start CLIProxyAPI again", management.SwitchStepUndone, describeStart(s))
}

func canonicalDir(dir string) string {
	dir = filepath.Clean(dir)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

func (c *Core) checkSameScheme(s cpa.Setup) error {
	mine := c.Config().TLS.Enable
	if s.TLS == mine {
		return nil
	}
	theirs, ours := "HTTPS", "plain HTTP"
	if mine {
		theirs, ours = ours, theirs
	}
	return &editError{http.StatusConflict, "conflict", fmt.Sprintf(
		"CLIProxyAPI answers with %s and this core with %s, which it cannot change while it runs, so tools set up for CLIProxyAPI would fail: import the setup (pluxy setup import), set pluxy's tls to match, restart pluxy, then switch", theirs, ours)}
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

func everyHost(h string) bool { return h == "" || h == "0.0.0.0" || h == "::" }

func hostKey(h string) string {
	h = strings.ToLower(h)
	if h == "localhost" {
		return "127.0.0.1"
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.String()
	}
	return h
}

func displayAddress(a string) string {
	host, port, err := net.SplitHostPort(a)
	if err != nil {
		return a
	}
	if everyHost(host) {
		return "port " + port + " on every network address"
	}
	return a
}

func (c *Core) boundOnPort(addr string) string {
	if b := c.boundFor(addr); b != "" {
		return b
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	for _, b := range c.listeners.Addrs() {
		hb, pb, err := net.SplitHostPort(b)
		if err != nil || pb != port {
			continue
		}
		if everyHost(hb) || everyHost(host) && hostKey(hb) == "127.0.0.1" {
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
	if everyHost(ha) || everyHost(hb) {
		return everyHost(ha) && everyHost(hb)
	}
	return hostKey(ha) == hostKey(hb)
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
	switch {
	case s.Exe != "" && s.Unit != "" && s.WasEnabled:
		return s.Exe + " in " + s.Cwd + "; the user service " + s.Unit + " starts at login again"
	case s.Exe != "":
		return s.Exe + " in " + s.Cwd
	case s.Unit != "" && s.Idle:
		return "the user service " + s.Unit + ", which starts at login again; it was not running when pluxy took over"
	case s.Unit != "" && s.WasEnabled:
		return "the user service " + s.Unit + ", which starts at login again"
	}
	return "the user service " + s.Unit
}

func (c *Core) switchAdvice(s cpa.Setup, r *cpa.Runner, answers string) []string {
	var out []string
	switch {
	case r != nil && r.App != "":
		out = append(out, r.App+" starts CLIProxyAPI again when it opens. Turn off its start at login, or quit it, so it does not try to take "+displayAddress(s.Address)+" back.")
	case s.Autostart != "":
		out = append(out, "The program that "+s.Autostart+" opens at login starts CLIProxyAPI. Turn off its start at login, or quit it, so it does not try to take "+displayAddress(s.Address)+" back.")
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
		manage.WriteJSON(w, http.StatusOK, rep)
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
		manage.WriteJSON(w, http.StatusOK, rep)
	})
}
