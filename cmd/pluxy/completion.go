package main

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/management"
)

const completeWord = "__complete"

var shells = []string{"bash", "zsh", "fish", "powershell"}

var completionScripts = map[string]string{
	"bash": `_pluxy() {
  local IFS=$'\n'
  local line="${COMP_LINE:0:COMP_POINT}"
  local word="${line##* }"
  COMPREPLY=($(pluxy ` + completeWord + ` "$line"))
  COMPREPLY=("${COMPREPLY[@]#"${word%"$2"}"}")
  if [[ ${#COMPREPLY[@]} -eq 1 && "${COMPREPLY[0]}" == *[/=] ]]; then compopt -o nospace 2>/dev/null; fi
}
complete -F _pluxy pluxy
`,
	"zsh": `#compdef pluxy
_pluxy() {
  local -a words shown
  local -a lines
  local line wide=0
  lines=("${(@f)$(pluxy ` + completeWord + ` --notes "${LBUFFER}")}")
  for line in "${lines[@]}"; do
    [[ -n "$line" ]] || continue
    words+=("${line%%$'\t'*}")
    (( ${#words[-1]} > wide )) && wide=${#words[-1]}
  done
  for line in "${lines[@]}"; do
    [[ -n "$line" ]] || continue
    if [[ "$line" == *$'\t'* ]]; then
      shown+=("${(r:wide:)${line%%$'\t'*}}  ${line#*$'\t'}")
    else
      shown+=("$line")
    fi
  done
  if [[ ${#words} -eq 1 && "${words[1]}" == *[/=] ]]; then
    compadd -S '' -- "${words[@]}"
  elif [[ "${shown[*]}" == *'  '* ]]; then
    compadd -l -d shown -- "${words[@]}"
  else
    compadd -- "${words[@]}"
  fi
}
(( $+functions[compdef] )) || { autoload -Uz compinit && compinit; }
compdef _pluxy pluxy
`,
	"fish": `complete -c pluxy -f -a '(pluxy ` + completeWord + ` --notes (commandline -cp))'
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

var completionStart = map[string]string{
	"bash":       `echo 'source <(pluxy completion bash)' >> ~/.bashrc`,
	"zsh":        `echo 'source <(pluxy completion zsh)' >> ~/.zshrc`,
	"fish":       `pluxy completion fish > ~/.config/fish/completions/pluxy.fish`,
	"powershell": `Add-Content $PROFILE 'pluxy completion powershell | Out-String | Invoke-Expression'`,
}

func runCompletion(args []string, stdout, stderr io.Writer) int {
	asJSON := wantsJSON(args)
	args, _ = takeJSONFlag(args)
	if len(args) == 0 && !asJSON && stdoutIsTerminal(stdout) {
		shell := strings.TrimSuffix(filepath.Base(os.Getenv("SHELL")), ".exe")
		if completionStart[shell] == "" {
			shell = "bash"
			if runtime.GOOS == "windows" {
				shell = "powershell"
			}
		}
		fmt.Fprintf(stdout, "To complete pluxy's commands, accounts and models with Tab in %s, run this once, then open a new terminal:\n\n  %s\n\nFor another shell: pluxy completion <%s>\n", shell, completionStart[shell], strings.Join(shells, "|"))
		return exitOK
	}
	if len(args) != 1 || !slices.Contains(shells, args[0]) {
		printError(stderr, asJSON, usageError{"usage: pluxy completion <" + strings.Join(shells, "|") + ">"})
		return exitUsage
	}
	fmt.Fprint(stdout, completionScripts[args[0]])
	return exitOK
}

type candidate struct{ word, note string }

func runComplete(args []string, stdout io.Writer, getenv func(string) string) int {
	notes := len(args) > 1 && args[0] == "--notes"
	if notes {
		args = args[1:]
	}
	line := ""
	if len(args) > 0 {
		line = args[0]
	}
	for _, c := range completeLine(line, func(prior []string, kind string) []candidate { return liveCandidates(prior, kind, getenv) }) {
		word := escapeTableCell(c.word)
		if notes && c.note != "" {
			word += "\t" + escapeTableCell(c.note)
		}
		fmt.Fprintln(stdout, word)
	}
	return exitOK
}

type readCandidates func(prior []string, kind string) []candidate

func completeLine(line string, read readCandidates) []candidate {
	words := strings.Fields(line)
	if len(words) > 0 {
		words = words[1:]
	}
	cur := ""
	if len(words) > 0 && !strings.HasSuffix(line, " ") {
		cur, words = words[len(words)-1], words[:len(words)-1]
	}
	flag, value, joined := strings.Cut(cur, "=")
	if joined = joined && strings.HasPrefix(flag, "-"); joined {
		words, cur = append(slices.Clone(words), flag), value
	}
	out := completionCandidates(words, cur, read)
	out = slices.DeleteFunc(out, func(c candidate) bool { return !strings.HasPrefix(c.word, cur) })
	slices.SortStableFunc(out, func(a, b candidate) int { return strings.Compare(a.word, b.word) })
	out = slices.CompactFunc(out, func(a, b candidate) bool { return a.word == b.word })
	if joined {
		for i := range out {
			out[i].word = flag + "=" + out[i].word
		}
	}
	return out
}

func plainCandidates(words ...string) []candidate {
	var out []candidate
	for _, w := range words {
		out = append(out, candidate{word: w})
	}
	return out
}

func completionCandidates(prior []string, cur string, read readCandidates) []candidate {
	wantFlag := strings.HasPrefix(cur, "-")
	args, asJSON := takeJSONFlag(prior)
	if len(args) > 0 && (args[0] == "help" || isHelpFlag(prior[0])) {
		if !wantFlag {
			return commandCandidates(args[1:])
		}
		if asJSON || slices.Contains(args, "--") {
			return nil
		}
		return plainCandidates("--json")
	}
	if wantFlag {
		return flagCandidates(prior)
	}
	if len(prior) == 1 && prior[0] == "completion" {
		return plainCandidates(shells...)
	}
	out := commandCandidates(prior)
	if len(prior) == 0 {
		return append(out, candidate{"help", "explain a command"})
	}
	kind, cmd := wantedKind(prior)
	if kind == "" && len(out) > 0 {
		return out
	}
	switch {
	case kind == "file":
		return append(out, fileCandidates(cur)...)
	case strings.Contains(kind, "|"):
		for _, w := range strings.Split(kind, "|") {
			if w != "ids" {
				out = append(out, candidate{word: w})
			}
		}
	case kind != "" && read != nil:
		for _, c := range read(prior, kind) {
			if cmd != nil && (cmd.words == "on" && !strings.HasSuffix(c.note, ", off") || cmd.words == "off" && strings.HasSuffix(c.note, ", off")) {
				continue
			}
			if !slices.Contains(prior, c.word) {
				out = append(out, c)
			}
		}
	}
	return out
}

var flagKinds = map[string]string{"account": "account", "provider": "package", "client-key": "key", "key-id": "key", "device": "device", "model": "model", "config": "file"}

func wantedKind(prior []string) (string, *command) {
	cmd, rest := find(prior)
	if cmd == nil {
		return "", nil
	}
	fs, _, _, _, _, _ := flagSetFor(cmd, new(opts))
	given := 0
	for i := 0; i < len(rest); i++ {
		name, _, joined := strings.Cut(strings.TrimLeft(rest[i], "-"), "=")
		if !strings.HasPrefix(rest[i], "-") {
			given++
			continue
		}
		f := fs.Lookup(name)
		if f == nil || joined {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i == len(rest)-1 {
			return flagKinds[name], cmd
		}
		i++
	}
	if kind := kindOfArg(cmd, given); kind != "" {
		return kind, cmd
	}
	if given >= len(cmd.args) {
		if !cmd.more || len(cmd.args) == 0 {
			return "", cmd
		}
		given = len(cmd.args) - 1
	}
	switch arg := cmd.args[given]; {
	case arg == "file" || arg == "folder" || arg == "backup" || arg == "source":
		return "file", cmd
	case arg == "request", strings.Contains(arg, "|"):
		return arg, cmd
	case strings.HasPrefix(cmd.words, "settings ") && arg != "group":
		return "setting", cmd
	}
	return "", cmd
}

func fileCandidates(cur string) []candidate {
	dir, start := filepath.Split(cur)
	entries, err := os.ReadDir(cmp.Or(dir, "."))
	if err != nil {
		return nil
	}
	var out []candidate
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(start, ".") {
			continue
		}
		name := dir + e.Name()
		if e.IsDir() {
			name += "/"
		}
		out = append(out, candidate{word: name})
	}
	return out
}

const completeWait = 900 * time.Millisecond

func liveCandidates(prior []string, kind string, getenv func(string) string) []candidate {
	w := where{getenv: getenv, useApp: true}
	for i, word := range prior {
		name, value, joined := strings.Cut(strings.TrimLeft(word, "-"), "=")
		if !strings.HasPrefix(word, "-") || !joined && i+1 == len(prior) {
			continue
		}
		if !joined {
			value = prior[i+1]
		}
		if rest, ok := strings.CutPrefix(value, "~/"); ok {
			value = filepath.Join(getenv("HOME"), rest)
		}
		switch name {
		case "config":
			w.configFlag = value
		case "url":
			w.urlFlag, w.urlSet = value, true
		case "key":
			w.keyFlag, w.keySet = value, true
		}
	}
	t, err := findCore(w)
	if err == nil {
		err = t.missingKey()
	}
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), completeWait)
	defer cancel()
	x := &invocation{ctx: ctx, client: &management.Client{URL: t.url, Key: t.key, HTTP: t.http}, target: t, getenv: getenv}
	switch kind {
	case "setting":
		return x.settingCandidates(slices.Contains(prior, "set"))
	case "request":
		return append(x.requestCandidates(), x.thingCandidates("model")...)
	}
	return x.thingCandidates(kind)
}

func (x *invocation) thingCandidates(kind string) []candidate {
	t, ok := things[kind]
	if !ok {
		return nil
	}
	all, err := t.read(x)
	if err != nil {
		return nil
	}
	var out []candidate
	for _, n := range all {
		c := candidate{word: handle(all, n.id), note: n.detail}
		if c.note == "" && n.name != c.word {
			c.note = n.name
		}
		if n.off {
			c.note += ", off"
		}
		out = append(out, c)
	}
	return out
}

func (x *invocation) settingCandidates(set bool) []candidate {
	var schema management.SettingsSchema
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/settings/schema", nil, nil, &schema); err != nil {
		return nil
	}
	var out []candidate
	for _, s := range schema.Settings {
		values := s.Values
		if s.Type == "boolean" || s.Type == "bool" {
			values = []string{"true", "false"}
		}
		switch {
		case strings.Contains(s.Name, "<"):
		case !set:
			out = append(out, candidate{s.Name, brief(s.About)})
		case len(values) == 0:
			out = append(out, candidate{s.Name + "=", brief(s.About)})
		}
		if set {
			for _, v := range values {
				out = append(out, candidate{s.Name + "=" + v, brief(s.About)})
			}
		}
	}
	return out
}

func (x *invocation) requestCandidates() []candidate {
	var r management.UsageEventsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/usage/events", url.Values{"before": {"0"}, "limit": {"15"}}, nil, &r); err != nil {
		return nil
	}
	now := time.Now()
	var out []candidate
	for _, e := range r.Events {
		ended := "answered"
		if e.Failed {
			ended = lowerFirst(failureWords(e))
		}
		out = append(out, candidate{strconv.FormatUint(e.Seq, 10), clock(e.Timestamp, now) + "  " + e.Model + "  " + ended})
	}
	return out
}

func commandCandidates(prior []string) []candidate {
	var out []candidate
	if len(prior) == 0 {
		out = append(out, candidate{"serve", "run pluxy in this terminal"}, candidate{"init", "write a first config"}, candidate{"version", "print the version"},
			candidate{"completion", "print a completion script for a shell"}, candidate{"mcp", "serve pluxy's tools to an agent"})
		for _, g := range everydayHelp {
			for _, r := range g.rows {
				if w := strings.Fields(r.command); len(w) > 1 && find1(w[1:]) != nil {
					note := r.does
					if len(w) > 2 && !strings.HasPrefix(w[2], "<") {
						note = ""
					}
					out = append(out, candidate{w[1], note})
				}
			}
		}
	}
	if len(prior) > 0 && groupNames[prior[0]] != "" {
		prior = append([]string{groupNames[prior[0]]}, prior[1:]...)
	}
	for i := range commands {
		names := commandNames(&commands[i])
		if len(prior) == 0 {
			names = names[:1]
		}
		for _, name := range names {
			w := strings.Fields(name)
			if len(w) > len(prior) && slices.Equal(w[:len(prior)], prior) {
				c := candidate{word: w[len(prior)]}
				if len(w) == len(prior)+1 {
					c.note = brief(commands[i].summary)
				}
				out = append(out, c)
			}
		}
	}
	return out
}

func find1(words []string) *command {
	cmd, _ := find(words)
	return cmd
}

func flagCandidates(prior []string) []candidate {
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
	var out []candidate
	fs.VisitAll(func(f *flag.Flag) {
		if len(f.Name) > 1 {
			_, usage := flag.UnquoteUsage(f)
			out = append(out, candidate{"--" + f.Name, brief(usage)})
		}
	})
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
