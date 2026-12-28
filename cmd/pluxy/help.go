package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/home"
)

func argsUsage(cmd *command) string { return argsNamed(cmd, false) }

func argsNamed(cmd *command, forPeople bool) string {
	out := ""
	for i, a := range cmd.args {
		if kind := kindOfArg(cmd, i); forPeople && a == "id" && kind != "" {
			a = strings.ReplaceAll(strings.TrimPrefix(kind, "quota "), "agent ", "")
		}
		if cmd.optional && i == len(cmd.args)-1 {
			out += " [" + a + "]"
			continue
		}
		out += " <" + a + ">"
	}
	if cmd.more {
		out += "..."
	}
	return out
}

func groupPrefix(word string) string {
	prefix := word + " "
	if slices.ContainsFunc(commands, func(c command) bool { return strings.HasPrefix(c.words, prefix) }) {
		return prefix
	}
	for i := range commands {
		c := &commands[i]
		for _, alias := range c.aliases {
			rest, ok := strings.CutPrefix(alias, prefix)
			if !ok {
				continue
			}
			if head, ok := strings.CutSuffix(c.words, rest); ok && head != "" {
				return head
			}
		}
	}
	return ""
}

var renamedGroups = []struct{ old, current string }{
	{"client", "tool"},
	{"quota-source", "outside-tool"},
}

func renamedNotes(prefix string) []string {
	var out []string
	for _, g := range renamedGroups {
		if prefix == "" || strings.HasPrefix(prefix, g.current+" ") || prefix == g.current {
			out = append(out, fmt.Sprintf("also: pluxy %s ... works as pluxy %s ...", g.old, g.current))
		}
	}
	return out
}

func printRenamedNotes(w io.Writer, prefix string) {
	for _, n := range renamedNotes(prefix) {
		fmt.Fprintf(w, "  %s\n", n)
	}
}

func groupHelp(w io.Writer, prefix string) {
	if s := drawnTo(w); s.drawn() {
		printLines(w, s, groupLines(prefix, s.width))
		return
	}
	fmt.Fprintf(w, "usage: pluxy %s<command> [flags]\n", prefix)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for i := range commands {
		c := &commands[i]
		if !strings.HasPrefix(c.words+" ", prefix) {
			continue
		}
		fmt.Fprintf(tw, "  %s\t%s\n", c.words+argsUsage(c), c.summary)
	}
	tw.Flush()
	printRenamedNotes(w, prefix)
}

func groupExample(prefix string) string {
	first := ""
	for i := range commands {
		c := &commands[i]
		if !strings.HasPrefix(c.words+" ", prefix) {
			continue
		}
		if c.words == prefix+"list" {
			return c.words
		}
		if first == "" {
			first = c.words
		}
	}
	return first
}

func isHelpFlag(arg string) bool {
	return slices.Contains([]string{"-h", "--h", "-help", "--help"}, arg)
}

func welcome(w io.Writer) {
	fmt.Fprintln(w, buildinfo.Line())
	fmt.Fprintln(w, "pluxy is one local address for your coding tools and apps, served from your AI accounts.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "To start it, run:")
	fmt.Fprintln(w, "  pluxy serve   run pluxy in this terminal until Ctrl-C; the first start shows how to sign in to its web panel")
	fmt.Fprintln(w, "  pluxy setup   or start pluxy in the background and set it up here: accounts and coding tools")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "pluxy help lists every command; pluxy serve -h lists what serve takes, such as -port.")
}

const serveSummary = "run core in the foreground until Ctrl-C. With no arguments, pluxy shows live status or how to start when both input and output are terminals. Otherwise it runs core."

func help(w io.Writer, prefix string) {
	fmt.Fprintln(w, "usage: pluxy serve [--config file] [flags]           "+serveSummary)
	fmt.Fprintln(w, "       pluxy init [--config file] [--port n] [--json]  write a first config (pluxy serve does when there is none)")
	fmt.Fprintln(w, "       pluxy [--json] [--verbose] [--config file | --url address --key key] <command>   (these flags also go after the command)")
	fmt.Fprintln(w, "       pluxy version [--json]                         print the build's version, commit and build date")
	fmt.Fprintln(w, "       pluxy completion <bash|zsh|fish|powershell>    print the script that completes pluxy in that shell")
	fmt.Fprintln(w, "       pluxy mcp [--allow-changes] [--config file | --url address --key key]  serve pluxy's tools to a coding agent over MCP")
	if prefix == "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "start here:")
		fmt.Fprintln(w, "  pluxy setup                         on a terminal: start pluxy, sign in and connect your coding tools, asking at each step")
		fmt.Fprintln(w, "  pluxy setup --yes --json            for scripts and agents: the same with no questions; it lists what needs a person")
		fmt.Fprintln(w, "  pluxy <command> -h                  a command's flags and examples")
		fmt.Fprintln(w, "  pluxy help --json                   every command and flag as JSON, for agents")
		fmt.Fprintln(w)
		if dir, err := home.Dir(os.Getenv); err == nil {
			fmt.Fprintf(w, "With no config file named, pluxy reads the config in pluxy's home, %s (%s names another).\nA config.json in this folder is read only when --config names it.\n", dir, home.Env)
		} else {
			fmt.Fprintf(w, "With no config file named, pluxy reads the config in pluxy's home, which cannot be found: %v.\nA config.json in this folder is read only when --config names it.\n", err)
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, "examples:")
		fmt.Fprintln(w, "  pluxy status                        core's state and running extensions")
		fmt.Fprintln(w, "  pluxy usage --since 24h --by model  request and token totals over the last 24 hours")
		fmt.Fprintln(w, "  pluxy account set <id> priority=5   change an account's routing priority")
	}
	fmt.Fprintln(w)
	var table strings.Builder
	tw := tabwriter.NewWriter(&table, 0, 0, 2, ' ', 0)
	for i := range commands {
		c := &commands[i]
		if !strings.HasPrefix(c.words+" ", prefix) {
			continue
		}
		line := c.words + argsUsage(c)
		fmt.Fprintf(tw, "  %s\t%s\n", line, c.summary)
	}
	tw.Flush()
	io.WriteString(w, table.String())
	printRenamedNotes(w, prefix)
}

func runHelp(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	args, asJSON := takeJSONFlag(args)
	if cmd, rest := find(args); cmd != nil && len(rest) == 0 {
		args = strings.Fields(cmd.words)
	}
	if len(args) > 0 {
		if p := groupPrefix(strings.Join(args, " ")); p != "" {
			args = strings.Fields(p)
		}
	}
	if asJSON {
		prefix := strings.Join(args, " ")
		known := slices.ContainsFunc(commands, func(c command) bool { return strings.HasPrefix(c.words+" ", prefix) }) ||
			slices.ContainsFunc(standaloneCommands(), func(c helpCommand) bool { return strings.HasPrefix(c.Command+" ", prefix) })
		if !known {
			printError(stderr, true, usageError{fmt.Sprintf("no command %q. See pluxy help --json", prefix)})
			return exitUsage
		}
		helpJSON(stdout, prefix)
		return exitOK
	}
	if s := drawnTo(stdout); s.drawn() {
		if len(args) == 0 {
			printLines(stdout, s, everydayLines(s.width))
			extensionHelp(ctx, prose(stdout), getenv)
			return exitOK
		}
		if p := strings.Join(args, " "); groupPrefix(p) != "" {
			groupHelp(stdout, p+" ")
			return exitOK
		}
		stdout, stderr = prose(stdout), prose(stderr)
	}
	if len(args) == 1 && args[0] == "all" {
		args = nil
	}
	if len(args) == 0 {
		help(stdout, "")
		extensionHelp(ctx, stdout, getenv)
		return exitOK
	}
	if len(args) == 1 && args[0] == "serve" {
		fmt.Fprintln(stdout, "usage: pluxy serve [--config file] [flags]   "+serveSummary)
		fmt.Fprintln(stdout, "  run pluxy serve -h for flags")
		return exitOK
	}
	if len(args) == 1 && args[0] == "init" {
		fmt.Fprintln(stdout, "usage: pluxy init [--config file] [--port n] [--json]  write a first config (pluxy serve does when there is none)")
		fmt.Fprintln(stdout, "  run pluxy init -h for flags")
		return exitOK
	}
	if len(args) == 1 && args[0] == "version" {
		fmt.Fprintln(stdout, "usage: pluxy version [--json]  print the build's version, commit and build date")
		return exitOK
	}
	if len(args) == 1 && args[0] == "mcp" {
		fmt.Fprintln(stdout, mcpUsage)
		fmt.Fprintln(stdout, "  run pluxy mcp -h for flags")
		return exitOK
	}
	if len(args) == 1 && args[0] == "completion" {
		fmt.Fprintln(stdout, "usage: pluxy completion <bash|zsh|fish|powershell>  print the script that completes pluxy in that shell")
		return exitOK
	}
	prefix := strings.Join(args, " ")
	matched := false
	for i := range commands {
		if strings.HasPrefix(commands[i].words+" ", prefix) {
			matched = true
			break
		}
	}
	if !matched {
		var why string
		if len(args) == 1 {
			var found bool
			if found, why = extensionCommandHelp(ctx, args[0], stdout, getenv); found {
				return exitOK
			}
		}
		if why != "" {
			fmt.Fprintf(stderr, "pluxy: no command %q. See pluxy help. (Extension commands could not be listed: %s.)\n", prefix, stderrShows(stderr)(why))
		} else {
			fmt.Fprintf(stderr, "pluxy: no command %q. See pluxy help.\n", prefix)
		}
		return exitUsage
	}
	help(stdout, prefix)
	printExamples(stdout, prefix)
	return exitOK
}
