package main

import (
	"encoding/json"
	"flag"
	"io"
	"slices"
	"strings"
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

type helpCommand struct {
	Command  string        `json:"command"`
	Usage    string        `json:"usage"`
	Summary  string        `json:"summary"`
	Flags    []helpFlag    `json:"flags"`
	Examples []helpExample `json:"examples"`
}

func helpJSON(w io.Writer, prefix string) {
	out := struct {
		Commands []helpCommand `json:"commands"`
	}{Commands: []helpCommand{}}
	for i := range commands {
		c := &commands[i]
		if !strings.HasPrefix(c.words+" ", prefix) {
			continue
		}
		hc := helpCommand{Command: c.words, Usage: "pluxy " + c.words + argsUsage(c), Summary: c.summary, Flags: []helpFlag{}, Examples: []helpExample{}}
		fs, _, _, _, _, _ := flagSetFor(c, new(opts))
		fs.VisitAll(func(f *flag.Flag) {
			value, usage := flag.UnquoteUsage(f)
			hc.Flags = append(hc.Flags, helpFlag{Name: f.Name, Value: value, Default: f.DefValue, Usage: usage})
		})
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
	i := slices.IndexFunc(args, func(a string) bool { return wantsJSON([]string{a}) })
	if i < 0 {
		return args, false
	}
	return slices.Delete(slices.Clone(args), i, i+1), true
}
