package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/commands"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func ServesCommands(info protocol.Info) bool {
	return info.ProtocolMinor >= protocol.CommandMinor && slices.Contains(info.Operations, protocol.OpCommand)
}

func checkCommands(id string, decls []commands.Decl, info protocol.Info) error {
	if !ServesCommands(info) {
		return fmt.Errorf("extension %s declares commands, but its program does not run them: its describe must list %q and report protocol_minor %d or more", id, protocol.OpCommand, protocol.CommandMinor)
	}
	var missing []string
	for _, d := range decls {
		if !slices.Contains(info.Commands, d.Name) {
			missing = append(missing, d.Name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("extension %s declares the commands %s, but its program does not list them in the commands of its describe", id, strings.Join(missing, ", "))
	}
	return nil
}

const commandFrameLimit = 6*protocol.MaxCommandText + 1<<10

type commandOverLimit struct {
	name  string
	limit time.Duration
}

func (o *commandOverLimit) Error() string {
	return fmt.Sprintf("the command %s passed its limit of %s", o.name, o.limit)
}

// CommandEvent is one step of a command run: output text (Type protocol.TypeCommandOut or
// protocol.TypeCommandErr with Text), the exit (protocol.TypeCommandExit with Code), or the error
// that ended the run without an exit (llm.EventError with Error). The exit and the error are
// the last event of a run.
type CommandEvent struct {
	Type  string
	Text  string
	Code  int
	Error *llm.Error
}

// CommandStream is a command run that has started. Next reads its events one at a time; Close
// ends the run, which closes the connection to the program, and is safe to call at any time and
// more than once.
type CommandStream struct {
	ext    *Extension
	name   string
	ctx    context.Context
	cancel context.CancelFunc
	stop   func() bool
	conn   net.Conn
	redact *liveRedactor
	out    *liveBody
	errs   *liveBody

	mu      sync.Mutex
	pending []CommandEvent
	done    bool
	closed  bool
	onClose func()
}

// CheckCommandRun refuses a run whose arguments pass the limits of the protocol.
func CheckCommandRun(run protocol.CommandRun) error {
	total := 0
	if len(run.Args) > protocol.MaxCommandArgs {
		return fmt.Errorf("a command takes at most %d arguments", protocol.MaxCommandArgs)
	}
	for i, a := range run.Args {
		if len(a) > protocol.MaxCommandArg {
			return fmt.Errorf("argument %d is longer than %d bytes", i+1, protocol.MaxCommandArg)
		}
		if !utf8.ValidString(a) {
			return fmt.Errorf("argument %d is not valid UTF-8", i+1)
		}
		total += len(a)
	}
	if total > protocol.MaxCommandArgsBytes {
		return fmt.Errorf("the arguments are longer than %d bytes together", protocol.MaxCommandArgsBytes)
	}
	return nil
}

func (e *Extension) Command(ctx context.Context, run protocol.CommandRun) (*CommandStream, *llm.Error) {
	i := slices.IndexFunc(e.manifest.Contributions().Commands, func(d commands.Decl) bool { return d.Name == run.Name })
	if i < 0 {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("extension %s declares no command %q", e.manifest.ID, run.Name), Scope: llm.ScopeRequest}
	}
	return e.StartCommand(ctx, run, e.manifest.Contributions().Commands[i].Timeout())
}

// StartCommand starts a run of the command run names, ended after limit, whether the manifest
// declares it or not. Command is what core calls; the conformance kit uses this to check that a
// program refuses a name it does not run.
func (e *Extension) StartCommand(ctx context.Context, run protocol.CommandRun, limit time.Duration) (*CommandStream, *llm.Error) {
	if run.Args == nil {
		run.Args = []string{}
	}
	rev := e.held.pkgRev.Load()
	base, _ := e.held.redactor()
	redact := e.live(base, rev)
	over := &commandOverLimit{name: run.Name, limit: limit}
	ctx, cancel := context.WithTimeoutCause(ctx, limit, over)
	conn, lerr := e.dial(ctx)
	if lerr != nil {
		cancel()
		return nil, lerr
	}
	s := &CommandStream{ext: e, name: run.Name, ctx: ctx, cancel: cancel, conn: conn, redact: redact, out: redact.Body(), errs: redact.Body()}
	s.stop = context.AfterFunc(ctx, func() { conn.Close() })
	call := protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: protocol.OpCommand, Command: &run}
	if err := protocol.WriteFrame(conn, call); err != nil {
		lerr := s.readError(err)
		s.Close()
		return nil, lerr
	}
	return s, nil
}

func (g *Managed) Command(ctx context.Context, run protocol.CommandRun) (*CommandStream, *llm.Error) {
	if !ServesCommands(g.Info()) {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("extension %s does not run commands", g.Info().ID), Scope: llm.ScopeRequest}
	}
	if err := CheckCommandRun(run); err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: err.Error(), Scope: llm.ScopeRequest}
	}
	end := g.beginCall()
	ext, e := g.ensure(ctx)
	if e != nil {
		end()
		return nil, e
	}
	s, e := ext.Command(ctx, run)
	if e != nil {
		end()
		return nil, e
	}
	s.whenClosed(end)
	return s, nil
}

func (s *CommandStream) whenClosed(f func()) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		f()
		return
	}
	s.onClose = f
	s.mu.Unlock()
}

// Close ends the run. A run that has not ended is cancelled: the program sees its connection
// close.
func (s *CommandStream) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	onClose := s.onClose
	s.mu.Unlock()
	s.stop()
	s.cancel()
	s.conn.Close()
	if onClose != nil {
		onClose()
	}
}

// Next waits for the next event of the run. It reports false once the run has ended and its last
// event has been returned, or when the run was closed.
func (s *CommandStream) Next() (CommandEvent, bool) {
	for {
		s.mu.Lock()
		if len(s.pending) > 0 {
			ev := s.pending[0]
			s.pending = s.pending[1:]
			s.mu.Unlock()
			return ev, true
		}
		done := s.done || s.closed
		s.mu.Unlock()
		if done {
			return CommandEvent{}, false
		}
		if ev, ok := s.read(); ok {
			return ev, true
		}
	}
}

func (s *CommandStream) read() (CommandEvent, bool) {
	var f protocol.CommandFrame
	if err := protocol.ReadFrameLimit(s.conn, &f, commandFrameLimit); err != nil {
		return s.end(CommandEvent{Type: llm.EventError, Error: s.readError(err)}), true
	}
	switch f.Type {
	case protocol.TypeCommandOut, protocol.TypeCommandErr:
		if len(f.Text) > protocol.MaxCommandText {
			return s.end(s.protocolError("sent %d bytes of output in one frame, more than %d", len(f.Text), protocol.MaxCommandText)), true
		}
		body, kind := s.out, protocol.TypeCommandOut
		if f.Type == protocol.TypeCommandErr {
			body, kind = s.errs, protocol.TypeCommandErr
		}
		if text := body.Write(f.Text); text != "" {
			return CommandEvent{Type: kind, Text: text}, true
		}
		return CommandEvent{}, false
	case protocol.TypeCommandExit:
		if f.Code < 0 || f.Code > protocol.MaxCommandExit {
			return s.end(s.protocolError("ended the command with the exit code %d, which is not 0 to %d", f.Code, protocol.MaxCommandExit)), true
		}
		return s.end(CommandEvent{Type: protocol.TypeCommandExit, Code: f.Code}), true
	case llm.EventError:
		if f.Error == nil {
			return s.end(s.protocolError("sent an error frame without an error")), true
		}
		ev := s.redact.Event(llm.Event{Type: llm.EventError, Error: f.Error})
		return s.end(CommandEvent{Type: llm.EventError, Error: ev.Error}), true
	}
	return s.end(s.protocolError("sent %q during a command run", s.redact.String(f.Type))), true
}

func (s *CommandStream) end(last CommandEvent) CommandEvent {
	var flushed []CommandEvent
	cancelled := last.Error != nil && last.Error.Code == llm.CodeCancelled
	if !cancelled {
		if text := s.out.Flush(); text != "" {
			flushed = append(flushed, CommandEvent{Type: protocol.TypeCommandOut, Text: text})
		}
		if text := s.errs.Flush(); text != "" {
			flushed = append(flushed, CommandEvent{Type: protocol.TypeCommandErr, Text: text})
		}
	}
	s.mu.Lock()
	s.done = true
	s.pending = append(flushed, last)
	s.mu.Unlock()
	s.Close()
	ev, _ := s.Next()
	return ev
}

func (s *CommandStream) protocolError(format string, args ...any) CommandEvent {
	return CommandEvent{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionProtocol,
		Message: s.redact.String(fmt.Sprintf("extension %s ", s.ext.manifest.ID) + fmt.Sprintf(format, args...))}}
}

func (s *CommandStream) readError(err error) *llm.Error {
	var over *commandOverLimit
	switch {
	case errors.As(context.Cause(s.ctx), &over):
		s.ext.out.core(fmt.Sprintf("extension_timeout: the command %s of extension %s did not finish within %s; the run is ended", over.name, s.ext.manifest.ID, over.limit))
		return &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeEndpoint,
			Message: fmt.Sprintf("the command %s did not finish within its limit of %s", over.name, over.limit)}
	case s.ctx.Err() != nil:
		return &llm.Error{Code: llm.CodeCancelled, Message: "the command was cancelled"}
	}
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	if errors.Is(err, protocol.ErrFrameTooLarge) || errors.As(err, &se) || errors.As(err, &te) {
		return s.protocolError("sent a bad frame during a command run: %v", err).Error
	}
	return &llm.Error{Code: llm.CodeExtensionCrashed, Message: fmt.Sprintf("extension %s ended the command run without an exit", s.ext.manifest.ID)}
}
