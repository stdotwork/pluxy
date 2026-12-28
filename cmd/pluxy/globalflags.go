package main

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
)

var standaloneWords = []string{"serve", "init", "version", "completion", "mcp", completeWord}

type globalFlagValues struct {
	json, verbose  bool
	config         string
	url, key       string
	urlSet, keySet bool
}

func defineGlobalFlags(fs *flag.FlagSet) *globalFlagValues {
	g := new(globalFlagValues)
	fs.BoolVar(&g.json, "json", false, "")
	fs.BoolVar(&g.verbose, "verbose", false, "")
	fs.StringVar(&g.config, "config", "", "")
	fs.StringVar(&g.url, "url", "", "")
	fs.StringVar(&g.key, "key", "", "")
	return g
}

func parseGlobalFlags(lead []string) (*globalFlagValues, error) {
	fs := flag.NewFlagSet("pluxy", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	g := defineGlobalFlags(fs)
	if err := fs.Parse(lead); err != nil {
		return nil, usageError{err.Error()}
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "url":
			g.urlSet = true
		case "key":
			g.keySet = true
		}
	})
	return g, nil
}

func flagName(arg string) (name string, hasValue bool) {
	name = strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
	name, _, hasValue = strings.Cut(name, "=")
	return name, hasValue
}

func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

func splitLeadingFlags(args []string) (lead, rest []string, serveOnly string, ok bool) {
	serve := flag.NewFlagSet("pluxy serve", flag.ContinueOnError)
	serve.SetOutput(io.Discard)
	defineServeFlags(serve)
	global := flag.NewFlagSet("pluxy", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	defineGlobalFlags(global)
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") && args[i] != "-" && args[i] != "--" {
		name, hasValue := flagName(args[i])
		takesValue := false
		if f := global.Lookup(name); f != nil {
			takesValue = !isBoolFlag(f)
		} else if f := serve.Lookup(name); f != nil {
			if serveOnly == "" {
				serveOnly = args[i]
			}
			takesValue = !isBoolFlag(f)
		} else {
			return nil, args, "", false
		}
		i++
		if takesValue && !hasValue {
			if i >= len(args) {
				return nil, args, "", false
			}
			i++
		}
	}
	if i == 0 || i >= len(args) || args[i] == "--" || args[i] == "-" {
		return nil, args, "", false
	}
	return args[:i], args[i:], serveOnly, true
}

func onlyJSONFlags(lead []string) bool {
	return !slices.ContainsFunc(lead, func(a string) bool { return !isJSONFlag(a) })
}

func runLeadingFlags(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string, tty bool) (rest []string, code int, handled bool) {
	lead, tail, serveOnly, ok := splitLeadingFlags(args)
	if !ok {
		return args, 0, false
	}
	asJSON := wantsJSON(lead)
	word := tail[0]
	if serveOnly != "" && !slices.Contains(standaloneWords, word) {
		name, _ := flagName(serveOnly)
		printError(stderr, asJSON, usageError{fmt.Sprintf("--%s is a flag of pluxy serve, not of %q: put it after serve (pluxy serve --%s ...), or leave it out; before a command pluxy takes --json, --verbose, --config, --url and --key", name, word, name)})
		return nil, exitUsage, true
	}
	switch {
	case word == "help":
		if !onlyJSONFlags(lead) {
			printError(stderr, asJSON, usageError{"pluxy help takes --json before it, and no other flag"})
			return nil, exitUsage, true
		}
		return slices.Concat(tail[:1], lead, tail[1:]), 0, false
	case slices.Contains(standaloneWords, word):
		return slices.Concat(tail[:1], lead, tail[1:]), 0, false
	}
	if cmd, after := find(tail); cmd != nil {
		n := len(tail) - len(after)
		return nil, runCLIWithInput(slices.Concat(tail[:n], lead, after), stdin, stdout, stderr, getenv, tty), true
	}
	if groupPrefix(word) != "" {
		return nil, runCLIWithInput(slices.Concat(tail, lead), stdin, stdout, stderr, getenv, tty), true
	}
	return nil, runExtensionName(tail, lead, stdout, stderr, getenv), true
}
