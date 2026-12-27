package main

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/service"
)

var (
	restartQuietWait = 2 * time.Minute
	restartDrain     = 30 * time.Second
	restartGoneWait  = 30 * time.Second
)

type restartPlan struct {
	program string
	args    []string
	keep    *os.File
	undo    func() error
	exit    bool
}

func (p *restartPlan) Error() string { return "core restarts into " + p.program }

func startedByService(config string, parent int) bool {
	st, ok, err := service.ReadRunState(service.LogsDir(config))
	return err == nil && ok && st.PID == parent
}

func waitIdle(c *core.Core, wait time.Duration) {
	deadline := time.Now().Add(wait)
	for c.InFlight() > 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
}

func waitQuiet(ctx context.Context, c *core.Core, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for n := c.InFlight(); n > 0; n = c.InFlight() {
		if time.Now().After(deadline) {
			log.Printf("restart: %d requests still run after %s; core stops taking new ones and gives them %s to finish", n, wait, restartDrain)
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-c.StopAsked():
			log.Print("stop asked for through the management API")
			return false
		case <-tick.C:
		}
	}
	return true
}

func planRestart(r core.Restart, o serveOptions, ln net.Listener) *restartPlan {
	p := &restartPlan{program: r.Program, undo: r.Undo, exit: r.Exit}
	if r.Exit {
		return p
	}
	args := []string{os.Args[0], "serve"}
	if !o.byRule {
		args = append(args, "-config", o.configPath)
	}
	if o.safeMode {
		args = append(args, "-safe-mode")
	}
	args = append(args, "-watch-interval", o.watch.String())
	if o.bundled != "" {
		args = append(args, "-bundled", o.bundled)
	}
	for _, t := range o.tries {
		args = append(args, "-ext", t)
	}
	if ln == nil {
		p.args = args
		return p
	}
	f, fd, err := keepListener(ln)
	if err != nil {
		log.Printf("restart: the listening socket cannot be handed over (%v): the new core opens %s itself", err, ln.Addr())
		p.args = append(args, "-listen", ln.Addr().String())
		return p
	}
	p.keep = f
	p.args = append(args, "-listen-fd", strconv.Itoa(fd))
	if o.listenFD < 0 || o.ownsListenFD {
		p.args = append(p.args, "-own-listen-fd")
	}
	return p
}

func serveAndRestart(o serveOptions) error {
	trial, restored := startUpdateTrial(o)
	if restored != "" {
		return relaunch(restored, o.configPath)
	}
	o.trial = trial
	err := run(o)
	var p *restartPlan
	if !errors.As(err, &p) {
		return err
	}
	if p.exit {
		log.Print("restart: core exits, and pluxy's background service starts the new version")
		return nil
	}
	log.Printf("restart: starting %s", p.program)
	err = p.exec()
	log.Printf("restart: %s does not start: %v", p.program, err)
	if p.undo == nil {
		return err
	}
	if uerr := p.undo(); uerr != nil {
		return errors.Join(err, uerr)
	}
	log.Print("restart: the earlier version is back in place; starting it")
	return p.exec()
}
