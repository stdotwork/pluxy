package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/stdotwork/pluxy/next/internal/core"
	"github.com/stdotwork/pluxy/next/management"
)

func find(args []string) (*command, []string) {
	var best *command
	n := 0
	for i := range commands {
		w := strings.Fields(commands[i].words)
		if len(w) > len(args) || len(w) <= n || !slices.Equal(w, args[:len(w)]) {
			continue
		}
		best, n = &commands[i], len(w)
	}
	return best, args[n:]
}

func wantsJSON(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--json" || a == "-json" || a == "--json=true" || a == "-json=true" {
			return true
		}
	}
	return false
}

func runCLI(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	return runCLIWithInput(args, os.Stdin, stdout, stderr, getenv, isInteractive(os.Stdin))
}

func runCLIWithInput(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string, tty bool) int {
	if args[0] == "help" {
		return runHelp(args[1:], stdout, stderr, getenv)
	}
	cmd, rest := find(args)
	if cmd == nil {
		if prefix := groupPrefix(args[0]); prefix != "" {
			if len(args) > 1 && isHelpFlag(args[1]) {
				groupHelp(stdout, prefix)
				return exitOK
			}
			if len(args) > 1 && strings.HasPrefix(args[1], "-") {
				fmt.Fprintf(stderr, "pluxy: %s needs a command before flags, such as pluxy %s\n", args[0], groupExample(prefix))
			} else if len(args) > 1 {
				fmt.Fprintf(stderr, "pluxy: unknown %s command %q\n", args[0], args[1])
			} else {
				fmt.Fprintf(stderr, "pluxy: %s needs a command\n", args[0])
			}
			groupHelp(stderr, prefix)
		} else if slices.ContainsFunc(commands, func(c command) bool { return c.words == args[0] }) {
			fmt.Fprintf(stderr, "pluxy: %s takes no subcommand %q\n", args[0], args[1])
			help(stderr, "")
		} else {
			return runExtensionName(args, stdout, stderr, getenv)
		}
		return exitUsage
	}
	var o opts
	fs, jsonOut, verbose, configPath, addr, key := flagSetFor(cmd, &o)
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintf(out, "usage: pluxy %s%s [flags]\n", cmd.words, argsUsage(cmd))
		if cmd.summary != "" {
			fmt.Fprintf(out, "  %s\n", cmd.summary)
		}
		printExamples(out, cmd.words)
		fmt.Fprintln(out, "\nflags:")
		fs.PrintDefaults()
	}
	if cmd.words == "usage events" {
		rest = normalizeOptionalFlagValue(rest, "before", "0")
	}
	origRest := rest
	var pos []string
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fs.SetOutput(stdout)
				fs.Usage()
				return exitOK
			}
			if *jsonOut || wantsJSON(origRest) {
				printError(stderr, true, usageError{err.Error()})
				return exitUsage
			}
			fmt.Fprintf(stderr, "pluxy: %v. See pluxy help %s.\n", err, cmd.words)
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		rest = fs.Args()[1:]
		if len(pos) == cmd.verbatimAfter {
			pos = append(pos, rest...)
			*jsonOut = *jsonOut || wantsJSON(rest)
			break
		}
	}
	if len(pos) != len(cmd.args) && !(cmd.more && len(pos) > len(cmd.args)) && !(cmd.optional && len(pos) == len(cmd.args)-1) {
		if *jsonOut {
			printError(stderr, true, usageError{fmt.Sprintf("usage: pluxy %s%s [flags]", cmd.words, argsUsage(cmd))})
			return exitUsage
		}
		fmt.Fprintf(stderr, "pluxy: usage: pluxy %s%s [flags]\n", cmd.words, argsUsage(cmd))
		if cmd.words == "client show" && len(pos) == 0 {
			fmt.Fprintln(stderr, "tools:")
			for _, id := range core.ClientSnippetTools {
				snip, _ := core.ClientSnippetFor(id, "", "", "")
				fmt.Fprintf(stderr, "  %-12s %s\n", id, snip.Name)
			}
		}
		return exitUsage
	}
	if o.input.bad != nil {
		printError(stderr, *jsonOut, usageError{"--input: " + o.input.bad.Error()})
		return exitUsage
	}
	var t target
	var err, notRunning error
	urlGiven := *addr != "" || getenv("PLUXY_URL") != ""
	if !cmd.noCore && !cmd.alone {
		t, err = findCore(where{configFlag: *configPath, urlFlag: *addr, keyFlag: *key, getenv: getenv, local: cmd.local})
		if err == nil {
			err = t.missingKey()
		}
		if err != nil && cmd.startsCore && !urlGiven && (errors.As(err, new(noConfigError)) || t.notStarted) {
			notRunning, err = err, nil
		}
	}
	if *verbose && err == nil && notRunning == nil && !cmd.local {
		printError(stderr, false, errors.New(t.describe()))
	}
	if err != nil {
		printError(stderr, *jsonOut, err)
		return exitCode(err, true)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	x := &invocation{ctx: ctx, client: &management.Client{URL: t.url, Key: t.key, HTTP: t.http}, args: pos, opts: o, json: *jsonOut, stdin: stdin, stdout: stdout, stderr: stderr, tty: tty, target: t,
		configFlag: *configPath, getenv: getenv, urlGiven: urlGiven, notRunning: notRunning}
	err = cmd.run(x)
	var status exitStatus
	switch {
	case errors.As(err, &status):
		return int(status)
	case ctx.Err() != nil:
		if err != nil && !errors.Is(err, context.Canceled) && !*jsonOut {
			printCLIError(stderr, false, cmd, pos, t, err)
		}
		return exitInterrupted
	case err == nil:
		return exitOK
	}
	printCLIError(stderr, *jsonOut, cmd, pos, t, err)
	return exitCode(err, cmd.changesNothing())
}
