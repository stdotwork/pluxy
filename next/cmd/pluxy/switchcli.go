package main

import (
	"errors"
	"flag"
	"net"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/stdotwork/pluxy/next/management"
)

func switchCommands() []command {
	return []command{
		{
			words:    "switch cpa",
			args:     []string{"config.yaml"},
			optional: true,
			routes:   []string{"GET /setup", "POST /setup/switch"},
			summary:  "move from CLIProxyAPI to pluxy: import its setup, stop it, and answer on its address so the tools set up for it keep working (without a file named, the setup pluxy setup found)",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.authDir, "auth-dir", "", "the auth folder (default: the config's oauth.auth-dir)")
				fs.BoolVar(&o.dryRun, "dry-run", false, "say what the switch would do, and change nothing")
				fs.BoolVar(&o.yes, "yes", false, "switch without asking")
			},
			run: runSwitchCPA,
		},
		{
			words:   "switch back",
			routes:  []string{"POST /setup/switch/back"},
			summary: "undo pluxy switch cpa: hand the sign-ins back to CLIProxyAPI, move pluxy to its old address and start CLIProxyAPI again",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.BoolVar(&o.dryRun, "dry-run", false, "say what switching back would do, and change nothing")
				fs.BoolVar(&o.yes, "yes", false, "switch back without asking")
			},
			run: runSwitchBack,
		},
	}
}

var errSwitchFailed = errors.New("the switch did not finish; the steps above say what was put back")

func runSwitchCPA(x *invocation) error {
	cfg := ""
	if len(x.args) > 0 {
		p, err := absUnlessHome(x.args[0])
		if err != nil {
			return err
		}
		cfg = p
	} else {
		s, err := x.client.Setup(x.ctx)
		if err != nil {
			return err
		}
		if cfg, err = foundSetup(s.Found.Imports); err != nil {
			if s.Scanning && len(s.Found.Imports) == 0 {
				return usageError{"core is still looking at this computer: run pluxy switch cpa again in a moment, or name the config.yaml"}
			}
			return err
		}
	}
	dir, err := absUnlessHome(x.opts.authDir)
	if err != nil {
		return err
	}
	req := management.SwitchRequest{Config: cfg, AuthDir: dir, DryRun: true}
	if x.opts.dryRun || !x.opts.yes {
		if !x.opts.dryRun && !x.tty {
			return usageError{"pass --yes, or --dry-run to see the plan, when standard input is not a terminal"}
		}
		var seen string
		if !x.opts.dryRun {
			var err error
			if seen, err = x.client.ConfigVersion(x.ctx); err != nil {
				return err
			}
		}
		var plan management.SwitchReport
		if err := x.call(http.MethodPost, "/setup/switch", nil, req, &plan, func() { printSwitch(x, plan, true, "The switch") }); err != nil || x.opts.dryRun {
			return err
		}
		if !confirm(x.stdin, x.stderr, "Switch now? [y/N]: ") {
			x.eprintf("nothing changed\n")
			return nil
		}
		x.printf("\n")
		guarded := *x.client
		guarded.IfMatch = seen
		x.client = &guarded
	}
	req.DryRun = false
	var rep management.SwitchReport
	if err := x.call(http.MethodPost, "/setup/switch", nil, req, &rep, func() { printSwitch(x, rep, x.opts.yes, "The switch") }); err != nil {
		return err
	}
	if !rep.Done {
		return errSwitchFailed
	}
	return nil
}

func runSwitchBack(x *invocation) error {
	if !x.opts.dryRun && !x.opts.yes {
		if !x.tty {
			return usageError{"pass --yes, or --dry-run to see the plan, when standard input is not a terminal"}
		}
		var plan management.SwitchReport
		if err := x.call(http.MethodPost, "/setup/switch/back", nil, management.SwitchBackRequest{DryRun: true}, &plan, func() { printSwitch(x, plan, false, "Switching back") }); err != nil {
			return err
		}
		if !confirm(x.stdin, x.stderr, "Switch back now? [y/N]: ") {
			x.eprintf("nothing changed\n")
			return nil
		}
		x.printf("\n")
	}
	var rep management.SwitchReport
	if err := x.call(http.MethodPost, "/setup/switch/back", nil, management.SwitchBackRequest{DryRun: x.opts.dryRun}, &rep, func() { printSwitch(x, rep, false, "Switching back") }); err != nil {
		return err
	}
	if !rep.Done && !rep.DryRun {
		return errors.New("switching back did not finish; the steps above say where it stopped")
	}
	return nil
}

func foundSetup(imports []management.SetupImport) (string, error) {
	var running, all []string
	for _, im := range imports {
		if im.Kind != "cliproxyapi" {
			continue
		}
		all = append(all, im.Config)
		if im.Running != nil {
			running = append(running, im.Config)
		}
	}
	switch {
	case len(running) == 1:
		return running[0], nil
	case len(all) == 1:
		return all[0], nil
	case len(all) == 0:
		return "", usageError{"pluxy found no CLIProxyAPI setup on this computer: name its config.yaml, as in pluxy switch cpa ~/cliproxyapi/config.yaml"}
	}
	return "", usageError{"pluxy found several CLIProxyAPI setups (" + strings.Join(all, ", ") + "): name the one to switch from"}
}

func absUnlessHome(p string) (string, error) {
	if p == "" || strings.HasPrefix(p, "~") {
		return p, nil
	}
	return filepath.Abs(p)
}

func printSwitch(x *invocation, r management.SwitchReport, withImport bool, what string) {
	if withImport && r.Import != nil {
		printImportReport(x, *r.Import)
		x.printf("\n")
	}
	switch {
	case r.DryRun:
		x.printf("%s would:\n", what)
	case r.Done:
		x.printf("Done. pluxy answers on %s.\n", x.cell(everyAddress(r.Address)))
	default:
		x.printf("%s stopped:\n", what)
	}
	rows := [][]string{{"STEP", "STATUS", "DETAIL"}}
	for _, s := range r.Steps {
		rows = append(rows, []string{s.What, s.Status, dash(s.Detail)})
	}
	x.table(rows)
	for _, a := range r.Advice {
		x.printf("\n%s\n", x.cell(a))
	}
}

func everyAddress(a string) string {
	host, port, err := net.SplitHostPort(a)
	if err != nil || host != "" && host != "0.0.0.0" && host != "::" {
		return a
	}
	return "port " + port + " on every network address"
}
