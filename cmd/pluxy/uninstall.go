package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/network"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/selfupdate"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/management"
)

var uninstallCommands = []command{
	{words: "stop", routes: []string{"POST /stop"},
		summary: "stop pluxy running on this computer: its background service, else its process, until pluxy start starts it again",
		run:     runStop},
	{words: "uninstall", noCore: true,
		summary: "take pluxy off this computer: put back the coding tools' settings, stop and remove the background service, remove the extensions, then pluxy's config and sign-ins, and the program install.sh placed",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.BoolVar(&o.yes, "yes", false, "ask nothing: take everything out, the config and sign-ins too unless --keep-data is given")
			fs.BoolVar(&o.keepData, "keep-data", false, "keep pluxy's config, sign-ins, usage and logs, so a later install finds them")
		},
		run: runUninstall},
}

func init() {
	commands = append(commands, uninstallCommands...)
}

const stopWait = 30 * time.Second

func runStop(x *invocation) error {
	if x.target.config != "" {
		if sd, err := openService(x); err == nil {
			u, found, err := sd.ReadUnit()
			if err == nil && found && service.SameConfig(u.Config, absPath(x.target.config)) {
				if st, err := sd.State(x.ctx); err == nil && st.Running() {
					return serviceControl("stop")(x)
				}
			}
		}
	}
	if err := x.call(http.MethodPost, "/stop", nil, nil, nil, nil); err != nil {
		return err
	}
	if err := waitStopped(x.ctx, x.target); err != nil {
		return err
	}
	if !x.json && x.target.configFrom == fromApp {
		x.printf("pluxy at %s, the desktop app's core, is stopped. Restart the desktop app to run it again (or, without the app: pluxy serve -config %s).\n", x.cell(x.target.url), x.cell(quoteArg(x.target.config)))
	} else if !x.json {
		x.printf("pluxy at %s is stopped. To start it again: %s\n", x.cell(x.target.url), x.cell(x.target.startCommand()))
	}
	return nil
}

func coreStopped(ctx context.Context, t target) (bool, error) {
	err := probeHealth(ctx, t)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	const wsaeconnrefused = syscall.Errno(10061)
	if errors.Is(err, syscall.ECONNREFUSED) || runtime.GOOS == "windows" && errors.Is(err, wsaeconnrefused) {
		return true, nil
	}
	return false, err
}

func waitStopped(ctx context.Context, t target) error {
	deadline := time.Now().Add(stopWait)
	for {
		if stopped, err := coreStopped(ctx, t); stopped || err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("pluxy at %s was asked to stop and still answers after %s", t.url, stopWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

type uninstallKept struct {
	What string `json:"what"`
	Why  string `json:"why"`
}

type uninstallFailed struct {
	What  string `json:"what"`
	Error string `json:"error"`
}

type uninstallReport struct {
	Config  string            `json:"config"`
	Done    []string          `json:"done"`
	Kept    []uninstallKept   `json:"kept,omitempty"`
	Failed  []uninstallFailed `json:"failed,omitempty"`
	Program string            `json:"program,omitempty"`
}

type uninstaller struct {
	x        *invocation
	config   string
	dir      string
	cfg      *server.Config
	sd       service.Manager
	unit     service.Unit
	unitMine bool
	target   target
	client   *management.Client
	running  bool
	pkgs     []management.Package
	shares   []core.Share
	started  bool
	stuck    bool
	keepData bool
	report   uninstallReport

	addonsInUse    []string
	install        *selfupdate.Receipt
	installErr     error
	programRemoved bool
	unpacked       string
}

func runUninstall(x *invocation) error {
	if !x.opts.yes && !x.prompts() {
		return usageError{"uninstall takes pluxy off this computer: pass --yes, or run it on a terminal to be asked"}
	}
	getenv := x.getenv
	x.getenv = func(k string) string {
		if k == "PLUXY_URL" || k == "PLUXY_MANAGEMENT_KEY" {
			return ""
		}
		return getenv(k)
	}
	config, _, err := serviceConfig(x)
	if err != nil {
		return err
	}
	u := &uninstaller{x: x, config: config, dir: filepath.Dir(config), keepData: x.opts.keepData}
	u.report.Config = config
	return u.run()
}

func (u *uninstaller) did(format string, a ...any) {
	line := fmt.Sprintf(format, a...)
	u.report.Done = append(u.report.Done, line)
	if !u.x.json {
		u.x.printf("%s\n", u.x.cell(line))
	}
}

func (u *uninstaller) failed(what string, err error) {
	u.report.Failed = append(u.report.Failed, uninstallFailed{What: what, Error: err.Error()})
}

func (u *uninstaller) kept(what, why string) {
	u.report.Kept = append(u.report.Kept, uninstallKept{What: what, Why: why})
}

func (u *uninstaller) load() error {
	x := u.x
	u.loadInstall()
	if _, err := os.Stat(u.config); err == nil {
		cfg, err := server.LoadConfig(u.config)
		if err != nil {
			return core.ScrubConfigError(u.config, err)
		}
		u.cfg = cfg
		u.shares = core.Shares(u.config, x.getenv)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if sd, err := openService(x); err == nil {
		unit, found, err := sd.ReadUnit()
		if err != nil {
			return err
		}
		u.sd = sd
		if found {
			if service.SameConfig(unit.Config, u.config) {
				u.unit, u.unitMine = unit, true
			} else {
				_, place := sd.Where()
				u.kept(place, "the background service runs another pluxy, with the config "+unit.Config)
			}
		}
	}
	if u.cfg == nil {
		return nil
	}
	t, err := findCore(where{configFlag: u.config, getenv: x.getenv})
	if err == nil {
		err = t.missingKey()
	}
	if t.url == "" {
		return x.ctx.Err()
	}
	if stopped, probeErr := coreStopped(x.ctx, t); stopped || probeErr != nil {
		return probeErr
	}
	if err != nil {
		return err
	}
	u.target, u.running = t, true
	u.client = &management.Client{URL: t.url, Key: t.key, HTTP: t.http}
	if u.pkgs, err = u.client.Packages(x.ctx); err != nil {
		return fmt.Errorf("asking core which extensions are installed: %w", err)
	}
	return nil
}

func (u *uninstaller) connected() ([]management.SetupClient, error) {
	if u.cfg == nil {
		return nil, nil
	}
	entries, err := os.ReadDir(filepath.Join(core.StateDir(u.config), "tools"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []management.SetupClient
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && !strings.HasSuffix(id, ".earlier") {
			out = append(out, management.SetupClient{ID: id, Name: cmpOr(core.ClientToolName(id), id)})
		}
	}
	return out, nil
}

func (u *uninstaller) hasPackages() bool {
	if u.running {
		return len(u.pkgs) > 0
	}
	if u.cfg == nil {
		return false
	}
	entries, _ := os.ReadDir(u.cfg.Packages.Dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !strings.HasPrefix(e.Name(), ".") })
}

func (u *uninstaller) run() error {
	x := u.x
	if err := u.load(); err != nil {
		return err
	}
	if u.cfg == nil && !u.unitMine && u.install == nil && u.installErr == nil {
		if x.json {
			return x.emitReport(u.report)
		}
		x.printf("Nothing to uninstall: there is no pluxy config at %s and no background service for it.\n", x.cell(u.config))
		return nil
	}
	tools, err := u.connected()
	if err != nil {
		return err
	}
	if !u.confirmPlan(tools) {
		x.eprintf("Nothing was changed.\n")
		return nil
	}
	started := u.ensureCore(tools)
	if err := u.unshare(); err != nil {
		u.stopStartedCore()
		return u.finish(err)
	}
	if started != nil {
		return u.finish(started)
	}
	if err := u.disconnect(tools); err != nil {
		u.stopStartedCore()
		return u.finish(err)
	}
	u.removeExtensions()
	u.stop()
	if err := x.ctx.Err(); err != nil {
		return u.finish(err)
	}
	if !u.keepData {
		u.removeData()
	} else if u.cfg != nil {
		u.kept(u.dir, "its config, sign-ins, usage and logs stay (--keep-data)")
	}
	u.removeLeftovers()
	u.removeProgram()
	return u.finish(nil)
}

func (u *uninstaller) confirmPlan(tools []management.SetupClient) bool {
	x := u.x
	var plan []string
	for _, t := range tools {
		plan = append(plan, "put back the settings of "+cmpOr(t.Name, t.ID)+", as they were before pluxy connected it")
	}
	for _, sh := range u.shares {
		if sh.Adopted {
			plan = append(plan, "forget the share through "+sh.Label+": its route at "+sh.URL+" was there before pluxy shared core, and stays")
		} else {
			plan = append(plan, "stop sharing core through "+sh.Label+", as pluxy network unshare "+sh.ID+" does")
		}
	}
	switch {
	case u.unitMine:
		_, place := u.sd.Where()
		plan = append(plan, "stop the background service and remove it ("+place+")")
	case u.running:
		plan = append(plan, "stop pluxy at "+u.target.url)
	}
	switch {
	case u.running && len(u.pkgs) > 0:
		plan = append(plan, fmt.Sprintf("remove its %d extensions, with their data", len(u.pkgs)))
	case u.hasPackages():
		plan = append(plan, "remove its extensions, with their data")
	}
	data := u.cfg != nil && !u.keepData
	if data {
		plan = append(plan, "delete pluxy's config, sign-ins, usage and logs in "+u.dir)
	}
	if u.install != nil {
		plan = append(plan, "remove the program install.sh put in "+u.install.Dir+" and its link "+cmpOr(u.install.Link, "(none)"))
	} else if program := unpackedProgram(); program != "" && u.installErr == nil && keptPrevious(program) != "" {
		plan = append(plan, "remove "+keptPrevious(program)+", the earlier version pluxy update kept")
	}
	if !x.json {
		x.printf("pluxy uninstall, for the config %s:\n", x.cell(u.config))
		for _, p := range plan {
			x.printf("  - %s\n", x.cell(p))
		}
		if len(plan) == 0 {
			x.printf("  - nothing to do\n")
		}
	}
	if x.opts.yes {
		return true
	}
	var in io.Reader
	if x.stdin != nil {
		in = bufio.NewReader(x.stdin)
	}
	if !confirm(in, x.stderr, "Uninstall pluxy? [y/N]: ") {
		return false
	}
	if data && !confirm(in, x.stderr, fmt.Sprintf("Delete pluxy's config and sign-ins in %s too? They cannot be brought back. [y/N]: ", x.errCell(u.dir))) {
		u.keepData = true
		x.eprintf("Keeping them.\n")
	}
	return true
}

func (u *uninstaller) ensureCore(tools []management.SetupClient) error {
	if u.running || u.cfg == nil {
		return nil
	}
	if len(tools) == 0 && !(u.keepData && u.hasPackages()) {
		return nil
	}
	x := u.x
	if _, err := x.startAsProcess(&startPlan{how: startProcess, config: u.config}); err != nil {
		return fmt.Errorf("pluxy is not running, and it could not be started to put things back: %w", err)
	}
	t, err := findCore(where{configFlag: u.config, getenv: x.getenv})
	if err == nil {
		err = t.missingKey()
	}
	if err != nil {
		return err
	}
	u.target, u.running, u.started = t, true, true
	u.client = &management.Client{URL: t.url, Key: t.key, HTTP: t.http}
	return nil
}

func (u *uninstaller) disconnect(tools []management.SetupClient) error {
	var failed []string
	for _, t := range tools {
		name := cmpOr(t.Name, t.ID)
		r, err := u.client.DisconnectClient(u.x.ctx, t.ID)
		if err != nil && u.onlyAgentTools(t.ID) {
			u.keptAgentTools(t.ID, name, err.Error())
			continue
		}
		if err != nil {
			u.failed("the settings of "+name, err)
			failed = append(failed, name)
			continue
		}
		if r.AgentToolsProblem != "" {
			u.keptAgentTools(t.ID, name, r.AgentToolsProblem)
		}
		if len(r.Files) == 0 {
			u.did("Disconnected %s: the files pluxy changed are gone, so there was nothing to put back", name)
			continue
		}
		var files []string
		for _, f := range r.Files {
			files = append(files, f.Path+" "+f.Change)
		}
		done := fmt.Sprintf("Put back the settings of %s: %s", name, strings.Join(files, ", "))
		if includesCodex(t) {
			done += ". " + codexServerNote
		}
		u.did("%s", done)
	}
	if len(failed) > 0 {
		return fmt.Errorf("pluxy could not put back the settings of %s, so it removed nothing more. Fix what is named above (pluxy tool disconnect <tool> says more), then run pluxy uninstall again", strings.Join(failed, " and "))
	}
	return nil
}

func (u *uninstaller) onlyAgentTools(tool string) bool {
	var rec struct {
		Only bool `json:"agent_tools_only"`
	}
	b, err := private.ReadFile(filepath.Join(core.StateDir(u.config), "tools", tool+".json"))
	return err == nil && json.Unmarshal(b, &rec) == nil && rec.Only
}

func (u *uninstaller) keptAgentTools(tool, name, why string) {
	if !u.keepData {
		why += " (the only way once pluxy is gone)"
	}
	u.kept("pluxy's agent tools in "+name, why)
	u.addonsInUse = append(u.addonsInUse, core.ClientAddon(tool))
}

func (u *uninstaller) unshareOne(sh core.Share) error {
	if !u.running {
		err := core.UnshareStopped(u.x.ctx, u.config, u.x.getenv, sh.ID)
		var refused *network.Refusal
		if errors.As(err, &refused) {
			return networkRefusal{err: err, problem: refused.Problem}
		}
		return err
	}
	_, err := u.client.Call(u.x.ctx, http.MethodDelete, "/network/"+sh.ID+"/share", nil, nil, nil)
	return withNetworkFix(err)
}

func (u *uninstaller) unshare() error {
	var failed []string
	for _, sh := range u.shares {
		if err := u.unshareOne(sh); err != nil {
			var nr networkRefusal
			if errors.As(err, &nr) {
				err = errors.New(nr.humanText())
			}
			what := "the share through " + sh.Label
			if sh.URL != "" {
				what += " (saved address " + sh.URL + ")"
			}
			u.failed(what, err)
			failed = append(failed, sh.Label)
			continue
		}
		if sh.Adopted {
			u.kept("the "+sh.Label+" route at "+sh.URL, "it was there before pluxy shared core, so pluxy forgot its share and left the route")
		} else {
			u.did("Stopped sharing core through %s", sh.Label)
		}
	}
	if len(failed) > 0 {
		retry := "pluxy uninstall"
		if u.config != "" {
			retry += " --config " + quoteArg(u.config)
		}
		if u.keepData {
			retry += " --keep-data"
		}
		return fmt.Errorf("pluxy could not stop sharing core through %s, so it removed nothing more. Fix the problem above, then run %s", strings.Join(failed, " and "), retry)
	}
	return nil
}

func (u *uninstaller) removeExtensions() {
	if !u.running {
		return
	}
	pkgs, err := u.client.Packages(u.x.ctx)
	if err != nil {
		u.failed("the extensions", err)
		return
	}
	for _, p := range u.pkgs {
		if !slices.ContainsFunc(pkgs, func(now management.Package) bool { return now.ID == p.ID }) {
			u.did("Removed the extension %s", p.ID)
		}
	}
	for _, p := range pkgs {
		if slices.Contains(u.addonsInUse, p.ID) {
			if u.keepData {
				u.kept("the extension "+p.ID, "it is what takes those agent tools out")
			}
			continue
		}
		if _, err := u.client.Call(u.x.ctx, http.MethodDelete, "/packages/"+p.ID, nil, nil, nil); err != nil {
			u.failed("the extension "+p.ID, err)
			continue
		}
		u.did("Removed the extension %s", p.ID)
	}
}

func (u *uninstaller) stopStartedCore() {
	if u.started {
		if err := u.stopProcess(); err != nil {
			u.failed("pluxy at "+u.target.url, err)
			u.stuck = true
		}
	}
}

func (u *uninstaller) stopProcess() error {
	ctx := u.x.ctx
	if u.started {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), stopWait)
		defer cancel()
	}
	if _, err := u.client.Call(ctx, http.MethodPost, "/stop", nil, nil, nil); err != nil {
		return err
	}
	return waitStopped(ctx, u.target)
}

func (u *uninstaller) stop() {
	if u.unitMine {
		res, err := u.sd.Remove(u.x.ctx, u.config)
		if err != nil {
			u.failed("the background service", err)
			u.stuck = true
			u.stopStartedCore()
			return
		}
		kind, place := u.sd.Where()
		u.did("Stopped and removed the background service (%s %s)", kind, place)
		switch {
		case res.LingerOff:
			u.did("Turned off starting your services at boot (lingering), which pluxy had turned on")
		case res.LingerErr != nil:
			u.failed("lingering, which pluxy turned on (loginctl disable-linger turns it off)", res.LingerErr)
		}
	}
	if !u.running {
		return
	}
	var err error
	if u.unitMine && !u.started {
		err = waitStopped(u.x.ctx, u.target)
	} else {
		err = u.stopProcess()
		if err == nil {
			u.did("Stopped pluxy at %s", u.target.url)
		}
	}
	if err != nil {
		u.failed("pluxy at "+u.target.url, err)
		u.stuck = true
	}
}

var removeExtensionLeftovers = func() []string { return host.RemoveLeftovers(host.SocketBases()...) }

func (u *uninstaller) removeLeftovers() {
	if u.stuck {
		return
	}
	var bases []string
	byBase := map[string][]string{}
	for _, dir := range removeExtensionLeftovers() {
		base := filepath.Dir(dir)
		if _, seen := byBase[base]; !seen {
			bases = append(bases, base)
		}
		byBase[base] = append(byBase[base], dir)
	}
	for _, base := range bases {
		if dirs := byBase[base]; len(dirs) == 1 {
			u.did("Removed %s, the folder of an extension that no longer runs", dirs[0])
		} else {
			u.did("Removed the folders of %d extensions that no longer run, in %s", len(dirs), base)
		}
	}
}

func (u *uninstaller) within(path string) bool {
	rel, err := filepath.Rel(u.dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func (u *uninstaller) removeData() {
	if u.cfg == nil {
		return
	}
	if u.stuck {
		u.kept(u.dir, "pluxy could not be stopped, so its data stays")
		return
	}
	paths := []string{u.config, u.cfg.CredentialsDir, u.cfg.Packages.Dir, core.StateDir(u.config), core.UsageDir(u.config), core.LogsDir(u.config)}
	for _, p := range paths {
		if !u.within(p) {
			u.kept(p, "it is outside "+u.dir+", so remove it yourself")
			continue
		}
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := removeWithRetry(p); err != nil {
			u.failed(p, err)
			continue
		}
		u.did("Removed %s", p)
	}
	if err := os.Remove(u.dir); err == nil {
		u.did("Removed the folder %s", u.dir)
	} else if entries, rerr := os.ReadDir(u.dir); rerr == nil && len(entries) > 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		u.kept(u.dir, "the folder holds other files, which are not pluxy's to remove: "+strings.Join(names, ", "))
	}
}

func removeWithRetry(path string) error {
	var err error
	for i := range 5 {
		if err = os.RemoveAll(path); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 100 * time.Millisecond)
	}
	return err
}

func (u *uninstaller) finish(err error) error {
	x := u.x
	if p, perr := executable(); perr == nil && !u.programRemoved {
		u.report.Program = p
	}
	if x.json {
		if eerr := x.emitReport(u.report); eerr != nil {
			return eerr
		}
	} else {
		for _, k := range u.report.Kept {
			x.printf("Kept %s: %s\n", x.cell(k.What), x.cell(k.Why))
		}
		for _, f := range u.report.Failed {
			x.eprintf("Could not remove %s: %s\n", x.errCell(f.What), x.errCell(f.Error))
		}
		switch {
		case err != nil || u.report.Program == "":
		case u.unpacked != "":
			x.printf("The program stays where it is, in the folder it was unpacked into with the files that came with it: %s. Delete that folder to finish.\n", x.cell(u.unpacked))
		default:
			x.printf("The program stays where it is: %s. Delete it to finish.\n", x.cell(u.report.Program))
		}
	}
	if err == nil && len(u.report.Failed) > 0 {
		return fmt.Errorf("%d things could not be removed", len(u.report.Failed))
	}
	return err
}

func (x *invocation) emitReport(r uninstallReport) error {
	if r.Done == nil {
		r.Done = []string{}
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return x.emit("%s\n", b)
}
