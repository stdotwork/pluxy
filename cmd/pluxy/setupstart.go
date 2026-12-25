package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/management"
)

const (
	startService = "service"
	startProcess = "process"
	startNo      = "no"
)

var startWays = []string{startService, startProcess, startNo}

type coreStart struct {
	How          string `json:"how,omitempty"`
	URL          string `json:"url"`
	Config       string `json:"config"`
	PID          int    `json:"pid,omitempty"`
	Log          string `json:"log,omitempty"`
	StartsAtBoot bool   `json:"starts_at_boot,omitempty"`
	Why          string `json:"why,omitempty"`

	ServiceCommand string `json:"service_command,omitempty"`
}

type startPlan struct {
	how    string
	sd     service.Manager
	noUnit error
	config string
	cause  error
}

type spawned struct {
	pid    int
	exited <-chan error
	stop   func()
}

var spawnCore = func(program string, args []string, dir string, log *os.File) (spawned, error) {
	cmd := exec.Command(program, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = detached()
	if err := cmd.Start(); err != nil {
		return spawned{}, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return spawned{pid: cmd.Process.Pid, exited: exited, stop: func() { _ = cmd.Process.Kill() }}, nil
}

var processWait = 30 * time.Second

func (x *invocation) mayStartCore() bool {
	return !x.urlGiven && x.opts.start != startNo
}

func (x *invocation) coreDown(err error) bool {
	return x.notRunning != nil || (!x.urlGiven && management.IsUnreachable(err))
}

func (x *invocation) planStart(cause error) (*startPlan, error) {
	if !x.mayStartCore() {
		return nil, cause
	}
	path, _, err := serviceConfig(x)
	if err != nil {
		return nil, err
	}
	p := &startPlan{config: path, cause: cause, how: x.opts.start}
	if p.how == "" || p.how == startService {
		sd, err := openService(x)
		switch {
		case err == nil:
			p.sd, p.how = sd, startService
		case p.how == startService:
			return nil, err
		default:
			p.noUnit, p.how = err, startProcess
		}
	}
	return p, nil
}

func (p *startPlan) explain() string {
	if p.how == startService {
		return "pluxy is not running on this computer. Setup can start it as a background service: it starts " + p.sd.Starts() + ", and again if it stops (pluxy service remove takes it out)."
	}
	why := ""
	if p.noUnit != nil {
		why = " It cannot start at boot here, as there is no background service manager pluxy can use."
	}
	return "pluxy is not running on this computer. Setup can start it in the background, where it runs until this computer restarts (pluxy serve starts it again)." + why
}

func (x *invocation) startCore(p *startPlan) (coreStart, error) {
	var st coreStart
	var err error
	if p.how == startService {
		st, err = x.startAsService(p)
	} else {
		st, err = x.startAsProcess(p)
	}
	if err != nil {
		return st, err
	}
	t, err := findCore(where{configFlag: p.config, getenv: x.getenv})
	if err == nil {
		err = t.missingKey()
	}
	if err != nil {
		return st, err
	}
	x.target, x.notRunning = t, nil
	x.client = &management.Client{URL: t.url, Key: t.key, HTTP: t.http}
	st.URL = t.url
	return st, nil
}

func (x *invocation) startAsService(p *startPlan) (coreStart, error) {
	s, res, err := installService(x, p.sd)
	st := coreStart{How: startService, URL: s.URL, Config: s.Config, PID: s.PID, StartsAtBoot: res.StartsAtBoot}
	if err != nil {
		return st, err
	}
	if tip := p.sd.BootTip(); !st.StartsAtBoot && tip != "" {
		st.Why = "optional: to start it at boot too, before anyone signs in, run: " + tip
	}
	return st, nil
}

func (x *invocation) startAsProcess(p *startPlan) (coreStart, error) {
	st := coreStart{How: startProcess, Config: p.config}
	if p.noUnit != nil {
		st.Why = "there is no background service manager pluxy can use here, so it cannot start at boot"
	}
	src := fromFlag
	if x.configFlag == "" {
		_, src, _ = defaultConfig(x.getenv)
	}
	if err := fixedPortConfig(x, p.config, src); err != nil {
		return st, err
	}
	cfg, err := server.LoadConfig(p.config)
	if err != nil {
		return st, core.ScrubConfigError(p.config, err)
	}
	if err := portFree(x, p.config, cfg.Listen); err != nil {
		return st, err
	}
	program, err := executable()
	if err != nil {
		return st, fmt.Errorf("finding this program's path: %w", err)
	}
	logs := core.LogsDir(p.config)
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return st, err
	}
	st.Log = filepath.Join(logs, service.ProcessFile)
	log, err := os.OpenFile(st.Log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return st, err
	}
	proc, err := spawnCore(program, []string{"serve", "-config", p.config}, filepath.Dir(p.config), log)
	log.Close()
	if err != nil {
		return st, fmt.Errorf("starting %s serve: %w", program, err)
	}
	st.PID = proc.pid
	deadline := time.Now().Add(processWait)
	for {
		t, err := findCore(where{configFlag: p.config, getenv: x.getenv})
		if err == nil && t.missingKey() == nil && answers(x.ctx, t) {
			return st, nil
		}
		select {
		case err := <-proc.exited:
			return st, fmt.Errorf("pluxy stopped right after it started (%v). Its last lines, from %s:\n%s", err, st.Log, indent(service.LastLines(st.Log, 15)))
		case <-x.ctx.Done():
			proc.stop()
			return st, x.ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			proc.stop()
			return st, fmt.Errorf("pluxy started but did not answer at %s within %s, so setup stopped it again. Its last lines, from %s:\n%s", cfg.Listen, processWait, st.Log, indent(service.LastLines(st.Log, 15)))
		}
	}
}

func (x *invocation) sayStarted(st coreStart) {
	switch st.How {
	case startService:
		when := "at boot"
		if !st.StartsAtBoot {
			when = "when you sign in"
		}
		x.printf("pluxy is running in the background at %s. It starts %s, and again if it stops.\n", x.cell(st.URL), when)
	case startProcess:
		x.printf("pluxy is running in the background at %s (process %d), until this computer restarts. Its output goes to %s.\n", x.cell(st.URL), st.PID, x.cell(st.Log))
	}
	if st.Why != "" && st.How == startService {
		x.printf("%s\n", x.cell(st.Why))
	}
}

func notRunningHint(err error) error {
	const hint = ". pluxy setup --yes starts pluxy on this computer and sets it up"
	var nce noConfigError
	var nfe notFoundError
	switch {
	case errors.As(err, &nce):
		const plain = "pluxy setup starts pluxy on this computer and sets it up"
		if strings.Contains(nce.msg, plain) {
			nce.msg = strings.Replace(nce.msg, plain, "pluxy setup --yes starts pluxy on this computer and sets it up (without a terminal it asks nothing)", 1)
			return nce
		}
		nce.msg += hint
		return nce
	case errors.As(err, &nfe):
		nfe.msg += hint
		return nfe
	}
	return err
}

func validStart(v string) error {
	if v == "" || slices.Contains(startWays, v) {
		return nil
	}
	return usageError{fmt.Sprintf("--start %q: give %s", v, joinOr(startWays))}
}

func joinOr(words []string) string {
	if len(words) <= 1 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}
