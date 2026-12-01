package sdk

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func commandExt(cmds map[string]CommandHandler) Extension {
	return Extension{ID: "test/sdk", Version: "0.0.0", Commands: cmds}
}

func startCommand(t *testing.T, ext Extension, run protocol.CommandRun) net.Conn {
	t.Helper()
	socket, _, _ := startServe(t, ext)
	conn := dial(t, socket)
	t.Cleanup(func() { conn.Close() })
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpCommand, Command: &run}); err != nil {
		t.Fatal(err)
	}
	return conn
}

type commandResult struct {
	out, err string
	code     int
	exit     bool
	failure  *llm.Error
}

func readCommand(t *testing.T, conn net.Conn) commandResult {
	t.Helper()
	var res commandResult
	for {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var f protocol.CommandFrame
		if err := protocol.ReadFrame(conn, &f); err != nil {
			t.Fatalf("reading a command frame: %v (so far %+v)", err, res)
		}
		switch f.Type {
		case protocol.TypeCommandOut:
			res.out += f.Text
		case protocol.TypeCommandErr:
			res.err += f.Text
		case protocol.TypeCommandExit:
			res.code, res.exit = f.Code, true
			return res
		case llm.EventError:
			res.failure = f.Error
			return res
		default:
			t.Fatalf("unexpected frame %+v", f)
		}
	}
}

func TestCommandRunsAndExitsZero(t *testing.T) {
	conn := startCommand(t, commandExt(map[string]CommandHandler{"hello": func(ctx context.Context, cmd *Command) error {
		_, _ = io.WriteString(cmd.Stdout, "hello "+strings.Join(cmd.Args, ",")+"\n")
		_, _ = io.WriteString(cmd.Stderr, "tty=")
		if cmd.TTY {
			_, _ = io.WriteString(cmd.Stderr, "yes")
		}
		return nil
	}}), protocol.CommandRun{Name: "hello", Args: []string{"a", "--json"}, TTY: true})
	res := readCommand(t, conn)
	if !res.exit || res.code != 0 || res.out != "hello a,--json\n" || res.err != "tty=yes" {
		t.Errorf("result %+v", res)
	}
}

func TestCommandExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code int
		msg  string
	}{
		{"nil", nil, 0, ""},
		{"exit 7", Exit(7), 7, ""},
		{"wrapped exit", errors.Join(errors.New("x"), Exit(3)), 3, ""},
		{"exit 255", Exit(255), 255, ""},
		{"exit 256", Exit(256), 1, ""},
		{"exit -1", Exit(-1), 1, ""},
		{"plain error", errors.New("it broke"), 1, "boom: it broke\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := startCommand(t, commandExt(map[string]CommandHandler{"boom": func(context.Context, *Command) error { return tc.err }}), protocol.CommandRun{Name: "boom"})
			res := readCommand(t, conn)
			if !res.exit || res.code != tc.code || res.err != tc.msg || res.out != "" {
				t.Errorf("result %+v, want exit %d with stderr %q", res, tc.code, tc.msg)
			}
		})
	}
}

func TestCommandPanicExitsOne(t *testing.T) {
	conn := startCommand(t, commandExt(map[string]CommandHandler{"boom": func(_ context.Context, cmd *Command) error {
		_, _ = io.WriteString(cmd.Stdout, "before\n")
		panic("kaboom")
	}}), protocol.CommandRun{Name: "boom"})
	res := readCommand(t, conn)
	if !res.exit || res.code != 1 || res.out != "before\n" || res.err != "boom: panic: kaboom\n" {
		t.Errorf("result %+v", res)
	}
}

func TestUnknownCommandIsAnErrorFrame(t *testing.T) {
	conn := startCommand(t, commandExt(map[string]CommandHandler{"a": func(context.Context, *Command) error { return nil }}), protocol.CommandRun{Name: "b"})
	res := readCommand(t, conn)
	if res.exit || res.failure == nil || res.failure.Code != llm.CodeUnsupported || !strings.Contains(res.failure.Message, `"b"`) {
		t.Errorf("result %+v, want an unsupported error naming b", res)
	}
}

func TestCommandWithoutRunIsAnErrorFrame(t *testing.T) {
	socket, _, _ := startServe(t, commandExt(map[string]CommandHandler{"a": func(context.Context, *Command) error { return nil }}))
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpCommand}); err != nil {
		t.Fatal(err)
	}
	if res := readCommand(t, conn); res.failure == nil || res.failure.Code != llm.CodeUnsupported {
		t.Errorf("result %+v, want an unsupported error", res)
	}
}

func TestClosingTheConnectionCancelsTheCommand(t *testing.T) {
	started, ended := make(chan struct{}), make(chan error, 1)
	conn := startCommand(t, commandExt(map[string]CommandHandler{"wait": func(ctx context.Context, cmd *Command) error {
		close(started)
		<-ctx.Done()
		_, werr := io.WriteString(cmd.Stdout, "late")
		ended <- werr
		return ctx.Err()
	}}), protocol.CommandRun{Name: "wait"})
	<-started
	conn.Close()
	select {
	case werr := <-ended:
		if werr == nil {
			t.Error("a write after the connection closed succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the handler's context did not end when the connection closed")
	}
}

func TestCommandOutputIsSplitIntoFramesAndKeepsRunes(t *testing.T) {
	big := strings.Repeat("é", protocol.MaxCommandText)
	conn := startCommand(t, commandExt(map[string]CommandHandler{"big": func(_ context.Context, cmd *Command) error {
		_, err := io.WriteString(cmd.Stdout, big)
		return err
	}}), protocol.CommandRun{Name: "big"})
	var got strings.Builder
	frames := 0
	for {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var f protocol.CommandFrame
		if err := protocol.ReadFrame(conn, &f); err != nil {
			t.Fatal(err)
		}
		if f.Type == protocol.TypeCommandExit {
			break
		}
		if len(f.Text) > protocol.MaxCommandText {
			t.Fatalf("a frame carries %d bytes, more than %d", len(f.Text), protocol.MaxCommandText)
		}
		frames++
		got.WriteString(f.Text)
	}
	if got.String() != big || frames < 2 {
		t.Errorf("got %d bytes in %d frames, want %d bytes in several", got.Len(), frames, len(big))
	}
}

func TestACharacterSplitAcrossWritesStaysWhole(t *testing.T) {
	conn := startCommand(t, commandExt(map[string]CommandHandler{"split": func(_ context.Context, cmd *Command) error {
		b := []byte("a€b")
		for i := range b {
			if _, err := cmd.Stdout.Write(b[i : i+1]); err != nil {
				return err
			}
		}
		_, _ = cmd.Stderr.Write([]byte("x\xe2\x82"))
		return nil
	}}), protocol.CommandRun{Name: "split"})
	res := readCommand(t, conn)
	if res.out != "a€b" {
		t.Errorf("stdout %q, want a€b", res.out)
	}
	if !strings.HasPrefix(res.err, "x") {
		t.Errorf("stderr %q, want the broken tail flushed at the end", res.err)
	}
}

func TestCommandWritesFromSeveralGoroutinesAreWhole(t *testing.T) {
	const workers, lines = 8, 50
	conn := startCommand(t, commandExt(map[string]CommandHandler{"par": func(_ context.Context, cmd *Command) error {
		var wg sync.WaitGroup
		for w := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range lines {
					_, _ = io.WriteString(cmd.Stdout, strings.Repeat(string(rune('a'+w)), 100)+"\n")
				}
			}()
		}
		wg.Wait()
		return nil
	}}), protocol.CommandRun{Name: "par"})
	res := readCommand(t, conn)
	got := strings.Split(strings.TrimSuffix(res.out, "\n"), "\n")
	if len(got) != workers*lines {
		t.Fatalf("got %d lines, want %d", len(got), workers*lines)
	}
	for _, l := range got {
		if len(l) != 100 || strings.Trim(l, l[:1]) != "" {
			t.Fatalf("a line was cut or mixed: %q", l)
		}
	}
}

func TestCommandsAreDescribed(t *testing.T) {
	h := func(context.Context, *Command) error { return nil }
	for _, tc := range []struct {
		name  string
		cmds  map[string]CommandHandler
		names []string
	}{
		{"none", nil, nil},
		{"empty", map[string]CommandHandler{}, nil},
		{"two", map[string]CommandHandler{"b": h, "a": h}, []string{"a", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket, _, _ := startServe(t, commandExt(tc.cmds))
			conn := dial(t, socket)
			defer conn.Close()
			if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "d-1", Op: protocol.OpDescribe}); err != nil {
				t.Fatal(err)
			}
			var reply protocol.Reply
			if err := protocol.ReadFrame(conn, &reply); err != nil {
				t.Fatal(err)
			}
			info := reply.Info
			if info.ProtocolMinor < protocol.CommandMinor || slices.Contains(info.Operations, protocol.OpCommand) != (len(tc.names) > 0) || !slices.Equal(info.Commands, tc.names) {
				t.Errorf("describe %+v, want commands %v", info, tc.names)
			}
		})
	}
}

func TestCommandIsUnknownWithoutCommands(t *testing.T) {
	socket, _, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0"})
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpCommand, Command: &protocol.CommandRun{Name: "a"}}); err != nil {
		t.Fatal(err)
	}
	if res := readCommand(t, conn); res.failure == nil || res.failure.Code != llm.CodeUnsupported {
		t.Errorf("result %+v, want an unsupported error", res)
	}
}
