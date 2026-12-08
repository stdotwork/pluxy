//go:build unix

package host

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const rawPartsKey = "sk-rawpart-0123456789abcdef"

func rawPartsScript(model string, rawParts bool) (events []llm.Event, cut bool) {
	start := llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: fmt.Sprintf("raw_parts=%v", rawParts), Model: "m"}}
	finish := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
	part := func(text string) llm.Event { return llm.Event{Type: llm.EventRawPart, Delta: text} }
	switch model {
	case "join":
		return []llm.Event{start, part(`{"t":"x ` + rawPartsKey[:9]), part(rawPartsKey[9:] + ` y"}`), finish}, false
	case "early":
		return []llm.Event{part(`{"a":`), part(`1}`), start, finish}, false
	case "own-raw":
		own := finish
		own.Raw = []byte(`{"b":2}`)
		return []llm.Event{start, part(`{"a":1}`), own}, false
	case "invalid":
		return []llm.Event{start, part(`{"a":`), finish}, false
	case "cut":
		return []llm.Event{start, part(`{"a":1}`)}, true
	case "over":
		evs := []llm.Event{start, part(`"`)}
		fill := strings.Repeat("a", protocol.MaxPiece)
		for range llm.MaxNonStreamedReplyBytes/protocol.MaxPiece + 1 {
			evs = append(evs, part(fill))
		}
		return append(evs, part(`"`), finish), false
	}
	return []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal, Message: "unknown model"}}}, false
}

func rawPartsFake(minor int) {
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	exitWhenStdinCloses()
	play := func(conn net.Conn, f protocol.Call) bool {
		events, cut := rawPartsScript(f.Request.Model, f.RawParts)
		for _, ev := range events {
			if protocol.WriteFrame(conn, protocol.Reply{Event: ev}) != nil {
				return false
			}
		}
		return !cut
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			os.Exit(0)
		}
		go func() {
			defer conn.Close()
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult},
					Info: &protocol.Info{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor,
						Operations: []string{protocol.OpGenerate, protocol.OpSession}}})
			case protocol.OpGenerate:
				if play(conn, call) {
					_, _ = io.Copy(io.Discard, conn)
				}
			case protocol.OpSession:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeSessionReady}})
				for {
					var turn protocol.Call
					if protocol.ReadFrame(conn, &turn) != nil || !play(conn, turn) {
						return
					}
				}
			}
		}()
	}
}

type rawPartsReply func(t *testing.T, model string) []llm.Event

func rawPartsPaths(t *testing.T, minor int) map[string]rawPartsReply {
	ext, err := Start(filepath.Join(fakePackage(t, fmt.Sprintf("raw-parts-%d", minor)), ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	account := protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: rawPartsKey}}
	all := func(next func() llm.Event) []llm.Event {
		var evs []llm.Event
		for {
			ev := next()
			evs = append(evs, ev)
			if ev.Terminal() {
				return evs
			}
		}
	}
	return map[string]rawPartsReply{
		"generate": func(t *testing.T, model string) []llm.Event {
			s := ext.Generate(context.Background(), account, llm.Request{Model: model})
			defer s.Close()
			return all(s.Next)
		},
		"session": func(t *testing.T, model string) []llm.Event {
			sess, lerr := ext.OpenSession(context.Background(), account, protocol.SessionInfo{Format: protocol.SessionOpenAIResponses})
			if lerr != nil {
				t.Fatal(lerr)
			}
			defer sess.Close()
			turn := sess.Turn(context.Background(), account, llm.Request{Model: model})
			defer turn.Close()
			return all(turn.Next)
		},
	}
}

func TestCoreJoinsRawPartsIntoTheNextEvent(t *testing.T) {
	for path, reply := range rawPartsPaths(t, protocol.RawPartsMinor) {
		t.Run(path, func(t *testing.T) {
			evs := reply(t, "join")
			if len(evs) != 2 || evs[0].Response == nil || evs[0].Response.ID != "raw_parts=true" || evs[1].Type != llm.EventFinish {
				t.Fatalf("events %+v, want response.start on a call with raw_parts, then finish", evs)
			}
			if got, want := string(evs[1].Raw), `{"t":"x `+protocol.Redacted+` y"}`; got != want {
				t.Errorf("finish raw %s, want %s: the parts joined, with the secret cut between them removed", got, want)
			}
			evs = reply(t, "early")
			if evs[0].Type != llm.EventResponseStart || string(evs[0].Raw) != `{"a":1}` {
				t.Errorf("first event %+v, want response.start with the raw of the parts before it", evs[0])
			}
		})
	}
}

func TestCoreEndsACallWithBrokenRawParts(t *testing.T) {
	for path, reply := range rawPartsPaths(t, protocol.RawPartsMinor) {
		for _, c := range []struct{ model, code, says string }{
			{"own-raw", llm.CodeExtensionProtocol, "a raw of its own"},
			{"invalid", llm.CodeExtensionProtocol, "not valid JSON"},
			{"cut", llm.CodeExtensionProtocol, "no event to take them"},
			{"over", llm.CodeUpstream, fmt.Sprintf("passed %d MiB", llm.MaxNonStreamedReplyBytes>>20)},
		} {
			t.Run(path+"/"+c.model, func(t *testing.T) {
				last := reply(t, c.model)
				ev := last[len(last)-1]
				if ev.Type != llm.EventError || ev.Error.Code != c.code || !strings.Contains(ev.Error.Message, c.says) {
					t.Errorf("ended with %+v, want code %s saying %q", ev.Error, c.code, c.says)
				}
			})
		}
	}
}

func TestNoRawPartsBelowTheirMinor(t *testing.T) {
	for path, reply := range rawPartsPaths(t, protocol.RawPartsMinor-1) {
		t.Run(path, func(t *testing.T) {
			evs := reply(t, "join")
			if evs[0].Response == nil || evs[0].Response.ID != "raw_parts=false" {
				t.Errorf("first event %+v, want response.start on a call without raw_parts", evs[0])
			}
			last := evs[len(evs)-1]
			if last.Type != llm.EventError || last.Error.Code != llm.CodeExtensionProtocol || !strings.Contains(last.Error.Message, "without raw_parts") {
				t.Errorf("ended with %+v, want extension_protocol for a raw.part on a call without raw_parts", last.Error)
			}
		})
	}
}
