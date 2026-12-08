package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

// Command is one run of a command the package's manifest declares in contributes.commands
// (protocol minor version 46), as core sends it.
type Command struct {
	// Name is the command's name in the manifest; it is the key of Extension.Commands that got
	// the run.
	Name string
	// Args are the words that followed the command's name, unchanged: flags such as --json and
	// --help are the command's own to read.
	Args []string
	// TTY is true when the output reaches a person's terminal, which may show colour and
	// progress. It is false for a run with --json, and for any run whose output goes to a file
	// or a pipe.
	TTY bool
	// Stdout and Stderr carry the run's output to the person or program that ran it, as it is
	// written. They are safe to write from several goroutines, and fail once the run has ended.
	// There is no input: a command never waits for an answer, so take what it needs from Args.
	Stdout, Stderr io.Writer
}

// CommandHandler runs one command. ctx ends when core closes the connection, which it does when
// the person cancels the run or the run passes the command's timeout_seconds, and when the SDK
// shuts down. A nil error ends the run with exit code 0; Exit(code) ends it with that code and no
// message; any other error is written to Stderr as "<name>: <error>" and ends it with exit code
// 1. A panic is written to Stderr and ends the run with exit code 1.
//
// Runs go on concurrently, each in a goroutine of its own.
type CommandHandler func(ctx context.Context, cmd *Command) error

// ExitError ends a command with Code, as Exit returns it.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit code %d", e.Code) }

// Exit returns the error that ends a command with code and no message. A code outside 0 to 255
// ends it with 1.
func Exit(code int) error { return &ExitError{Code: code} }

func (ext Extension) commandNames() []string {
	if len(ext.Commands) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(ext.Commands))
}

func (s *server) command(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	run := &commandRun{conn: conn, carry: map[string][]byte{}}
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		run.coreLeft()
		cancel()
	}()
	var h CommandHandler
	if call.Command != nil {
		h = s.ext.Commands[call.Command.Name]
	}
	if h == nil {
		name := ""
		if call.Command != nil {
			name = call.Command.Name
		}
		_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{
			Code: llm.CodeUnsupported, Message: fmt.Sprintf("this extension runs no command %q", name), Scope: llm.ScopeRequest,
		}}})
		return
	}
	cmd := &Command{Name: call.Command.Name, Args: call.Command.Args, TTY: call.Command.TTY,
		Stdout: &commandStream{run: run, frame: protocol.TypeCommandOut}, Stderr: &commandStream{run: run, frame: protocol.TypeCommandErr}}
	code := runCommand(ctx, h, cmd)
	run.finish(code)
}

func runCommand(ctx context.Context, h CommandHandler, cmd *Command) (code int) {
	defer func() {
		if r := recover(); r != nil {
			_, _ = fmt.Fprintf(cmd.Stderr, "%s: panic: %v\n", cmd.Name, r)
			code = 1
		}
	}()
	err := h(ctx, cmd)
	var exit *ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		if exit.Code < 0 || exit.Code > protocol.MaxCommandExit {
			return 1
		}
		return exit.Code
	}
	_, _ = fmt.Fprintf(cmd.Stderr, "%s: %v\n", cmd.Name, err)
	return 1
}

type commandRun struct {
	conn   net.Conn
	mu     sync.Mutex
	ended  bool
	failed bool
	carry  map[string][]byte
}

var errCommandEnded = errors.New("the command run has ended")

func (r *commandRun) coreLeft() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failed = true
}

func (r *commandRun) send(frame protocol.CommandFrame) error {
	if r.ended || r.failed {
		return errCommandEnded
	}
	if err := protocol.WriteFrame(r.conn, frame); err != nil {
		r.failed = true
		return err
	}
	return nil
}

func (r *commandRun) write(kind string, p []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended || r.failed {
		return errCommandEnded
	}
	data := append(r.carry[kind], p...)
	r.carry[kind] = nil
	if tail := incompleteRune(data); tail > 0 {
		r.carry[kind] = slices.Clone(data[len(data)-tail:])
		data = data[:len(data)-tail]
	}
	return r.sendText(kind, data)
}

func (r *commandRun) sendText(kind string, data []byte) error {
	for len(data) > 0 {
		n := min(len(data), protocol.MaxCommandText)
		for n < len(data) && n > 0 && !utf8.RuneStart(data[n]) {
			n--
		}
		if n == 0 {
			n = min(len(data), protocol.MaxCommandText)
		}
		if err := r.send(protocol.CommandFrame{Type: kind, Text: string(data[:n])}); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func incompleteRune(b []byte) int {
	for i := 1; i <= min(len(b), utf8.UTFMax-1); i++ {
		if c := b[len(b)-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-i:]) {
				return i
			}
			return 0
		}
	}
	return 0
}

func (r *commandRun) finish(code int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, kind := range []string{protocol.TypeCommandOut, protocol.TypeCommandErr} {
		if rest := r.carry[kind]; len(rest) > 0 {
			r.carry[kind] = nil
			_ = r.sendText(kind, rest)
		}
	}
	_ = r.send(protocol.CommandFrame{Type: protocol.TypeCommandExit, Code: code})
	r.ended = true
}

type commandStream struct {
	run   *commandRun
	frame string
}

func (w *commandStream) Write(p []byte) (int, error) {
	if err := w.run.write(w.frame, p); err != nil {
		return 0, err
	}
	return len(p), nil
}
