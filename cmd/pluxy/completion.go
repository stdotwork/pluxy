package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/buildinfo"
)

const completeWord = "__complete"

var shells = []string{"bash", "zsh", "fish", "powershell"}

var completionScripts = map[string]string{
	"bash": `_pluxy() {
  local IFS=$'\n'
  COMPREPLY=($(pluxy ` + completeWord + ` "${COMP_LINE:0:COMP_POINT}"))
}
complete -F _pluxy pluxy
`,
	"zsh": `#compdef pluxy
_pluxy() {
  local -a candidates
  candidates=("${(@f)$(pluxy ` + completeWord + ` "${BUFFER[1,CURSOR]}")}")
  compadd -- $candidates
}
compdef _pluxy pluxy
`,
	"fish": `complete -c pluxy -f -a '(pluxy ` + completeWord + ` (commandline -cp))'
`,
	"powershell": `Register-ArgumentCompleter -Native -CommandName pluxy -ScriptBlock {
  param($wordToComplete, $commandAst, $cursorPosition)
  $line = $commandAst.ToString()
  $upTo = $cursorPosition - $commandAst.Extent.StartOffset
  if ($upTo -lt $line.Length) { $line = $line.Substring(0, $upTo) }
  if ($wordToComplete -eq '') { $line += ' ' }
  pluxy ` + completeWord + ` $line | ForEach-Object {
    [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
  }
}
`,
}

func runCompletion(args []string, stdout, stderr io.Writer) int {
	asJSON := wantsJSON(args)
	args, _ = takeJSONFlag(args)
	if len(args) != 1 || !slices.Contains(shells, args[0]) {
		printError(stderr, asJSON, usageError{"usage: pluxy completion <" + strings.Join(shells, "|") + ">"})
		return exitUsage
	}
	fmt.Fprint(stdout, completionScripts[args[0]])
	return exitOK
}

func runComplete(args []string, stdout io.Writer) int {
	line := ""
	if len(args) > 0 {
		line = args[0]
	}
	for _, c := range completions(line) {
		fmt.Fprintln(stdout, c)
	}
	return exitOK
}

func completions(line string) []string {
	words := strings.Fields(line)
	if len(words) > 0 {
		words = words[1:]
	}
	cur := ""
	if len(words) > 0 && !strings.HasSuffix(line, " ") {
		cur, words = words[len(words)-1], words[:len(words)-1]
	}
	out := completionCandidates(words, cur)
	out = slices.DeleteFunc(out, func(s string) bool { return !strings.HasPrefix(s, cur) })
	slices.Sort(out)
	return slices.Compact(out)
}

func completionCandidates(prior []string, cur string) []string {
	wantFlag := strings.HasPrefix(cur, "-")
	args, asJSON := takeJSONFlag(prior)
	if len(args) > 0 && (args[0] == "help" || isHelpFlag(prior[0])) {
		if !wantFlag {
			return commandCandidates(args[1:])
		}
		if asJSON || slices.Contains(args, "--") {
			return nil
		}
		return []string{"--json"}
	}
	if wantFlag {
		return flagCandidates(prior)
	}
	if len(prior) == 1 && prior[0] == "completion" {
		return slices.Clone(shells)
	}
	out := commandCandidates(prior)
	if len(prior) == 0 {
		out = append(out, "help")
	}
	return out
}

func commandCandidates(prior []string) []string {
	var out []string
	if len(prior) == 0 {
		out = append(out, "serve", "init", "version", "completion", "mcp")
	}
	for i := range commands {
		names := commandNames(&commands[i])
		if len(prior) == 0 {
			names = names[:1]
		}
		for _, name := range names {
			w := strings.Fields(name)
			if len(w) > len(prior) && slices.Equal(w[:len(prior)], prior) {
				out = append(out, w[len(prior)])
			}
		}
	}
	return out
}

func flagCandidates(prior []string) []string {
	var fs *flag.FlagSet
	switch {
	case len(prior) > 0 && prior[0] == "serve":
		fs = flag.NewFlagSet("serve", flag.ContinueOnError)
		defineServeFlags(fs)
	case len(prior) > 0 && prior[0] == "init":
		fs = flag.NewFlagSet("init", flag.ContinueOnError)
		defineInitFlags(fs)
	case len(prior) > 0 && prior[0] == "version":
		fs = flag.NewFlagSet("version", flag.ContinueOnError)
		defineVersionFlags(fs)
	case len(prior) > 0 && prior[0] == "mcp":
		fs = flag.NewFlagSet("mcp", flag.ContinueOnError)
		defineMCPFlags(fs, new(string), new(string), new(string), new(bool))
	default:
		cmd, _ := find(prior)
		if cmd == nil {
			return nil
		}
		fs, _, _, _, _, _ = flagSetFor(cmd, new(opts))
	}
	var out []string
	fs.VisitAll(func(f *flag.Flag) { out = append(out, "--"+f.Name) })
	return out
}

func defineVersionFlags(fs *flag.FlagSet) *bool {
	return fs.Bool("json", false, "print the version, commit and build date as one JSON object")
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pluxy version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := defineVersionFlags(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		msg := "usage: pluxy version [--json]"
		if err != nil {
			msg = err.Error() + "; " + msg
		}
		printError(stderr, wantsJSON(args), usageError{msg})
		return exitUsage
	}
	if *asJSON {
		v, c, d := buildinfo.Get()
		b, _ := json.Marshal(struct {
			Version string `json:"version"`
			Commit  string `json:"commit"`
			Built   string `json:"built"`
		}{Version: v, Commit: c, Built: d})
		fmt.Fprintf(stdout, "%s\n", b)
		return exitOK
	}
	fmt.Fprintln(stdout, buildinfo.Line())
	return exitOK
}
