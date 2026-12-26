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

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/management"
)

func find(args []string) (*command, []string) {
	var best *command
	n := 0
	for i := range commands {
		for _, name := range commandNames(&commands[i]) {
			w := strings.Fields(name)
			if len(w) > len(args) || len(w) <= n || !slices.Equal(w, args[:len(w)]) {
				continue
			}
			best, n = &commands[i], len(w)
		}
	}
	return best, args[n:]
}

func commandNames(c *command) []string { return append([]string{c.words}, c.aliases...) }

func isJSONFlag(a string) bool {
	return a == "--json" || a == "-json" || a == "--json=true" || a == "-json=true"
}

func wantsJSON(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if isJSONFlag(a) {
			return true
		}
	}
	return false
}

func endedAtDoubleDash(fs *flag.FlagSet, args []string, consumed int) bool {
	for i := 0; i < consumed; i++ {
		a := args[i]
		if a == "--" {
			return i == consumed-1
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			return false
		}
		name := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-")
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			return false
		}
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			continue
		}
		i++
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
		group, tail := args[0], args[1:]
		if len(tail) > 0 && groupPrefix(group+" "+tail[0]) != "" {
			group, tail = group+" "+tail[0], tail[1:]
		}
		if prefix := groupPrefix(group); prefix != "" {
			group = strings.TrimSuffix(prefix, " ")
			switch {
			case len(tail) == 0 || isHelpFlag(tail[0]):
				groupHelp(stdout, prefix)
				return exitOK
			case len(tail) == 1 && isJSONFlag(tail[0]):
				helpJSON(stdout, prefix)
				return exitOK
			}
			var msg string
			switch {
			case strings.HasPrefix(tail[0], "-"):
				msg = fmt.Sprintf("%s needs a command before flags, such as pluxy %s", group, groupExample(prefix))
			default:
				msg = fmt.Sprintf("unknown %s command %q", group, tail[0])
			}
			if wantsJSON(args) {
				printError(stderr, true, usageError{msg + "; pluxy help " + group + " lists them"})
				return exitUsage
			}
			fmt.Fprintf(stderr, "pluxy: %s\n", msg)
			groupHelp(stderr, prefix)
		} else if slices.ContainsFunc(commands, func(c command) bool { return c.words == args[0] }) {
			fmt.Fprintf(stderr, "pluxy: %s takes no subcommand %q\n", args[0], args[1])
			help(stderr, "")
		} else {
			return runExtensionName(args, nil, stdout, stderr, getenv)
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
		printFlagDefaults(out, fs)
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
		rem := fs.Args()
		if len(rem) == 0 {
			break
		}
		if endedAtDoubleDash(fs, rest, len(rest)-len(rem)) {
			pos = append(pos, rem...)
			break
		}
		pos = append(pos, rem[0])
		rest = rem[1:]
		if len(pos) == cmd.verbatimAfter {
			pos = append(pos, rest...)
			*jsonOut = *jsonOut || wantsJSON(rest)
			break
		}
	}
	if len(pos) != len(cmd.args) && !(cmd.more && len(pos) > len(cmd.args)) && !(cmd.optional && len(pos) == len(cmd.args)-1) {
		usage := fmt.Sprintf("usage: pluxy %s%s [flags]", cmd.words, argsUsage(cmd))
		if !cmd.more && len(pos) > len(cmd.args) {
			usage = fmt.Sprintf("unexpected argument %q; %s", pos[len(cmd.args)], usage)
		}
		printError(stderr, *jsonOut, usageError{usage})
		if !*jsonOut && cmd.words == "tool show" && len(pos) == 0 {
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
	var fw *fieldWriter
	if o.fields != "" {
		if !*jsonOut {
			printError(stderr, false, usageError{"--fields picks names out of JSON: add --json"})
			return exitUsage
		}
		filter, ferr := parseFields(o.fields)
		if ferr != nil {
			printError(stderr, true, ferr)
			return exitUsage
		}
		if cmd.words == "events" {
			o.eventFields = filter
		} else {
			fw = &fieldWriter{dst: stdout, filter: filter, command: showJSONCommand(cmd, pos)}
			stdout = fw
		}
	}
	var urlFlagSet, keyFlagSet bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "url":
			urlFlagSet = true
		case "key":
			keyFlagSet = true
		}
	})
	var t target
	var err, notRunning error
	urlGiven := *addr != "" || getenv("PLUXY_URL") != ""
	if !cmd.noCore && !cmd.alone {
		t, err = findCore(where{command: commandLine(cmd, pos), configFlag: *configPath, urlFlag: *addr, keyFlag: *key, urlSet: urlFlagSet, keySet: keyFlagSet, getenv: getenv, local: cmd.local, useApp: !cmd.startsCore && !urlGiven})
		if err == nil {
			err = t.missingKey()
		}
		if err == nil && t.configFrom == fromApp && !*verbose {
			printAppCoreNotice(stderr, *jsonOut, t.usingAppNotice())
		}
		if err != nil && cmd.startsCore && !urlGiven && (errors.As(err, new(noConfigError)) || t.notStarted) {
			notRunning, err = err, nil
		}
	}
	if *verbose && err == nil && notRunning == nil && !cmd.local {
		if *jsonOut {
			fmt.Fprintf(stderr, "%s\n", t.describeJSON())
		} else {
			printError(stderr, false, errors.New(t.describe()))
		}
	}
	if err != nil {
		printError(stderr, *jsonOut, err)
		return exitCode(err, true)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	x := &invocation{ctx: ctx, client: &management.Client{URL: t.url, Key: t.key, HTTP: t.http, IfMatch: ifMatchHeader(o.ifMatch)}, args: pos, opts: o, json: *jsonOut, stdin: stdin, stdout: stdout, stderr: stderr, tty: tty, target: t,
		configFlag: *configPath, getenv: getenv, urlGiven: urlGiven, notRunning: notRunning}
	x.ownVersion, _, _ = buildinfo.Get()
	x.client.Seen = warnOnOtherAPI(stderr, *jsonOut, t.url)
	err = cmd.run(x)
	if fw != nil {
		err = fw.settle(err)
	}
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
