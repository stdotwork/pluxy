package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func shellWords(line string) ([]string, error) {
	var words []string
	var cur strings.Builder
	in, quote := false, rune(0)
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unclosed quote")
	}
	if in {
		words = append(words, cur.String())
	}
	return words, nil
}

func examplePluxyArgs(line string) ([]string, error) {
	words, err := shellWords(line)
	if err != nil {
		return nil, err
	}
	for i := len(words) - 1; i >= 0; i-- {
		if words[i] == "|" {
			words = words[i+1:]
			break
		}
	}
	if len(words) == 0 || words[0] != "pluxy" {
		return nil, errors.New("does not run pluxy (after the last |)")
	}
	return words[1:], nil
}

func checkExampleArgs(cmd *command, rest []string) error {
	var o opts
	fs, _, _, _, _, _ := flagSetFor(cmd, &o)
	if cmd.words == "usage events" {
		rest = normalizeOptionalFlagValue(rest, "before", "0")
	}
	var pos []string
	for {
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		rest = fs.Args()[1:]
		if len(pos) == cmd.verbatimAfter {
			pos = append(pos, rest...)
			break
		}
	}
	if len(pos) != len(cmd.args) && !(cmd.more && len(pos) > len(cmd.args)) && !(cmd.optional && len(pos) == len(cmd.args)-1) {
		return errors.New("wrong number of arguments: usage is pluxy " + cmd.words + argsUsage(cmd))
	}
	if o.input.bad != nil {
		return o.input.bad
	}
	return nil
}

func TestEveryCommandHasExamplesThatParse(t *testing.T) {
	for i := range commands {
		cmd := &commands[i]
		ex := commandExamples[cmd.words]
		if len(ex) == 0 {
			t.Errorf("pluxy %s has no example in commandExamples (examples.go)", cmd.words)
			continue
		}
		for _, e := range ex {
			if strings.TrimSpace(e.what) == "" {
				t.Errorf("pluxy %s: example %q says nothing about what it does", cmd.words, e.line)
			}
			args, err := examplePluxyArgs(e.line)
			if err != nil {
				t.Errorf("pluxy %s: example %q: %v", cmd.words, e.line, err)
				continue
			}
			found, rest := find(args)
			if found != cmd {
				got := "no command"
				if found != nil {
					got = "pluxy " + found.words
				}
				t.Errorf("pluxy %s: example %q runs %s", cmd.words, e.line, got)
				continue
			}
			if err := checkExampleArgs(cmd, rest); err != nil {
				t.Errorf("pluxy %s: example %q does not parse: %v", cmd.words, e.line, err)
			}
		}
	}
	for words := range commandExamples {
		if words == "init" || words == "serve" || words == "mcp" {
			continue
		}
		if c, rest := find(strings.Fields(words)); c == nil || len(rest) > 0 {
			t.Errorf("commandExamples has %q, which is not a command", words)
		}
	}
}

func TestCommandHelpShowsExamplesBeforeFlags(t *testing.T) {
	var stdout, stderr strings.Builder
	code := runCLIWithInput([]string{"status", "-h"}, strings.NewReader(""), &stdout, &stderr, func(string) string { return "" }, false)
	out, errOut := stdout.String(), stderr.String()
	if code != exitOK || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	ex, flags := strings.Index(out, "\nexamples:\n  pluxy status"), strings.Index(out, "\nflags:\n")
	if ex < 0 || flags < 0 || ex > flags {
		t.Errorf("examples should come before flags:\n%s", out)
	}
}

func TestHelpJSONListsEachCommandWithItsFlagsAndExamples(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runHelp([]string{"--json"}, &out, &errOut, func(string) string { return "" }); code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var got struct{ Commands []helpCommand }
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if want := len(commands) + len(standaloneCommands()); len(got.Commands) != want {
		t.Fatalf("%d commands, want %d", len(got.Commands), want)
	}
	for _, c := range got.Commands {
		if c.Command != "account add" {
			continue
		}
		var input *helpFlag
		for i := range c.Flags {
			if c.Flags[i].Name == "input" {
				input = &c.Flags[i]
			}
		}
		if c.Usage != "pluxy account add <provider>" || input == nil || input.Usage == "" || len(c.Examples) == 0 {
			t.Errorf("account add: %+v", c)
		}
	}

	out.Reset()
	if code := runHelp([]string{"client", "--json"}, &out, &errOut, func(string) string { return "" }); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got.Commands) == 0 {
		t.Fatalf("%v %s", err, out.String())
	}
	for _, c := range got.Commands {
		if !strings.HasPrefix(c.Command, "client ") {
			t.Errorf("help client --json listed %q", c.Command)
		}
	}

	out.Reset()
	errOut.Reset()
	code := runHelp([]string{"--json", "nosuch"}, &out, &errOut, func(string) string { return "" })
	if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), `"code":"invalid_request"`) {
		t.Errorf("exit %d, out %q, err %q", code, out.String(), errOut.String())
	}
}
