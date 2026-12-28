package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/management"
)

const (
	exitInterrupted = 130
	helpAskTimeout  = 3 * time.Second
)

type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

type commandFailed struct {
	command string
	detail  management.ErrorDetail
}

func (e commandFailed) Error() string { return e.command + ": " + e.detail.Message }

type extensionRefusal struct{ message, code string }

func (e extensionRefusal) Error() string { return e.message }

type noLookup struct {
	name string
	err  error
	text string
}

func (e noLookup) Error() string {
	return fmt.Sprintf("%q is not a pluxy command, and pluxy could not look for an extension command of that name: %s", e.name, e.text)
}

func (e noLookup) Unwrap() error { return e.err }

func (e noLookup) humanText() string { return e.Error() }

type lostConnection struct {
	name string
	err  *management.UnreachableError
}

func (e lostConnection) Error() string {
	return fmt.Sprintf("the connection to core at %s ended before %s finished: %v", e.err.URL, e.name, e.err.Err)
}

func (e lostConnection) Unwrap() error { return e.err }

func (e lostConnection) humanText() string { return e.Error() }

var extCommandsCommand = command{words: "ext commands", routes: []string{"GET /extensions/commands"}, summary: "the commands installed packages add, run as pluxy <name>",
	run: func(x *invocation) error {
		var r management.CommandsReply
		return x.call(http.MethodGet, "/extensions/commands", nil, nil, &r, func() {
			if len(r.Commands) == 0 {
				x.printf("No extension commands.\n")
				return
			}
			rows := [][]string{{"NAME", "PACKAGE", "SUMMARY"}}
			for _, c := range r.Commands {
				rows = append(rows, []string{strings.TrimSpace(c.Name + " " + c.Usage), c.Package, c.Summary})
			}
			x.table(rows)
		})
	}}

var extRunCommand = command{words: "ext run", args: []string{"package", "command"}, more: true, verbatimAfter: 1, routes: []string{"POST /extensions/commands/run"},
	summary: "run a package's command; every word after the command name goes to it unchanged, so pluxy's own flags go before the package",
	run: func(x *invocation) error {
		return x.runExtension(x.args[0], x.args[1], x.args[2:], false)
	}}

func (x *invocation) runExtension(pkg, name string, args []string, byName bool) error {
	if args == nil {
		args = []string{}
	}
	for i, a := range args {
		if !utf8.ValidString(a) {
			return usageError{fmt.Sprintf("argument %d of %s is not valid UTF-8, which a command cannot take", i+1, name)}
		}
	}
	req := management.CommandRunRequest{
		Package: pkg,
		Command: name,
		Args:    args,
		TTY:     stdoutIsTerminal(x.stdout) && !x.json && !wantsJSON(args),
	}
	stdout, flushOut := commandWriter(x.stdout, stdoutIsTerminal(x.stdout))
	stderr, flushErr := commandWriter(x.stderr, stderrIsTerminal(x.stderr))
	var (
		code    int
		failure *management.ErrorDetail
		started bool
		werr    error
	)
	err := x.client.RunCommand(x.ctx, req, func(line management.CommandOutput) error {
		started = true
		var w io.Writer
		switch line.Type {
		case management.CommandOut:
			w = stdout
		case management.CommandErr:
			w = stderr
		case management.CommandExit:
			code = line.Code
		case management.CommandError:
			failure = line.Error
			if failure == nil {
				failure = &management.ErrorDetail{Code: "extension_crashed", Message: "the command ended with an error and no reason"}
			}
		}
		if w == nil {
			return nil
		}
		if _, err := io.WriteString(w, line.Text); err != nil {
			werr = err
			return err
		}
		return nil
	})
	werr = cmp.Or(werr, flushOut(), flushErr())
	switch {
	case x.ctx.Err() != nil:
		return exitStatus(exitInterrupted)
	case werr != nil:
		return werr
	case err != nil:
		return extensionRunError(err, name, byName, started, x.target)
	case failure != nil:
		return commandFailed{command: name, detail: *failure}
	case code != 0:
		return exitStatus(code)
	}
	return nil
}

func extensionRunError(err error, name string, byName, started bool, t target) error {
	var ae *management.APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case http.StatusNotFound:
			if byName {
				return extensionRefusal{message: fmt.Sprintf("unknown command %q", name), code: "invalid_request"}
			}
			return extensionRefusal{message: ae.Message, code: "not_found"}
		case http.StatusConflict:
			return extensionRefusal{message: ae.Message, code: "conflict"}
		}
		return err
	}
	var u *management.UnreachableError
	switch {
	case errors.As(err, &u) && started:
		return lostConnection{name: name, err: u}
	case errors.As(err, &u) && byName:
		return noLookup{name: name, err: err, text: formatHumanError(nil, nil, t, err)}
	}
	return err
}

func commandWriter(w io.Writer, terminal bool) (io.Writer, func() error) {
	if !terminal {
		return w, func() error { return nil }
	}
	e := &escapeWriter{w: w, live: true}
	return e, e.flush
}

func runExtensionName(args, lead []string, stdout, stderr io.Writer, getenv func(string) string) int {
	name, rest := args[0], args[1:]
	g, err := parseGlobalFlags(lead)
	if err != nil {
		printError(stderr, wantsJSON(lead), err)
		return exitUsage
	}
	if g.json && !wantsJSON(rest) {
		rest = append([]string{"--json"}, rest...)
	}
	asJSON := wantsJSON(rest)
	urlGiven := g.url != "" || getenv("PLUXY_URL") != ""
	t, err := findCore(where{configFlag: g.config, urlFlag: g.url, keyFlag: g.key, urlSet: g.urlSet, keySet: g.keySet, getenv: getenv, useApp: !urlGiven})
	if err == nil {
		err = t.missingKey()
	}
	if err == nil && t.configFrom == fromApp && !g.verbose {
		printAppCoreNotice(stderr, asJSON, t.usingAppNotice())
	}
	if err == nil && g.verbose {
		if asJSON {
			fmt.Fprintf(stderr, "%s\n", t.describeJSON())
		} else {
			printError(stderr, false, errors.New(t.describe()))
		}
	}
	if err != nil {
		var ue usageError
		if !errors.As(err, &ue) {
			if !asJSON && drawError(stderr, nil, nil, target{}, withNextStep{fmt.Errorf("there is no command pluxy %s", name), unknownCommandNext(name)}) {
				return exitCode(noLookup{name: name, err: err}, true)
			}
			err = noLookup{name: name, err: err, text: err.Error()}
		}
		printError(stderr, asJSON, err)
		return exitCode(err, true)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	x := &invocation{ctx: ctx, client: &management.Client{URL: t.url, Key: t.key, HTTP: t.http}, json: asJSON, stdout: stdout, stderr: stderr, target: t, getenv: getenv}
	err = x.runExtension("", name, rest, true)
	if err == nil {
		return exitOK
	}
	var es exitStatus
	if errors.As(err, &es) {
		return int(es)
	}
	var refused extensionRefusal
	if errors.As(err, &refused) && refused.code == "invalid_request" && !asJSON {
		if drawError(stderr, nil, nil, t, withNextStep{fmt.Errorf("there is no command pluxy %s", name), unknownCommandNext(name)}) {
			return exitCode(err, false)
		}
		fmt.Fprintf(stderr, "pluxy: unknown command %q; %s\n", name, unknownCommandNext(name))
		return exitCode(err, false)
	}
	printCLIError(stderr, asJSON, nil, nil, t, err)
	return exitCode(err, false)
}

func unknownCommandNext(name string) string {
	reach := 2
	if len(name) <= 4 {
		reach = 1
	}
	var near []string
	for word := range builtinWords() {
		if groupNames[word] == "" && editDistance(word, name) <= reach {
			near = append(near, "pluxy "+word)
		}
	}
	if len(near) == 0 {
		return "pluxy help lists the commands"
	}
	slices.Sort(near)
	return "did you mean " + strings.Join(near, " or ") + "? pluxy help lists the commands"
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

var builtinWords func() map[string]bool

func init() {
	builtinWords = sync.OnceValue(func() map[string]bool {
		words := map[string]bool{"help": true}
		for _, word := range standaloneWords {
			words[word] = true
		}
		for i := range commands {
			for _, name := range commandNames(&commands[i]) {
				first, _, _ := strings.Cut(name, " ")
				words[first] = true
			}
		}
		for word := range groupNames {
			words[word] = true
		}
		return words
	})
}

func isBuiltinWord(word string) bool { return builtinWords()[word] }

func remoteNote(coreURL string) string {
	if onThisComputer(coreURL) {
		return ""
	}
	return "they run on the core at " + coreURL
}

type extensionLookup struct {
	commands []management.Command
	url      string
	why      string
}

func lookUpExtensionCommands(ctx context.Context, getenv func(string) string) extensionLookup {
	t, err := findCore(where{getenv: getenv, useApp: getenv("PLUXY_URL") == ""})
	if err == nil {
		err = t.missingKey()
	}
	if err != nil {
		return extensionLookup{why: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, helpAskTimeout)
	defer cancel()
	client := &management.Client{URL: t.url, Key: t.key, HTTP: t.http}
	found, err := client.Commands(ctx)
	res := extensionLookup{commands: found, url: t.url}
	var ae *management.APIError
	switch {
	case err == nil:
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.why = fmt.Sprintf("core at %s did not answer within %d seconds", t.url, int(helpAskTimeout/time.Second))
	case ctx.Err() != nil:
		res.why = "interrupted"
	case management.IsUnreachable(err):
		res.why = fmt.Sprintf("no core is listening at %s", t.url)
	case errors.As(err, &ae) && ae.Status == http.StatusUnauthorized:
		res.why = fmt.Sprintf("core at %s refused the management key", t.url)
	default:
		res.why = err.Error()
	}
	return res
}

func extensionHelp(ctx context.Context, w io.Writer, getenv func(string) string) {
	shown := func(s string) string { return s }
	if stdoutIsTerminal(w) {
		shown = escapeTableCell
	}
	found := lookUpExtensionCommands(ctx, getenv)
	if found.why != "" {
		fmt.Fprintf(w, "\nExtension commands could not be listed: %s.\n", shown(found.why))
		return
	}
	if len(found.commands) == 0 {
		return
	}
	heading := "From extensions"
	if note := remoteNote(found.url); note != "" {
		heading += " (" + note + ")"
	}
	fmt.Fprintf(w, "\n%s:\n", shown(heading))
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range found.commands {
		summary := fmt.Sprintf("%s (%s)", c.Summary, c.PackageTitle)
		if isBuiltinWord(c.Name) {
			summary += fmt.Sprintf(" (hidden by pluxy's own; run: pluxy ext run %s %s)", c.Package, c.Name)
		}
		fmt.Fprintf(tw, "  %s\t%s\n", shown(strings.TrimSpace(c.Name+" "+c.Usage)), shown(summary))
	}
	tw.Flush()
}

func extensionCommandHelp(ctx context.Context, name string, stdout io.Writer, getenv func(string) string) (found bool, why string) {
	shown := func(s string) string { return s }
	if stdoutIsTerminal(stdout) {
		shown = escapeTableCell
	}
	look := lookUpExtensionCommands(ctx, getenv)
	if look.why != "" {
		return false, look.why
	}
	for _, c := range look.commands {
		if c.Name != name {
			continue
		}
		if found {
			fmt.Fprintln(stdout)
		}
		found = true
		fmt.Fprintf(stdout, "usage: pluxy %s\n", shown(strings.TrimSpace(c.Name+" "+c.Usage)))
		fmt.Fprintf(stdout, "  %s\n", shown(c.Summary))
		fmt.Fprintf(stdout, "  from the package %s (%s)\n", shown(c.PackageTitle), shown(c.Package))
		if note := remoteNote(look.url); note != "" {
			fmt.Fprintf(stdout, "  %s\n", shown(note))
		}
	}
	return found, ""
}
