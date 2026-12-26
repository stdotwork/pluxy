package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type invocation struct {
	ctx         context.Context
	client      *management.Client
	args        []string
	opts        opts
	json        bool
	stdin       io.Reader
	stdout      io.Writer
	stderr      io.Writer
	tty         bool
	restoreEcho func()
	joinedLogin bool
	target      target
	configFlag  string
	getenv      func(string) string
	urlGiven    bool
	notRunning  error
	settingUp   bool
	ownVersion  string
	ask         func(string) (string, error)
	typed       *lineReader

	namedAccounts []management.Account
	calledAs      string
}

func (x *invocation) call(method, path string, q url.Values, in, out any, show func()) error {
	if x.json {
		body, err := x.client.Call(x.ctx, method, path, q, in, nil)
		if err != nil {
			return err
		}
		if out != nil {
			_ = json.Unmarshal(body, out)
		}
		if len(bytes.TrimSpace(body)) == 0 {
			_, err = io.WriteString(x.stdout, "{}\n")
			return err
		}
		_, err = x.stdout.Write(body)
		return err
	}
	if _, err := x.client.Call(x.ctx, method, path, q, in, out); err != nil {
		return err
	}
	if show != nil {
		show()
	}
	return nil
}

func writeEscaped(w io.Writer, b []byte) error {
	ew := &escapeWriter{w: w}
	if _, err := ew.Write(b); err != nil {
		return err
	}
	return ew.flush()
}

func writeEscapedText(w io.Writer, b []byte) error {
	return writeEscaped(w, bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
}

func (x *invocation) cell(s string) string {
	if stdoutIsTerminal(x.stdout) {
		return escapeTableCell(s)
	}
	return s
}

func (x *invocation) errCell(s string) string {
	if stderrIsTerminal(x.stderr) {
		return escapeTableCell(s)
	}
	return s
}

func stderrShows(stderr io.Writer) func(string) string {
	if stderrIsTerminal(stderr) {
		return escapeTableCell
	}
	return func(s string) string { return s }
}

func (x *invocation) table(rows [][]string) {
	if s := x.screen(); s.drawn() {
		x.fittedTable(s, rows)
		return
	}
	terminal := stdoutIsTerminal(x.stdout)
	tw := tabwriter.NewWriter(x.stdout, 0, 0, 2, ' ', 0)
	for _, r := range rows {
		if terminal {
			escaped := make([]string, len(r))
			for i, c := range r {
				escaped[i] = escapeTableCell(c)
			}
			r = escaped
		}
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	tw.Flush()
}

func (x *invocation) printf(format string, a ...any) { fmt.Fprintf(x.stdout, format, a...) }

func (x *invocation) eprintf(format string, a ...any) { fmt.Fprintf(x.stderr, format, a...) }

func (x *invocation) asker() func(string) (string, error) {
	if x.ask == nil {
		x.ask = lineAsker(x)
	}
	return x.ask
}

func (x *invocation) lines() *lineReader {
	if x.typed == nil {
		x.typed = newLineReader(x.stdin, x.terminal(), x.stderr)
	}
	return x.typed
}

func (x *invocation) prompts() bool { return x.tty && !x.json }

func (x *invocation) asks(f protocol.LoginInput) error {
	if x.json && x.tty {
		return usageError{"with --json nothing is asked on a terminal: " + inputHint(f)}
	}
	return nil
}

func (x *invocation) terminal() *os.File {
	if !x.tty {
		return nil
	}
	switch in := x.stdin.(type) {
	case *os.File:
		return in
	case interface{ Terminal() *os.File }:
		return in.Terminal()
	}
	return nil
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
