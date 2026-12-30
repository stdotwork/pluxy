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
	if best == nil && len(args) > 0 && groupNames[args[0]] != "" {
		group, rest := groupNames[args[0]], args[1:]
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			best, _ = find([]string{group, listOf(group)})
			return best, rest
		}
		if best, after := find(append([]string{group}, rest...)); best != nil {
			return best, after
		}
	}
	return best, args[n:]
}

var groupNames = map[string]string{
	"accounts": "account", "keys": "key", "models": "model", "tools": "tool", "extension": "ext", "extensions": "ext", "package": "ext", "packages": "ext",
	"computer": "device", "computers": "device", "devices": "device", "sessions": "session", "chains": "chain", "strategies": "strategy", "outages": "outage", "themes": "theme",
}

func listOf(group string) string {
	if group == "session" {
		return "pins"
	}
	return "list"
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

func listOfGroup(group string, tail []string, stdout io.Writer) []string {
	list := append(strings.Fields(group), "list")
	switch {
	case !slices.ContainsFunc(commands, func(c command) bool { return c.words == group+" list" }):
		return nil
	case len(tail) == 0 && drawnTo(stdout).drawn():
		return list
	case group == "settings" && len(tail) > 0 && !strings.HasPrefix(tail[0], "-") && !slices.ContainsFunc(tail, isHelpFlag):
		return append(list, tail...)
	}
	return nil
}

func runCLIWithInput(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string, tty bool) int {
	if args[0] == "help" {
		return runHelp(args[1:], stdout, stderr, getenv)
	}
	cmd, rest := find(args)
	if cmd == nil {
		group, tail := cmpOr(groupNames[args[0]], args[0]), args[1:]
		if len(tail) > 0 && groupPrefix(group+" "+tail[0]) != "" {
			group, tail = group+" "+tail[0], tail[1:]
		}
		if prefix := groupPrefix(group); prefix != "" {
			group = strings.TrimSuffix(prefix, " ")
			if listed := listOfGroup(group, tail, stdout); listed != nil {
				code := runCLIWithInput(listed, stdin, stdout, stderr, getenv, tty)
				if s := drawnTo(stdout); code == exitOK && len(tail) == 0 {
					printLines(stdout, s, []line{hint("All it can do: ", "pluxy help "+group)})
				}
				return code
			}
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
			if drawError(stderr, nil, nil, target{}, withNextStep{errors.New(msg), nearestIn(prefix, tail[0]) + "pluxy help " + group + " lists them"}) {
				return exitUsage
			}
			fmt.Fprintf(stderr, "pluxy: %s\n", msg)
			groupHelp(stderr, prefix)
		} else if slices.ContainsFunc(commands, func(c command) bool { return c.words == args[0] }) {
			printError(stderr, wantsJSON(args), usageError{fmt.Sprintf("run pluxy %s with each command word passed separately", args[0])})
		} else {
			return runExtensionName(args, nil, stdout, stderr, getenv)
		}
		return exitUsage
	}
	var o opts
	fs, jsonOut, verbose, configPath, addr, key := flagSetFor(cmd, &o)
	fs.Usage = func() {
		out := prose(fs.Output())
		fmt.Fprintf(out, "usage: pluxy %s%s [flags]\n", cmd.words, argsNamed(cmd, drawnTo(fs.Output()).drawn()))
		if cmd.summary != "" {
			fmt.Fprintf(out, "  %s\n", cmd.summary)
		}
		printExamples(out, cmd.words)
		ownFlags(fs.Output(), fs)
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
			if (cmd.words == "link" || cmd.words == "link switch") && slices.ContainsFunc(origRest, func(arg string) bool { return strings.Contains(arg, management.JoinCodePrefix) }) {
				err = usageError{"pass the join code as a separate argument or use - to read it from standard input"}
			}
			if *jsonOut || wantsJSON(origRest) {
				printError(stderr, true, usageError{err.Error()})
				return exitUsage
			}
			if drawError(stderr, cmd, nil, target{}, withNextStep{flagError(err), flagHint(fs, err) + "pluxy " + cmd.words + " -h explains each one"}) {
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
	missing := ""
	if len(pos) == len(cmd.args)-1 && !cmd.optional && !cmd.more && tty && !*jsonOut && drawnTo(stdout).drawn() {
		missing = kindOfArg(cmd, len(pos))
	}
	if len(pos) != len(cmd.args) && missing == "" && !(cmd.more && len(pos) > len(cmd.args)) && !(cmd.optional && len(pos) == len(cmd.args)-1) {
		usage := fmt.Sprintf("usage: pluxy %s%s [flags]", cmd.words, argsNamed(cmd, !*jsonOut && drawnTo(stderr).drawn()))
		if !cmd.more && len(pos) > len(cmd.args) && cmd.words != "link switch" && !strings.Contains(pos[len(cmd.args)], management.JoinCodePrefix) {
			usage = fmt.Sprintf("unexpected argument %q; %s", pos[len(cmd.args)], usage)
		}
		if ex := commandExamples[cmd.words]; len(ex) > 0 && !*jsonOut && drawError(stderr, cmd, pos, target{}, withNextStep{usageError{usage}, "such as: " + ex[0].line}) {
			return exitUsage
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
		if err != nil && cmd.offline && !urlGiven && !errors.As(err, new(usageError)) {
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
		printCLIError(stderr, *jsonOut, cmd, pos, t, err)
		return exitCode(err, true)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	x := &invocation{ctx: ctx, client: &management.Client{URL: t.url, Key: t.key, HTTP: t.http, IfMatch: ifMatchHeader(o.ifMatch)}, args: pos, opts: o, json: *jsonOut, stdin: stdin, stdout: stdout, stderr: stderr, tty: tty, target: t,
		configFlag: *configPath, getenv: getenv, urlGiven: urlGiven, notRunning: notRunning, missing: missing}
	x.ownVersion, _, _ = buildinfo.Get()
	x.client.Seen = warnOnOtherAPI(stderr, *jsonOut, t.url)
	err = x.runNamed(cmd)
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
