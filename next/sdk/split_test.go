package sdk

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func bigEventExtension(next <-chan llm.Event) Extension {
	reply := func(out *Stream) error {
		ev := <-next
		if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
			return err
		}
		item := llm.ItemStart{Kind: llm.ItemMessage}
		if ev.Type == llm.EventToolInputDelta {
			item = llm.ItemStart{Kind: llm.ItemToolCall, CallID: "c", Name: "f"}
		}
		i, err := out.StartItem(item)
		if err != nil {
			return err
		}
		ev.Index = i
		if err := out.Send(ev); err != nil {
			return err
		}
		if err := out.EndItem(i); err != nil {
			return err
		}
		return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
	}
	return Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(_ context.Context, _ Call, out *Stream) error { return reply(out) },
		Session: func(context.Context, SessionCall) (Session, error) {
			return testSession{turn: func(_ context.Context, _ Call, out *Stream) error { return reply(out) }}, nil
		}}
}

func generateBig(t *testing.T, socket string, account protocol.Account, rawParts bool) []protocol.Reply {
	t.Helper()
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c", Op: protocol.OpGenerate, Account: &account,
		Request: &llm.Request{Model: "m"}, RawParts: rawParts}); err != nil {
		t.Fatal(err)
	}
	return readTurn(t, conn)
}

func joinAsCore(t *testing.T, replies []protocol.Reply, rawParts bool) (evs []llm.Event, parts int) {
	t.Helper()
	j := protocol.RawJoin{Allowed: rawParts}
	for _, r := range replies {
		ev := r.Event
		part, err := j.Take(&ev)
		if err != nil {
			t.Fatalf("joining as core does: %v", err)
		}
		if part {
			parts++
			continue
		}
		evs = append(evs, ev)
	}
	if j.Waiting() {
		t.Fatal("raw.part events with no event after them")
	}
	return evs, parts
}

func deltaPieces(t *testing.T, evs []llm.Event, typ string) (whole string, withRaw []llm.Event, pieces int) {
	t.Helper()
	var b strings.Builder
	for _, ev := range evs {
		if ev.Type != typ {
			continue
		}
		pieces++
		if len(ev.Delta) > protocol.MaxPiece || !utf8.ValidString(ev.Delta) {
			t.Errorf("a %s piece of %d bytes, valid UTF-8 %v; want at most %d bytes, cut between characters", typ, len(ev.Delta), utf8.ValidString(ev.Delta), protocol.MaxPiece)
		}
		if len(ev.Raw) > 0 {
			withRaw = append(withRaw, ev)
		}
		b.WriteString(ev.Delta)
	}
	return b.String(), withRaw, pieces
}

func bigJSON(prefix, fill string, size int) []byte {
	b := make([]byte, 0, size+len(fill)+16)
	b = append(b, `{"`+prefix+`":"`...)
	for len(b) < size {
		b = append(b, fill...)
	}
	return append(b, `"}`...)
}

func TestEventsLargerThanAFrameArriveWhole(t *testing.T) {
	testenv.SkipUnderRace(t)
	next := make(chan llm.Event, 1)
	socket, _, _ := startServe(t, bigEventExtension(next))

	t.Run("delta and raw over 64 MiB, with raw_parts", func(t *testing.T) {
		delta := "x" + strings.Repeat("é", 35<<20)
		raw := bigJSON("t", "🙂", 70<<20)
		next <- llm.Event{Type: llm.EventTextDelta, Delta: delta, Raw: raw}
		replies := generateBig(t, socket, protocol.Account{ID: "a"}, true)
		evs, parts := joinAsCore(t, replies, true)
		if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
			t.Fatalf("reply ended with %+v, want finish", last)
		}
		got, withRaw, pieces := deltaPieces(t, evs, llm.EventTextDelta)
		if got != delta {
			t.Errorf("joined delta of %d bytes differs from the %d bytes sent", len(got), len(delta))
		}
		if parts < 2 || pieces < 2 || len(withRaw) != 1 || string(withRaw[0].Raw) != string(raw) {
			t.Errorf("%d raw.part events, %d text pieces, %d pieces with raw; want the whole raw, byte for byte, on one text piece", parts, pieces, len(withRaw))
		}
	})

	t.Run("a later candidate's delta over 64 MiB", func(t *testing.T) {
		delta := strings.Repeat("ü", 35<<20)
		next <- llm.Event{Type: llm.EventCandidate, Candidate: &llm.CandidateEvent{Index: 1, Kind: llm.CandidateTextDelta, Delta: delta}}
		evs, _ := joinAsCore(t, generateBig(t, socket, protocol.Account{ID: "a"}, false), false)
		var got strings.Builder
		pieces := 0
		for _, ev := range evs {
			if ev.Type != llm.EventCandidate {
				continue
			}
			pieces++
			if c := ev.Candidate; c.Index != 1 || c.Kind != llm.CandidateTextDelta || len(c.Delta) > protocol.MaxPiece || !utf8.ValidString(c.Delta) {
				t.Errorf("candidate piece %d: index %d kind %q, %d bytes; want candidate 1's text in pieces of at most %d bytes, cut between characters", pieces, c.Index, c.Kind, len(c.Delta), protocol.MaxPiece)
			}
			got.WriteString(ev.Candidate.Delta)
		}
		if last := evs[len(evs)-1]; last.Type != llm.EventFinish || pieces < 2 || got.String() != delta {
			t.Errorf("reply ended with %q after %d candidate pieces holding %d bytes, want finish after the %d bytes sent", last.Type, pieces, got.Len(), len(delta))
		}
	})

	t.Run("delta and raw of 40 MiB each, without raw_parts", func(t *testing.T) {
		delta := strings.Repeat("a", 40<<20)
		raw := bigJSON("t", "b", 40<<20)
		next <- llm.Event{Type: llm.EventTextDelta, Delta: delta, Raw: raw}
		replies := generateBig(t, socket, protocol.Account{ID: "a"}, false)
		evs, _ := joinAsCore(t, replies, false)
		if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
			t.Fatalf("reply ended with %+v, want finish", last)
		}
		got, withRaw, pieces := deltaPieces(t, evs, llm.EventTextDelta)
		if got != delta || pieces < 2 {
			t.Errorf("joined delta of %d bytes in %d pieces, want the %d bytes sent in several", len(got), pieces, len(delta))
		}
		if len(withRaw) != 1 || withRaw[0].Delta != delta[:protocol.MaxPiece] || string(withRaw[0].Raw) != string(raw) {
			t.Errorf("%d pieces with raw, want the raw whole on the first piece", len(withRaw))
		}
	})

	t.Run("raw of 70 MiB without raw_parts", func(t *testing.T) {
		next <- llm.Event{Type: llm.EventTextDelta, Delta: "a", Raw: bigJSON("t", "b", 70<<20)}
		replies := generateBig(t, socket, protocol.Account{ID: "a"}, false)
		last := replies[len(replies)-1]
		if last.Type != llm.EventError || last.Error.Code != llm.CodeInternal || !strings.Contains(last.Error.Message, llm.EventTextDelta+" event takes ") ||
			!strings.Contains(last.Error.Message, strconv.Itoa(protocol.MaxFrame)+"-byte frame limit") {
			t.Fatalf("reply ended with %+v, want the too-large error naming the text.delta event", last.Event)
		}
		for _, r := range replies {
			if r.Type == llm.EventRawPart || r.Type == llm.EventTextDelta {
				t.Errorf("a %s frame on a call without raw_parts, before the too-large error", r.Type)
			}
		}
	})

	t.Run("tool input over 64 MiB", func(t *testing.T) {
		delta := "{\"s\":\"" + strings.Repeat("ж", 32<<20) + "\"}"
		next <- llm.Event{Type: llm.EventToolInputDelta, Delta: delta}
		evs, _ := joinAsCore(t, generateBig(t, socket, protocol.Account{ID: "a"}, false), false)
		got, _, pieces := deltaPieces(t, evs, llm.EventToolInputDelta)
		if got != delta || pieces < 2 {
			t.Errorf("joined tool input of %d bytes in %d pieces, want the %d bytes sent in several", len(got), pieces, len(delta))
		}
		if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
			t.Errorf("reply ended with %+v, want finish", last)
		}
	})

	t.Run("a session turn's raw with a secret across a piece boundary", func(t *testing.T) {
		const secret = "sk-split-secret-0123456789abcdef"
		raw := bigJSON("t", "c", 66<<20)
		at := protocol.MaxPiece - len(secret)/2
		copy(raw[at:], secret)
		next <- llm.Event{Type: llm.EventTextDelta, Delta: "a", Raw: raw}
		conn, a := openTestSession(t, socket)
		defer conn.Close()
		a.Credential = &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: secret}
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "m"}, RawParts: true}); err != nil {
			t.Fatal(err)
		}
		replies := readTurn(t, conn)
		evs, parts := joinAsCore(t, replies, true)
		_, withRaw, _ := deltaPieces(t, evs, llm.EventTextDelta)
		if parts < 2 || len(withRaw) != 1 {
			t.Fatalf("%d raw.part events, %d text pieces with raw; want the raw sent in parts", parts, len(withRaw))
		}
		joined := string(withRaw[0].Raw)
		if strings.Contains(joined, secret) || !strings.Contains(joined, protocol.Redacted) || !json.Valid(withRaw[0].Raw) {
			t.Errorf("joined raw holds the secret %v, the redaction mark %v; want the secret removed before the raw was cut", strings.Contains(joined, secret), strings.Contains(joined, protocol.Redacted))
		}
	})
}

func TestLongBodyPiecesGoAsSeveral(t *testing.T) {
	const secret = "sk-body-secret-0123456789abcdefg"
	sink := &frameSink{t: t}
	s := &Stream{w: sink, red: newRedaction(&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: secret})}
	if err := s.StartBody(llm.FormatOpenAIResponsesCompact, "application/json"); err != nil {
		t.Fatal(err)
	}
	head := `{"text":"`
	body := []byte(head + strings.Repeat("é", 35<<20) + `"}`)
	at := 2*protocol.MaxPiece - len(secret)/2
	at += (at - len(head)) % 2
	copy(body[at:], secret)
	if err := s.Body(string(body)); err != nil {
		t.Fatalf("Body of %d bytes: %v", len(body), err)
	}
	if err := s.Finish(llm.Finish{Reason: llm.FinishStop}, nil); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	pieces := 0
	for _, r := range sink.replies {
		if r.Type != llm.EventNative {
			continue
		}
		var piece string
		if err := json.Unmarshal(r.Raw, &piece); err != nil {
			t.Fatal(err)
		}
		pieces++
		got.WriteString(piece)
	}
	want := strings.Replace(string(body), secret, protocol.Redacted, 1)
	if pieces < 17 || got.String() != want {
		t.Errorf("body came in %d pieces as %d bytes, want the %d bytes with the secret removed, in pieces of at most %d bytes", pieces, got.Len(), len(want), protocol.MaxPiece)
	}
}

type frameSink struct {
	t       *testing.T
	replies []protocol.Reply
}

func (f *frameSink) Write(b []byte) (int, error) {
	if len(b)-4 > protocol.MaxFrame {
		f.t.Errorf("a frame of %d bytes", len(b)-4)
	}
	var r protocol.Reply
	if err := json.Unmarshal(b[4:], &r); err != nil {
		f.t.Fatal(err)
	}
	f.replies = append(f.replies, r)
	return len(b), nil
}
