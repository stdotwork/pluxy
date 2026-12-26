package main

import (
	"encoding/json"
	"flag"
	"io"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

type helpFlag struct {
	Name    string `json:"name"`
	Value   string `json:"value,omitempty"`
	Default string `json:"default,omitempty"`
	Usage   string `json:"usage"`
}

type helpExample struct {
	Line string `json:"line"`
	What string `json:"what,omitempty"`
}

type helpArgument struct {
	Name       string `json:"name"`
	Optional   bool   `json:"optional,omitempty"`
	Repeatable bool   `json:"repeatable,omitempty"`
}

type helpCommand struct {
	Arguments   []helpArgument `json:"arguments,omitempty"`
	Aliases     []string       `json:"aliases,omitempty"`
	Routes      []string       `json:"routes,omitempty"`
	EventTypes  []string       `json:"event_types,omitempty"`
	Command     string         `json:"command"`
	Usage       string         `json:"usage"`
	Summary     string         `json:"summary"`
	GlobalFlags *bool          `json:"global_flags,omitempty"`
	Flags       []helpFlag     `json:"flags"`
	Examples    []helpExample  `json:"examples"`
}

func flagsOf(fs *flag.FlagSet, skip map[string]bool) []helpFlag {
	out := []helpFlag{}
	fs.VisitAll(func(f *flag.Flag) {
		if skip[f.Name] {
			return
		}
		value, usage := flag.UnquoteUsage(f)
		out = append(out, helpFlag{Name: f.Name, Value: value, Default: f.DefValue, Usage: usage})
	})
	return out
}

func globalFlagSet() (map[string]bool, []helpFlag) {
	fs, _, _, _, _, _ := flagSetFor(&command{}, new(opts))
	names := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) { names[f.Name] = true })
	return names, flagsOf(fs, nil)
}

func ownFlagsCommand(name, usage, summary string, define func(*flag.FlagSet)) helpCommand {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	define(fs)
	no := false
	hc := helpCommand{Command: name, Usage: usage, Summary: summary, GlobalFlags: &no, Flags: flagsOf(fs, nil), Examples: []helpExample{}}
	for _, e := range commandExamples[name] {
		hc.Examples = append(hc.Examples, helpExample{Line: e.line, What: e.what})
	}
	return hc
}

func standaloneCommands() []helpCommand {
	return []helpCommand{
		ownFlagsCommand("serve", "pluxy serve [flags]", "run core in the foreground until Ctrl-C (pluxy with no command does too)", func(fs *flag.FlagSet) { defineServeFlags(fs) }),
		ownFlagsCommand("init", "pluxy init [flags]", "write a first config with a new client key and management key, without starting core", func(fs *flag.FlagSet) { defineInitFlags(fs) }),
		ownFlagsCommand("version", "pluxy version [--json]", "print the build's version, commit and build date", func(fs *flag.FlagSet) { defineVersionFlags(fs) }),
		ownFlagsCommand("mcp", "pluxy mcp [--allow-changes] [--config file | --url address --key key]", "serve pluxy's tools to a coding agent over MCP on standard input and output: quota, models, routes, failed requests, coding tools", func(fs *flag.FlagSet) { defineMCPFlags(fs, new(string), new(string), new(string), new(bool)) }),
		{Command: "completion", Arguments: []helpArgument{{Name: "bash|zsh|fish|powershell"}}, Usage: "pluxy completion <bash|zsh|fish|powershell>", Summary: "print the script that completes pluxy commands and flags in that shell", Flags: []helpFlag{}, Examples: []helpExample{
			{Line: "pluxy completion bash > /etc/bash_completion.d/pluxy"},
			{Line: "pluxy completion zsh > \"${fpath[1]}/_pluxy\""},
		}},
	}
}

func helpJSON(w io.Writer, prefix string) {
	globalNames, global := globalFlagSet()
	out := struct {
		GlobalFlags          []helpFlag    `json:"global_flags"`
		GlobalFlagsPlacement string        `json:"global_flags_placement"`
		Commands             []helpCommand `json:"commands"`
	}{GlobalFlags: global, GlobalFlagsPlacement: "--json, --verbose, --config, --url and --key go before or after the command: pluxy --url A --key K status and pluxy status --url A --key K are the same; fields and a command's own flags go after it", Commands: []helpCommand{}}
	for _, hc := range standaloneCommands() {
		if strings.HasPrefix(hc.Command+" ", prefix) {
			out.Commands = append(out.Commands, hc)
		}
	}
	for i := range commands {
		c := &commands[i]
		if !strings.HasPrefix(c.words+" ", prefix) {
			continue
		}
		hc := helpCommand{Command: c.words, Aliases: c.aliases, Usage: "pluxy " + c.words + argsUsage(c), Summary: c.summary, Examples: []helpExample{}}
		if prefix != "" {
			hc.Routes = c.routes
			for i, name := range c.args {
				last := i == len(c.args)-1
				hc.Arguments = append(hc.Arguments, helpArgument{Name: name, Optional: last && c.optional, Repeatable: last && c.more})
			}
		}
		if c.words == "events" {
			hc.EventTypes = []string{
				management.EventAccountChanged,
				management.EventClientChanged,
				management.EventComputersRunning,
				management.EventConfigChanged,
				management.EventCoreStarted,
				management.EventDeviceAsked,
				management.EventDevicesChanged,
				management.EventLinkChanged,
				management.EventNotification,
				management.EventOutageChanged,
				management.EventPackageChanged,
				management.EventPackageLog,
				management.EventPiecesChanged,
				management.EventQuotaUpdated,
				management.EventRequestFinished,
				management.EventRequestStarted,
			}
		}
		fs, _, _, _, _, _ := flagSetFor(c, new(opts))
		if c.noCore || c.alone {
			no := false
			hc.GlobalFlags = &no
			hc.Flags = flagsOf(fs, nil)
		} else {
			hc.Flags = flagsOf(fs, globalNames)
		}
		for _, e := range commandExamples[c.words] {
			hc.Examples = append(hc.Examples, helpExample{Line: e.line, What: e.what})
		}
		out.Commands = append(out.Commands, hc)
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
}

func takeJSONFlag(args []string) ([]string, bool) {
	for i, a := range args {
		if a == "--" {
			return args, false
		}
		if isJSONFlag(a) {
			return slices.Delete(slices.Clone(args), i, i+1), true
		}
	}
	return args, false
}
