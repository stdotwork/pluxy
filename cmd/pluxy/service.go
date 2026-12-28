package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/home"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/management"
)

var serviceCommands = []command{
	{words: "service install", noCore: true,
		summary: "keep this pluxy running in the background: it starts at boot (Linux, systemd) or when you sign in (macOS, Windows), and again if it stops",
		run:     runServiceInstall},
	{words: "service status", noCore: true, readOnly: true,
		summary: "whether pluxy's background service is installed, running and answering",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.BoolVar(&o.brief, "brief", false, "show only service health, restarts and when it starts, without paths, addresses or logs")
		},
		run: runServiceStatus},
	{words: "service start", noCore: true, summary: "start pluxy's background service", run: serviceControl("start")},
	{words: "service stop", noCore: true, summary: "stop pluxy's background service until the next start or boot", run: serviceControl("stop")},
	{words: "service restart", noCore: true, summary: "restart pluxy's background service", run: serviceControl("restart")},
	{words: "service run", noCore: true,
		summary: "what pluxy's background service runs on macOS and Windows: core, started again within seconds whenever it stops, until pluxy service stop",
		run:     runServiceRun},
	{words: "service remove", noCore: true,
		summary: "stop pluxy's background service and take it out; the config, accounts and logs stay",
		run:     runServiceRemove},
}

func init() {
	commands = append(commands, serviceCommands...)
}

type serviceDownError struct{ msg string }

func (e serviceDownError) Error() string { return e.msg }

const serviceWait = 30 * time.Second

var (
	newService = service.New
	executable = os.Executable
)

func openService(x *invocation) (service.Manager, error) {
	sd, err := newService(x.getenv)
	if err != nil {
		return nil, err
	}
	return sd, sd.Check(x.ctx)
}

type serviceStatus struct {
	Installed    bool       `json:"installed"`
	Unit         string     `json:"unit"`
	Program      string     `json:"program,omitempty"`
	Config       string     `json:"config,omitempty"`
	State        string     `json:"state"`
	Detail       string     `json:"detail,omitempty"`
	PID          int        `json:"pid,omitempty"`
	Since        *time.Time `json:"since,omitempty"`
	Restarts     int        `json:"restarts"`
	Enabled      bool       `json:"enabled"`
	StartsAtBoot bool       `json:"starts_at_boot"`
	URL          string     `json:"url,omitempty"`
	Answering    bool       `json:"answering"`
	Logs         string     `json:"logs,omitempty"`
	kind         string
	checked      bool
}

func readServiceStatus(x *invocation, sd service.Manager) (serviceStatus, error) {
	kind, place := sd.Where()
	s := serviceStatus{Unit: place, kind: kind, State: "not-installed"}
	u, found, err := sd.ReadUnit()
	if err != nil {
		return s, err
	}
	st, err := sd.State(x.ctx)
	if err != nil {
		return s, err
	}
	if !found {
		return s, nil
	}
	s.Installed, s.Program, s.Config, s.Logs = true, u.Program, u.Config, sd.Logs(u.Config)
	s.State, s.Detail, s.PID, s.Restarts = st.Active, st.Sub, st.PID, st.Restarts
	if !st.Since.IsZero() && st.Running() {
		since := st.Since
		s.Since = &since
	}
	s.Enabled = st.Enabled == "enabled"
	s.StartsAtBoot = s.Enabled && sd.StartsAtBoot()
	if t, err := findCore(where{configFlag: u.Config, getenv: configOnly(x)}); err == nil {
		s.URL = t.url
		s.checked = st.Running()
		s.Answering = s.checked && answers(x.ctx, t)
	}
	return s, nil
}

func configOnly(x *invocation) func(string) string {
	return func(k string) string {
		if k == "PLUXY_URL" || k == "PLUXY_MANAGEMENT_KEY" {
			return ""
		}
		return x.getenv(k)
	}
}

func answers(ctx context.Context, t target) bool {
	return probeHealth(ctx, t) == nil
}

func probeHealth(ctx context.Context, t target) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.url+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := t.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check at %s returned HTTP %d", t.url, resp.StatusCode)
	}
	return nil
}

func waitAnswering(x *invocation, sd service.Manager) (serviceStatus, error) {
	deadline := time.Now().Add(serviceWait)
	for {
		s, err := readServiceStatus(x, sd)
		if err != nil || s.Answering {
			return s, err
		}
		if s.State == "failed" || time.Now().After(deadline) {
			return s, serviceDownError{notAnswering(x, sd, s)}
		}
		select {
		case <-x.ctx.Done():
			return s, x.ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (s serviceStatus) taskDisabled() bool {
	return s.Installed && s.kind == "task" && !s.Enabled
}

func notAnswering(x *invocation, sd service.Manager, s serviceStatus) string {
	if s.State == "inactive" {
		if s.taskDisabled() {
			return fmt.Sprintf("pluxy's sign-in task %s is turned off. To turn it on again, run: pluxy service install", s.Unit)
		}
		return "pluxy's background service is stopped: pluxy service start starts it"
	}
	var b strings.Builder
	switch {
	case s.Detail == "auto-restart":
		b.WriteString("core keeps stopping, and is started again every 2 seconds")
	case s.URL == "":
		fmt.Fprintf(&b, "pluxy's service is %s, and its config %s could not be read", s.State, s.Config)
	case s.State == "failed":
		b.WriteString("pluxy's service failed: core stopped")
	default:
		fmt.Fprintf(&b, "pluxy's service is %s, but nothing answers at %s", s.State, s.URL)
	}
	if j := sd.Journal(x.ctx, 15); j != "" {
		fmt.Fprintf(&b, ". Its last log lines:\n%s\n", indent(j))
	} else {
		b.WriteString(". ")
	}
	if s.taskDisabled() {
		fmt.Fprintf(&b, "See %s. Enable %s in Task Scheduler before running pluxy service restart", sd.Logs(s.Config), s.Unit)
	} else {
		fmt.Fprintf(&b, "See %s; after fixing it run pluxy service restart", sd.Logs(s.Config))
	}
	return b.String()
}

func indent(s string) string {
	return "  " + strings.ReplaceAll(s, "\n", "\n  ")
}

func printBriefServiceStatus(x *invocation, s serviceStatus) error {
	if x.json {
		return json.NewEncoder(x.stdout).Encode(map[string]any{
			"installed": s.Installed, "state": s.State, "detail": s.Detail,
			"health_checked": s.checked, "answering": s.Answering,
			"enabled": s.Enabled, "starts_at_boot": s.StartsAtBoot, "restarts": s.Restarts,
		})
	}
	if !s.Installed {
		return nil
	}
	state := x.cell(s.State)
	if s.Detail != "" && s.Detail != s.State {
		state += " (" + x.cell(s.Detail) + ")"
	}
	health := "health check failed"
	if s.Answering {
		health = "answering"
	} else if !s.checked {
		health = "health not checked"
	}
	starts := "automatic start off"
	if s.StartsAtBoot {
		starts = "starts at boot"
	} else if s.Enabled {
		starts = "starts at sign-in"
	}
	return x.emit("pluxy service %s | core %s | %s | restarts %d\n", state, health, starts, s.Restarts)
}

func printServiceStatus(x *invocation, s serviceStatus) error {
	if x.opts.brief {
		return printBriefServiceStatus(x, s)
	}
	if x.json {
		b, err := json.Marshal(s)
		if err != nil {
			return err
		}
		return x.emit("%s\n", b)
	}
	if !s.Installed {
		return nil
	}
	kept := s.State != "inactive" && s.State != "failed"
	switch {
	case s.Answering:
		x.printf("pluxy is running in the background at %s\n", x.cell(s.URL))
	case s.Detail == "auto-restart":
		x.printf("pluxy's background service keeps stopping; it is started again every 2 seconds\n")
	case kept:
		x.printf("pluxy's background service is starting but not answering yet\n")
	case s.State == "inactive":
		x.printf("pluxy's background service is stopped\n")
	default:
		x.printf("pluxy's background service is %s (%s)\n", s.State, s.Detail)
	}
	rows := [][]string{}
	if s.PID > 0 {
		since := ""
		if s.Since != nil {
			since = ", since " + s.Since.Local().Format("2006-01-02 15:04:05")
		}
		rows = append(rows, []string{"  process", fmt.Sprintf("%d%s, restarted %d times", s.PID, since, s.Restarts)})
	}
	starts := "only when started by hand (pluxy service start)"
	switch {
	case s.taskDisabled():
		starts = "disabled in Task Scheduler"
	case s.StartsAtBoot && kept:
		starts = "at boot, and again if it stops"
	case s.StartsAtBoot:
		starts = "at the next boot, or with pluxy service start"
	case s.Enabled && kept:
		starts = "when you sign in, and again if it stops"
	case s.Enabled:
		starts = "at your next sign-in, or with pluxy service start"
	}
	rows = append(rows,
		[]string{"  starts", starts},
		[]string{"  config", s.Config},
		[]string{"  program", s.Program},
		[]string{"  " + s.kind, s.Unit},
		[]string{"  logs", s.Logs},
	)
	x.table(rows)
	return nil
}

func runServiceStatus(x *invocation) error {
	sd, err := openService(x)
	var s serviceStatus
	if err == nil {
		s, err = readServiceStatus(x, sd)
	}
	if err != nil {
		if x.opts.brief {
			return errors.New("could not read the background service state. Run pluxy service status for details")
		}
		return err
	}
	if err := printServiceStatus(x, s); err != nil {
		return err
	}
	switch {
	case !s.Installed:
		return notFoundError{"pluxy's background service is not installed (pluxy service install sets it up)"}
	case !s.Answering && x.opts.brief:
		return serviceDownError{"could not confirm that core is answering. Run pluxy service status for details"}
	case !s.Answering:
		return serviceDownError{notAnswering(x, sd, s)}
	}
	return nil
}

func serviceConfig(x *invocation) (string, configSource, error) {
	if x.configFlag != "" {
		return absPath(x.configFlag), fromFlag, nil
	}
	p, src, err := defaultConfig(x.getenv)
	if err != nil {
		return "", src, err
	}
	return absPath(p), src, nil
}

func serviceProgram() (string, error) {
	p, err := executable()
	if err != nil {
		return "", fmt.Errorf("finding this program's path: %w", err)
	}
	if strings.Contains(p, string(filepath.Separator)+"go-build") {
		return "", fmt.Errorf("this pluxy runs from Go's build cache (%s), which Go removes: build it to a lasting place, such as go build -o ~/.local/bin/pluxy ./cmd/pluxy, and run that one", p)
	}
	return p, nil
}

func runServiceInstall(x *invocation) error {
	sd, err := openService(x)
	if err != nil {
		return err
	}
	s, res, err := installService(x, sd)
	if err != nil {
		if x.json && s.Installed {
			_ = printServiceStatus(x, s)
		}
		return err
	}
	if x.json {
		return printServiceStatus(x, s)
	}
	x.printf("pluxy is running in the background at %s\n", x.cell(s.URL))
	switch {
	case res.StartsAtBoot:
		x.printf("It starts at boot, before anyone signs in, and again within seconds if it stops.\n")
	default:
		x.printf("It starts when you sign in, and again within seconds if it stops.\n")
		if tip := sd.BootTip(); tip != "" {
			x.printf("Optional: to start it at boot too, before anyone signs in, run: %s\n", tip)
		}
	}
	x.table([][]string{
		{"  config", s.Config},
		{"  logs", s.Logs},
	})
	x.printf("pluxy service status shows how it is doing; pluxy service remove takes it out.\n")
	return nil
}

func installService(x *invocation, sd service.Manager) (serviceStatus, service.Installed, error) {
	program, err := serviceProgram()
	if err != nil {
		return serviceStatus{}, service.Installed{}, err
	}
	path, src, err := serviceConfig(x)
	if err != nil {
		return serviceStatus{}, service.Installed{}, err
	}
	have, found, err := sd.ReadUnit()
	if err != nil {
		return serviceStatus{}, service.Installed{}, err
	}
	if found && !service.SameConfig(have.Config, path) {
		return serviceStatus{}, service.Installed{}, &service.OtherConfigError{Config: have.Config}
	}
	if err := fixedPortConfig(x, path, src); err != nil {
		return serviceStatus{}, service.Installed{}, err
	}
	cfg, err := server.LoadConfig(path)
	if err != nil {
		return serviceStatus{}, service.Installed{}, core.ScrubConfigError(path, err)
	}
	st, err := sd.State(x.ctx)
	if err != nil {
		return serviceStatus{}, service.Installed{}, err
	}
	if !(found && st.Running()) {
		if err := portFree(x, path, cfg.Listen); err != nil {
			return serviceStatus{}, service.Installed{}, err
		}
	}
	res, err := sd.Install(x.ctx, service.Unit{Program: program, Config: path, Path: filepath.SplitList(x.getenv("PATH"))})
	if err != nil {
		return serviceStatus{}, res, err
	}
	s, err := waitAnswering(x, sd)
	if s.Config == "" {
		s.Config = path
	}
	return s, res, err
}

func fixedPortConfig(x *invocation, path string, src configSource) error {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		if err := firstServiceConfig(x, path, src); err != nil {
			return err
		}
	}
	cfg, err := server.LoadConfig(path)
	if err != nil {
		return core.ScrubConfigError(path, err)
	}
	return needsFixedPort(path, cfg.Listen)
}

func needsFixedPort(path, listen string) error {
	if _, port, err := net.SplitHostPort(listen); err != nil || port == "0" {
		return fmt.Errorf("%s listens on %q: pluxy in the background needs a fixed port, so coding tools find it after every start. Set \"listen\" to an address with a port, such as 127.0.0.1:7589", path, listen)
	}
	return nil
}

func firstServiceConfig(x *invocation, path string, src configSource) error {
	if src == fromHome {
		if app, err := home.AppCoreConfig(x.getenv); err == nil && exists(app) {
			return fmt.Errorf("there is no config in pluxy's home, %s, and the desktop app keeps a pluxy of its own at %s. "+
				"To keep the app's pluxy running in the background: pluxy service install --config %s. To make a new, separate pluxy for the service: pluxy init, then pluxy service install",
				path, app, quoteArg(app))
		}
	}
	host, port, err := initListen(x.getenv)
	if err != nil {
		return err
	}
	pages, err := initPagesListen(x.getenv)
	if err != nil {
		return err
	}
	fc, err := core.WriteFirstConfigOn(path, host, port, pages)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	var refused *home.Refusal
	if errors.As(err, &refused) {
		return errors.New(refused.Text(stderrShows(x.stderr)))
	}
	if err != nil {
		return fmt.Errorf("no config at %s, and a first one could not be written: %v", path, err)
	}
	if x.settingUp {
		if !x.json {
			x.eprintf("Wrote pluxy's config: %s\n", fc.Path)
		}
		return nil
	}
	x.eprintf("wrote a first config, %s: core listens on %s; its client key is in that file, and its management key only as a hash (pluxy key rotate-management --show-key makes a management key and shows it once)\n", fc.Path, fc.Listen)
	return nil
}

func portFree(x *invocation, path, listen string) error {
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		if !core.PortInUse(err) {
			return fmt.Errorf("pluxy could not listen on %s: %w", listen, err)
		}
		return portTaken(x, path, listen, x.runAgain(), err)
	}
	return ln.Close()
}

func (x *invocation) runAgain() string {
	switch {
	case x.settingUp && x.opts.yes:
		return "run pluxy setup --yes again"
	case x.settingUp:
		return "run pluxy setup again"
	}
	return "run pluxy service install again"
}

func portTaken(x *invocation, path, listen, again string, cause error) error {
	taken := fmt.Sprintf("%s is in use by another program, so pluxy could not listen there (%v).", listen, cause)
	_, st, answered := holderStatus(x, path)
	switch {
	case !answered:
		return fmt.Errorf("%s Whatever holds it did not answer as the pluxy of %s, so pluxy cannot tell what it is: it may be pluxy serve in a terminal, the desktop app or another program. Stop it, then %s; or move pluxy to a free port with pluxy repair", taken, path, again)
	case st.CanRestart:
		return fmt.Errorf("%s Is pluxy serve running in a terminal? Stop it, then %s", taken, again)
	}
	app, err := home.AppCoreConfig(x.getenv)
	if err == nil && service.SameConfig(path, app) {
		return fmt.Errorf("%s That is the desktop app's own pluxy, which the app is running now with this config: it keeps the port while the app is open. "+
			"To keep it running when the app is closed, turn on \"Keep pluxy running when the app is closed\" in the app's Settings, under Where pluxy runs; "+
			"or quit the app, then %s", taken, again)
	}
	return fmt.Errorf("%s It is a pluxy that another program started and keeps the port for, as the desktop app does with its own pluxy. Stop that program, then %s", taken, again)
}

func holderStatus(x *invocation, path string) (target, management.Status, bool) {
	var s management.Status
	t, err := findCore(where{configFlag: path, getenv: configOnly(x)})
	if err != nil {
		return t, s, false
	}
	ctx, cancel := context.WithTimeout(x.ctx, 2*time.Second)
	defer cancel()
	c := &management.Client{URL: t.url, Key: t.key, HTTP: t.http}
	_, err = c.Call(ctx, http.MethodGet, "/status", nil, nil, &s)
	return t, s, err == nil
}

func serviceControl(verb string) func(x *invocation) error {
	return func(x *invocation) error {
		sd, err := openService(x)
		if err != nil {
			return err
		}
		if err := sd.Control(x.ctx, verb); errors.Is(err, service.ErrNotInstalled) {
			return notFoundError{"pluxy's background service is not installed (pluxy service install sets it up)"}
		} else if err != nil {
			return err
		}
		if verb == "stop" {
			s, err := readServiceStatus(x, sd)
			if err != nil {
				return err
			}
			if x.json {
				return printServiceStatus(x, s)
			}
			if s.taskDisabled() {
				x.printf("pluxy's background service is stopped. Its sign-in task is disabled in Task Scheduler.\n")
			} else {
				x.printf("pluxy's background service is stopped. It starts again at the next boot or sign-in, or with pluxy service start.\n")
			}
			return nil
		}
		s, err := waitAnswering(x, sd)
		if err != nil {
			if x.json {
				_ = printServiceStatus(x, s)
			}
			return err
		}
		if x.json {
			return printServiceStatus(x, s)
		}
		x.printf("pluxy is running in the background at %s\n", x.cell(s.URL))
		return nil
	}
}

func runServiceRemove(x *invocation) error {
	sd, err := openService(x)
	if err != nil {
		return err
	}
	config := ""
	if x.configFlag != "" {
		config = absPath(x.configFlag)
	}
	res, err := sd.Remove(x.ctx, config)
	if err != nil {
		return err
	}
	if x.json {
		s, err := readServiceStatus(x, sd)
		if err != nil {
			return err
		}
		return printServiceStatus(x, s)
	}
	if !res.Found {
		x.printf("pluxy's background service is not installed: nothing to remove\n")
		return nil
	}
	x.printf("pluxy's background service is stopped and removed. Its config, accounts and logs stay in %s.\n", filepath.Dir(res.Unit.Config))
	switch {
	case res.LingerOff:
		x.printf("pluxy had turned on starting your services at boot (lingering); it is off again.\n")
	case res.LingerErr != nil:
		x.eprintf("pluxy had turned on starting your services at boot (lingering) and could not turn it off: %v. To turn it off: loginctl disable-linger\n", res.LingerErr)
	}
	return nil
}

func runServiceRun(x *invocation) error {
	program, err := serviceProgram()
	if err != nil {
		return err
	}
	config, _, err := serviceConfig(x)
	if err != nil {
		return err
	}
	sup := service.Supervisor{Program: program, Config: config}
	return sup.Run(x.ctx)
}
