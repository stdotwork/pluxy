package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
)

func (x *invocation) put(s screen, l line) {
	fmt.Fprintln(x.stdout, strings.TrimRight(s.render(l), " "))
}

func (x *invocation) printf(format string, a ...any) {
	io.WriteString(x.stdout, wrapProse(fmt.Sprintf(format, a...), x.screen().width))
}

func (x *invocation) eprintf(format string, a ...any) {
	width := 0
	if !x.json {
		width = screenOf(x.stderr, os.Getenv).width
	}
	io.WriteString(x.stderr, wrapProse(fmt.Sprintf(format, a...), width))
}

func wrapProse(s string, width int) string {
	if width < 1 {
		return s
	}
	lines := strings.SplitAfter(s, "\n")
	for i, l := range lines {
		if bare, ended := strings.CutSuffix(l, "\n"); textWidth(bare) > width && !strings.ContainsRune(l, '\x1b') {
			lines[i] = wrapRow(bare, width)
			if ended {
				lines[i] += "\n"
			}
		}
	}
	return strings.Join(lines, "")
}

func wrapRow(row string, width int) string {
	if textWidth(row) <= width {
		return row
	}
	text, command := row, ""
	if at := strings.LastIndex(row, ": pluxy "); at >= 0 && !strings.Contains(row[at+2:], ". ") {
		text, command = row[:at+1], row[at+2:]
	}
	hang := hangingIndent(text)
	if hang > width/2 {
		hang = len(text) - len(strings.TrimLeft(text, " ")) + 2
	}
	var out strings.Builder
	at := 0
	put := func(word string) {
		bare := strings.TrimLeft(word, " ")
		if at > hang && at+textWidth(word) > width {
			out.WriteString("\n" + strings.Repeat(" ", hang))
			at, word = hang, bare
		}
		out.WriteString(word)
		at += textWidth(word)
	}
	for _, word := range spacedWords(text) {
		put(word)
	}
	if command != "" {
		put(" " + command)
	}
	return out.String()
}

var listItem = regexp.MustCompile(`^ *\d+\. +(\[.\] )?`)

func hangingIndent(row string) int {
	if item := listItem.FindString(row); item != "" {
		return len(item)
	}
	body := strings.TrimLeft(row, " ")
	indent := len(row) - len(body)
	if indent == 0 {
		return 0
	}
	if gap := strings.Index(body, "  "); gap > 0 {
		rest := strings.TrimLeft(body[gap:], " ")
		return textWidth(row[:len(row)-len(rest)])
	}
	return indent
}

func spacedWords(s string) []string {
	var out []string
	start := 0
	for i := 1; i < len(s); i++ {
		if s[i] == ' ' && s[i-1] != ' ' {
			out, start = append(out, s[start:i]), i
		}
	}
	return append(out, s[start:])
}

type everyday struct {
	title string
	rows  []commandRow
}

var everydayHelp = []everyday{
	{"Every day", []commandRow{
		{"pluxy", "what is going on now, live; ? there shows its keys"},
		{"pluxy use <account>", "use an account before its provider's others"},
		{"pluxy off <account>", "stop using an account; on brings it back"},
		{"pluxy undo", "take back the newest change"},
		{"pluxy refresh", "read what is left on every account now"},
		{"pluxy open", "open the web panel"},
	}},
	{"Look closer", []commandRow{
		{"pluxy usage", "requests, tokens and cost"},
		{"pluxy requests", "what runs now, and the last requests"},
		{"pluxy why <number>", "what happened to a request, and what to do"},
		{"pluxy accounts", "every account; pluxy account show <account> for one"},
		{"pluxy models", "the models you can ask for"},
		{"pluxy ask <words>", "send one message through pluxy and see the answer"},
		{"pluxy route <model>", "which account a request would go to, and why"},
	}},
	{"Set up", []commandRow{
		{"pluxy setup", "walk through all of it"},
		{"pluxy account add", "sign in to an account, or add an API key"},
		{"pluxy connect <tool>", "make a coding tool use pluxy; pluxy tools lists them"},
		{"pluxy key add", "make a key for an app"},
		{"pluxy devices", "your other computers"},
	}},
	{"Run it", []commandRow{
		{"pluxy start", "start it in the background; stop and restart too"},
		{"pluxy update", "get the newest version"},
		{"pluxy doctor", "find what is wrong and fix it"},
		{"pluxy logs", "what pluxy did; -f follows, --problems shows only errors"},
	}},
}

func everydayLines(width int) []line {
	wide := 0
	for _, g := range everydayHelp {
		for _, r := range g.rows {
			wide = max(wide, textWidth(r.command))
		}
	}
	var out []line
	for _, g := range everydayHelp {
		out = append(out, toned(strong, g.title))
		out = append(append(out, commandRowLines(g.rows, wide, width)...), nil)
	}
	var groups []string
	for _, c := range commands {
		word, _, many := strings.Cut(c.words, " ")
		if many && !slices.Contains(groups, word) {
			groups = append(groups, word)
		}
	}
	slices.Sort(groups)
	out = append(out, toned(strong, "More  ").say(quiet, strings.Join(groups, ", ")).wrap(width)...)
	return append(out, hint("", "pluxy help <command>").say(quiet, " explains one, ").say(accent, "pluxy help all").say(quiet, " lists every command.").wrap(width)...)
}

func brief(summary string) string {
	for _, end := range []string{"; ", ": ", " (", ", as ", ", such as "} {
		if head, _, cut := strings.Cut(summary, end); cut && len(head) > 12 {
			summary = head
		}
	}
	return summary
}

func groupLines(prefix string, width int) []line {
	var rows []commandRow
	wide := 0
	for i := range commands {
		if c := &commands[i]; strings.HasPrefix(c.words+" ", prefix) {
			rows = append(rows, commandRow{"pluxy " + c.words + argsNamed(c, true), brief(c.summary)})
			wide = max(wide, textWidth(rows[len(rows)-1].command))
		}
	}
	out := commandRowLines(rows, min(wide, width*2/5), width)
	return append(append(out, nil), hint("", "pluxy help <command>").say(quiet, " explains one, with examples.").wrap(width)...)
}

func drawnTo(w io.Writer) screen { return screenOf(w, os.Getenv) }

func printLines(w io.Writer, s screen, lines []line) {
	for _, l := range lines {
		fmt.Fprintln(w, strings.TrimRight(s.render(l), " "))
	}
}

type proseWriter struct {
	io.Writer
	width int
}

func (p proseWriter) Write(b []byte) (int, error) {
	_, err := io.WriteString(p.Writer, wrapProse(strings.ReplaceAll(string(b), "    \t", "        "), p.width))
	return len(b), err
}

func prose(w io.Writer) io.Writer {
	if s := drawnTo(w); s.drawn() {
		return proseWriter{w, s.width}
	}
	return w
}

func unknownFlag(err error) (string, bool) {
	_, name, unknown := strings.Cut(err.Error(), "flag provided but not defined: -")
	return name, unknown
}

func flagError(err error) error {
	if name, unknown := unknownFlag(err); unknown {
		return errors.New("there is no flag --" + name)
	}
	return err
}

var commonFlags = []string{"config", "fields", "json", "key", "url", "verbose"}

func ownFlags(w io.Writer, fs *flag.FlagSet) {
	out := prose(w)
	if !drawnTo(w).drawn() || slices.ContainsFunc(commonFlags, func(name string) bool { return fs.Lookup(name) == nil }) {
		fmt.Fprintln(out, "\nflags:")
		printFlagDefaults(out, fs)
		return
	}
	own := flag.NewFlagSet(fs.Name(), flag.ContinueOnError)
	fs.VisitAll(func(f *flag.Flag) {
		if !slices.Contains(commonFlags, f.Name) {
			own.Var(f.Value, f.Name, f.Usage)
			own.Lookup(f.Name).DefValue = f.DefValue
		}
	})
	count := 0
	own.VisitAll(func(*flag.Flag) { count++ })
	if count > 0 {
		fmt.Fprintln(out, "\nflags:")
		printFlagDefaults(out, own)
	}
	fmt.Fprintln(out, "\nYou can also use --url, --key, --config, --verbose and --json [--fields names].")
}

func flagHint(fs *flag.FlagSet, err error) string {
	name, unknown := unknownFlag(err)
	if !unknown {
		return ""
	}
	best, at := "", 3
	fs.VisitAll(func(f *flag.Flag) {
		d := typos(f.Name, name)
		if strings.HasPrefix(f.Name, name) || strings.HasPrefix(name, f.Name) {
			d = 0
		}
		if d < at {
			best, at = f.Name, d
		}
	})
	if best == "" {
		return ""
	}
	return "did you mean --" + best + "? "
}

func nearestIn(prefix, said string) string {
	var all []named
	for i := range commands {
		if word, ok := strings.CutPrefix(commands[i].words, prefix); ok && !strings.Contains(word, " ") {
			all = append(all, named{id: word})
		}
	}
	if near := nearest(all, said); near != "" {
		return "did you mean pluxy " + prefix + near + "? "
	}
	return ""
}
