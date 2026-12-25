package core

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/cpa"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
)

const (
	switchFileName    = "cpa-switch.json"
	switchBackName    = "cpa-switch-back.json"
	switchBackupDir   = "cpa-switch-backup"
	switchFileFormat  = 2
	switchFirstFormat = 1
	switchPortWait    = 15 * time.Second
	switchUndoWait    = 30 * time.Second
)

type Listeners interface {
	Listen(addr string) (bound string, err error)
	Close(bound string) error
	Swap(bound, addr string) (now string, err error)
	Addrs() []string
}

type cpaControl interface {
	stop(ctx context.Context, env cpa.Env, r *cpa.Runner) (cpaStart, error)
	enabled(ctx context.Context, unit string) bool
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
	Env        []string `json:"env,omitempty"`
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

func (c *Core) SetListeners(l Listeners) {
	c.switchMu.Lock()
	c.listeners = l
	c.switchMu.Unlock()
}

func (c *Core) switchPath() string { return filepath.Join(StateDir(c.opts.ConfigPath), switchFileName) }

func (c *Core) loadSwitch() (*switchRecord, error) {
	b, err := private.ReadFile(c.switchPath())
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
	switch rec.Format {
	case switchFileFormat:
	case switchFirstFormat:
		rec.Format = switchFileFormat
		if err := c.saveSwitch(&rec); err != nil {
			return nil, err
		}
		log.Printf("migrate: %s was written as format %d and is saved as format %d; the sign-ins it linked have no fingerprint to hand back by, so switching back leaves those auth files as CLIProxyAPI has them", c.switchPath(), switchFirstFormat, switchFileFormat)
	default:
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
	return c.takenBound(listen) != ""
}

func (c *Core) takenBound(listen string) string {
	c.takenMu.Lock()
	defer c.takenMu.Unlock()
	return c.taken[listen]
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

type switchStep struct {
	what, detail string
	skip, hidden bool
	act          func(ctx context.Context, s *switchStep) error
}

type switchPlan struct {
	steps      []*switchStep
	address    string
	linkNotes  []string
	takeAdvice []string
	stayOff    []string
	cpaAdvice  []string
	imp        management.ImportReport
}

func (p *switchPlan) advice() []string {
	return slices.Concat(p.linkNotes, p.takeAdvice, p.stayOff, p.cpaAdvice)
}

type switchState struct {
	env     cpa.Env
	setup   cpa.Setup
	runner  *cpa.Runner
	authDir string
	answers string
	before  string
	known   []switchAccount
	started *cpaStart
	linked  []linkedLogin
}

func (c *Core) SwitchFromCPA(ctx context.Context, req management.SwitchRequest, check versionCheck) (management.SwitchReport, error) {
	c.switchMu.Lock()
	defer c.switchMu.Unlock()
	if !req.DryRun {
		if err := c.checkOnDisk(check); err != nil {
			return management.SwitchReport{}, err
		}
	}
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
	st := &switchState{env: c.cpaEnvironment()}
	if st.setup, err = cpa.Load(st.env, asked); err != nil {
		return management.SwitchReport{}, &editError{http.StatusBadRequest, "invalid_request", err.Error()}
	}
	runners := cpa.Runners(st.env, st.setup.Config)
	if len(runners) > 1 {
		return management.SwitchReport{}, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("%d programs run CLIProxyAPI with %s; stop all but one, then switch", len(runners), st.setup.Config)}
	}
	if len(runners) == 1 {
		st.runner = runners[0]
	}
	if st.runner != nil && st.runner.System {
		return management.SwitchReport{}, &editError{http.StatusConflict, "conflict",
			fmt.Sprintf("CLIProxyAPI runs as the system service %s, which only an administrator can stop: run sudo systemctl disable --now %s, then switch again", st.runner.Unit, st.runner.Unit)}
	}
	if err := c.checkSameScheme(st.setup); err != nil {
		return management.SwitchReport{}, err
	}
	if err := c.checkAddressFree(st.setup.Address, st.runner); err != nil {
		return management.SwitchReport{}, err
	}
	st.authDir = st.setup.AuthDir
	if req.AuthDir != "" {
		if st.authDir, err = server.ExpandHome(req.AuthDir); err != nil {
			return management.SwitchReport{}, &editError{http.StatusBadRequest, "invalid_request", err.Error()}
		}
	}
	st.authDir = canonicalDir(st.authDir)
	st.answers = st.setup.Address
	if c.boundFor(st.setup.Address) == "" && c.boundOnPort(st.setup.Address) != "" {
		st.answers, _ = c.setupCoreTarget()
	}
	st.before, _ = c.setupCoreTarget()
	st.known = c.loadTurnedOff()[st.authDir]

	run := &switchRun{dry: req.DryRun}
	plan, err := c.planSwitch(ctx, run, st)
	if err != nil {
		return management.SwitchReport{}, err
	}
	run.rep = management.SwitchReport{DryRun: req.DryRun, Address: plan.address, Steps: []management.SwitchStep{}, Advice: []string{}}
	if run.dry {
		run.rep.Import = &plan.imp
	}
	for _, s := range plan.steps {
		switch {
		case run.dry && s.hidden:
			continue
		case s.skip:
			run.step(s.what, management.SwitchStepSkipped, s.detail)
			continue
		case run.dry:
			run.step(s.what, management.SwitchStepWould, s.detail)
			continue
		}
		if err := s.act(ctx, s); err != nil {
			return run.fail(ctx, s.what, err), nil
		}
		switch {
		case s.hidden:
		case s.skip:
			run.step(s.what, management.SwitchStepSkipped, s.detail)
		default:
			run.step(s.what, management.SwitchStepDone, s.detail)
		}
	}
	if !run.dry {
		rec := &switchRecord{Format: switchFileFormat, At: time.Now().UTC(), Config: st.setup.Config, AuthDir: st.authDir,
			Address: plan.address, Before: st.before, CPA: st.started, Accounts: linkedAccounts(st.linked)}
		if err := c.saveSwitch(rec); err != nil {
			return run.fail(ctx, "record the switch", err), nil
		}
		run.rep.Done = true
	}
	run.rep.Advice = append(run.rep.Advice, plan.advice()...)
	return run.rep, nil
}

func homeFollowed(home, why string) string {
	return fmt.Sprintf("it is managed on your home %s while this pluxy is linked to it, and this device installs what the home has turned on; %s", home, why)
}

func importCounts(imp management.ImportReport) string {
	return fmt.Sprintf("%d brought, %d set differently, %d left out", len(imp.Brought), len(imp.Changed), len(imp.NotBrought))
}

func (c *Core) planSwitch(ctx context.Context, run *switchRun, st *switchState) (*switchPlan, error) {
	importReq := management.SetupImportRequest{Config: st.setup.Config, AuthDir: st.authDir, DryRun: true}
	imp, err := c.importCPA(importReq, st.answers, st.known, nil)
	if err != nil {
		return nil, err
	}
	linked, notes, err := c.linkLogins(st.authDir, st.known)
	if err != nil {
		return nil, &editError{http.StatusConflict, "conflict", "reading CLIProxyAPI's auth folder: " + err.Error()}
	}
	p := &switchPlan{imp: imp, address: st.setup.Address, linkNotes: notes}

	offered := c.registryOffers(ctx)
	for _, need := range imp.Needs {
		unused := "no registry of this core offers it; " + need.Why
		if home := c.homeOfPackage(need.Pick); home != "" {
			p.steps = append(p.steps, &switchStep{what: "install " + need.Pick, skip: true, detail: homeFollowed(home, need.Why)})
			continue
		}
		if !offered(need.Pick) {
			p.steps = append(p.steps, &switchStep{what: "install " + need.Pick, skip: true, detail: unused})
			continue
		}
		p.steps = append(p.steps, &switchStep{what: "install " + need.Pick, detail: need.Why, act: func(ctx context.Context, s *switchStep) error {
			_, err := c.installPackage(ctx, InstallRequest{ID: need.Pick, Enable: true}, true)
			if errors.Is(err, packages.ErrNotFound) {
				s.skip, s.detail = true, unused
				return nil
			}
			return err
		}})
	}

	p.steps = append(p.steps, c.planStop(ctx, run, st))

	p.steps = append(p.steps, &switchStep{what: "import", detail: importCounts(imp), act: func(ctx context.Context, s *switchStep) error {
		importReq.DryRun = false
		got, err := c.importCPA(importReq, st.answers, st.known, nil)
		if err != nil {
			return err
		}
		run.rep.Import, s.detail = &got, importCounts(got)
		const turnOff = "turn off the accounts that share a sign-in with CLIProxyAPI"
		run.onFail(func(ctx context.Context) {
			linked := st.linked
			if linked == nil {
				var err error
				if linked, _, err = c.linkLogins(st.authDir, st.known); err != nil {
					run.step(turnOff, management.SwitchStepFailed, "pluxy could not tell which accounts share a sign-in with CLIProxyAPI, so they stay on: "+err.Error())
					return
				}
			}
			if off, err := c.turnOffShared(ctx, st.authDir, linkedAccounts(linked)); err != nil {
				run.step(turnOff, management.SwitchStepFailed, err.Error())
			} else if len(off) > 0 {
				run.step(turnOff, management.SwitchStepUndone, strings.Join(off, ", ")+": so pluxy and CLIProxyAPI never renew the same sign-in")
			}
		})
		if st.linked, _, err = c.linkLogins(st.authDir, st.known); err != nil {
			return fmt.Errorf("finding the accounts that share a sign-in with CLIProxyAPI: %w", err)
		}
		return nil
	}})

	p.steps = append(p.steps, c.planTake(run, p, st))

	on, stayOff := c.sharedToTurnOn(st.known, linked)
	p.stayOff = stayOffNotes(stayOff)
	if len(st.known) > 0 {
		turnOn := &switchStep{what: "turn the shared accounts on again", detail: turnedOnDetail(accountIDs(on)), hidden: len(on) == 0,
			act: func(ctx context.Context, s *switchStep) error {
				ids, notes, err := c.turnOnShared(ctx, st.authDir, st.known, st.linked)
				if err != nil {
					return err
				}
				p.stayOff = notes
				switch {
				case len(ids) > 0:
					s.hidden, s.skip, s.detail = false, false, turnedOnDetail(ids)
				case !s.hidden:
					s.skip, s.detail = true, "no account switching back turned off still shares a sign-in with CLIProxyAPI"
				}
				return nil
			}}
		p.steps = append(p.steps, turnOn)
	}
	p.cpaAdvice = c.switchAdvice(st.setup, st.runner, p.address)
	return p, nil
}

func (c *Core) registryOffers(ctx context.Context) func(id string) bool {
	in := c.installer(c.Config())
	var indexes []*packages.Index
	read, unreadable := false, false
	return func(id string) bool {
		if !read {
			read = true
			for _, r := range in.Registries {
				ix, err := packages.ReadIndex(ctx, in.Client, r, in.Verifier)
				if err != nil {
					unreadable = true
					continue
				}
				indexes = append(indexes, ix)
			}
		}
		for _, ix := range indexes {
			if _, ok := ix.Packages[id]; ok {
				return true
			}
		}
		return unreadable
	}
}

func turnedOnDetail(ids []string) string {
	return strings.Join(ids, ", ") + ": switching back had turned them off"
}

func (c *Core) planStop(ctx context.Context, run *switchRun, st *switchState) *switchStep {
	const what = "stop CLIProxyAPI"
	setup, runner := st.setup, st.runner
	if runner == nil {
		if setup.Unit == "" || !c.cpaCtl.enabled(ctx, setup.Unit) {
			return &switchStep{what: what, skip: true, detail: "it is not running"}
		}
		return &switchStep{what: what, detail: "it is not running; the user service " + setup.Unit + " no longer starts at login",
			act: func(ctx context.Context, _ *switchStep) error {
				s, err := c.cpaCtl.stop(ctx, st.env, &cpa.Runner{Unit: setup.Unit})
				if err != nil {
					return err
				}
				s.Idle = true
				st.started = &s
				run.onFail(func(ctx context.Context) { c.startCPAAgain(ctx, run, s, setup.Config, setup.Address) })
				return nil
			}}
	}
	ownUnitOff := runner.Unit != "" && c.cpaCtl.enabled(ctx, runner.Unit)
	otherUnitOff := runner.Unit == "" && setup.Unit != "" && c.cpaCtl.enabled(ctx, setup.Unit)
	detail := describeRunner(runner, ownUnitOff)
	if otherUnitOff {
		detail += "; the user service " + setup.Unit + " no longer starts at login"
	}
	return &switchStep{what: what, detail: detail, act: func(ctx context.Context, _ *switchStep) error {
		var env []string
		if runner.Unit == "" {
			env = cpa.Environ(st.env, runner)
		}
		s, err := c.cpaCtl.stop(ctx, st.env, runner)
		s.Env = env
		if err != nil {
			if s.Exe != "" {
				run.onFail(func(ctx context.Context) { c.startCPAAgain(ctx, run, s, setup.Config, setup.Address) })
			}
			return err
		}
		st.started = &s
		run.onFail(func(ctx context.Context) { c.startCPAAgain(ctx, run, *st.started, setup.Config, setup.Address) })
		if otherUnitOff {
			u, err := c.cpaCtl.stop(ctx, st.env, &cpa.Runner{Unit: setup.Unit})
			if err != nil {
				return err
			}
			if u.WasEnabled {
				st.started.Unit, st.started.WasEnabled, st.started.Idle = u.Unit, true, true
			}
		}
		return nil
	}}
}

func (c *Core) planTake(run *switchRun, p *switchPlan, st *switchState) *switchStep {
	addr := st.setup.Address
	take := "answer on " + displayAddress(addr)
	if c.boundFor(addr) != "" {
		return &switchStep{what: take, skip: true, detail: "pluxy already answers there"}
	}
	if held := c.boundOnPort(addr); held != "" {
		p.address = st.before
		p.takeAdvice = append(p.takeAdvice, "CLIProxyAPI answered on "+displayAddress(addr)+"; pluxy answers on "+st.before+", so tools on this computer keep working. For tools on other computers, set \"listen\": \""+addr+"\" in pluxy's config file and restart pluxy.")
		return &switchStep{what: take, skip: true, detail: "pluxy already answers on port " + portOf(held) + " of " + displayAddress(held)}
	}
	return &switchStep{what: take, detail: "where CLIProxyAPI answered, so tools set up for it reach pluxy", act: func(ctx context.Context, _ *switchStep) error {
		bound, err := c.listenWhenFree(ctx, addr)
		if err != nil {
			return err
		}
		c.setTaken(addr, bound)
		run.onFail(func(context.Context) {
			c.setTaken(addr, "")
			_ = c.listeners.Close(bound)
		})
		if err := c.setListen(addr); err != nil {
			return err
		}
		run.onFail(func(context.Context) {
			c.setTaken(st.before, c.boundFor(st.before))
			_ = c.setListen(st.before)
		})
		return CheckAnswers(ctx, bound, c.Config().TLS.Enable)
	}}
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
	case req.DryRun:
		if rs := cpa.Runners(c.cpaEnvironment(), rec.Config); len(rs) > 0 {
			run.step("start CLIProxyAPI", management.SwitchStepSkipped, alreadyRuns(rs[0].PID))
			if keptFromLogin(*rec.CPA) {
				run.step(atLoginAgain(*rec.CPA), management.SwitchStepWould, keptByTheSwitch)
			}
		} else {
			run.step("start CLIProxyAPI", management.SwitchStepWould, describeStart(*rec.CPA))
		}
	default:
		if pid, err := c.startCPA(ctx, *rec.CPA, rec.Config, rec.Address); err != nil {
			startFailed = true
			run.step("start CLIProxyAPI", management.SwitchStepFailed, err.Error())
			run.rep.Advice = append(run.rep.Advice, "pluxy left "+displayAddress(rec.Address)+" and the shared sign-ins to CLIProxyAPI, but CLIProxyAPI did not start: start "+describeStart(*rec.CPA)+" yourself.")
		} else if pid != 0 {
			run.step("start CLIProxyAPI", management.SwitchStepSkipped, alreadyRuns(pid))
			if !c.startAtLoginAgain(ctx, run, *rec.CPA, rec.Address, management.SwitchStepDone) {
				startFailed = true
			}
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

func (c *Core) startCPA(ctx context.Context, s cpaStart, config, addr string) (running int, err error) {
	if rs := cpa.Runners(c.cpaEnvironment(), config); len(rs) > 0 {
		return rs[0].PID, nil
	}
	return 0, c.cpaCtl.start(ctx, s, LogsDir(c.opts.ConfigPath), addr)
}

const keptByTheSwitch = "the switch kept it from starting at login"

func alreadyRuns(pid int) string { return fmt.Sprintf("it already runs (PID %d)", pid) }

func keptFromLogin(s cpaStart) bool { return s.Unit != "" && s.WasEnabled }

func atLoginAgain(s cpaStart) string { return "start the user service " + s.Unit + " at login again" }

func (c *Core) startAtLoginAgain(ctx context.Context, run *switchRun, s cpaStart, addr, status string) bool {
	if !keptFromLogin(s) {
		return true
	}
	if err := c.cpaCtl.start(ctx, cpaStart{Unit: s.Unit, WasEnabled: true, Idle: true}, LogsDir(c.opts.ConfigPath), addr); err != nil {
		run.step(atLoginAgain(s), management.SwitchStepFailed, err.Error())
		run.rep.Advice = append(run.rep.Advice, "CLIProxyAPI runs, but its user service does not start at login: run systemctl --user enable "+s.Unit)
		return false
	}
	run.step(atLoginAgain(s), status, keptByTheSwitch)
	return true
}

func (c *Core) startCPAAgain(ctx context.Context, run *switchRun, s cpaStart, config, addr string) {
	const what = "start CLIProxyAPI again"
	pid, err := c.startCPA(ctx, s, config, addr)
	switch {
	case err != nil:
		run.step(what, management.SwitchStepFailed, err.Error())
	case pid != 0:
		run.step(what, management.SwitchStepSkipped, alreadyRuns(pid))
		c.startAtLoginAgain(ctx, run, s, addr, management.SwitchStepUndone)
	default:
		run.step(what, management.SwitchStepUndone, describeStart(s))
	}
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
		"CLIProxyAPI answers with %s and this core with %s, which it cannot change while it runs, so tools set up for CLIProxyAPI would fail: import the setup (pluxy import cpa <config.yaml>), set pluxy's tls to match, restart pluxy, then switch", theirs, ours)}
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
	return c.WriteConfig("switched from CLIProxyAPI", c.edit(func(d *configdoc.Doc) error {
		return setValue(d, addr, "listen")
	}))
}

func (c *Core) boundFor(addr string) string {
	if b := c.takenBound(addr); b != "" {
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
	if ip := net.ParseIP(h); ip != nil {
		return ip.String()
	}
	if thismachine.IsLoopback(h) {
		return "127.0.0.1"
	}
	return strings.ToLower(h)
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

func CheckAnswers(ctx context.Context, bound string, secure bool) error {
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

func describeRunner(r *cpa.Runner, unitOff bool) string {
	switch {
	case r.Unit != "" && unitOff:
		return fmt.Sprintf("the user service %s (PID %d), which is also kept from starting at login", r.Unit, r.PID)
	case r.Unit != "":
		return fmt.Sprintf("the user service %s (PID %d)", r.Unit, r.PID)
	case r.App != "":
		return fmt.Sprintf("the program %s started (PID %d)", r.App, r.PID)
	default:
		return fmt.Sprintf("%s (PID %d)", filepath.Base(r.Exe), r.PID)
	}
}

func describeStart(s cpaStart) string {
	switch {
	case s.Exe != "" && s.App != "":
		return s.Exe + " in " + s.Cwd + ", which " + s.App + " shows as its core"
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
		out = append(out, r.App+" tries to start CLIProxyAPI again for a few seconds and then shows it as failed, and starts it again the next time it opens. Quit it, or turn off its start at login, so it does not try to take "+displayAddress(s.Address)+" back.")
	case s.Autostart != "":
		out = append(out, "The program that "+s.Autostart+" opens at login starts CLIProxyAPI. Turn off its start at login, or quit it, so it does not try to take "+displayAddress(s.Address)+" back.")
	}
	if host, _, err := net.SplitHostPort(answers); err == nil && answers == s.Address && !thismachine.IsLoopback(host) {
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
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		rep, err := c.SwitchFromCPA(r.Context(), req, c.ifMatchCheck(r))
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, rep)
	})
	m.Handle("POST /setup/switch/back", func(w http.ResponseWriter, r *http.Request) {
		var req management.SwitchBackRequest
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		rep, err := c.SwitchBack(r.Context(), req)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, rep)
	})
}

func (c *Core) runsAsService() bool {
	sd, err := service.New(os.Getenv)
	if err != nil {
		return false
	}
	u, found, err := sd.ReadUnit()
	if err != nil || !found {
		return false
	}
	a, errA := filepath.Abs(u.Config)
	b, errB := filepath.Abs(c.opts.ConfigPath)
	return errA == nil && errB == nil && service.SameConfig(a, b)
}
