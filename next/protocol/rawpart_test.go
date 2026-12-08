package protocol

import (
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func part(text string) llm.Event { return llm.Event{Type: llm.EventRawPart, Delta: text} }

func TestRawJoinGivesThePartsInOrderToTheNextEvent(t *testing.T) {
	j := RawJoin{Allowed: true}
	for _, p := range []string{`{"text":"é`, `🙂`, `","n":1}`} {
		ev := part(p)
		if isPart, err := j.Take(&ev); !isPart || err != nil {
			t.Fatalf("Take(raw.part %q) = %v, %v; want it kept", p, isPart, err)
		}
	}
	if !j.Waiting() {
		t.Fatal("Waiting = false with parts taken, want true")
	}
	start := llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r"}}
	if isPart, err := j.Take(&start); isPart || err != nil {
		t.Fatalf("Take(response.start) = %v, %v", isPart, err)
	}
	if want := `{"text":"é🙂","n":1}`; string(start.Raw) != want {
		t.Errorf("response.start raw = %s, want %s", start.Raw, want)
	}
	if j.Waiting() {
		t.Error("Waiting = true after an event took the parts")
	}
	finish := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Raw: []byte(`{"own":true}`)}
	if _, err := j.Take(&finish); err != nil || string(finish.Raw) != `{"own":true}` {
		t.Errorf("an event with no parts before it: raw %s, %v; want its own raw kept", finish.Raw, err)
	}
}

func TestRawJoinRefusesBrokenParts(t *testing.T) {
	for _, c := range []struct {
		name    string
		allowed bool
		parts   []string
		next    llm.Event
		want    string
	}{
		{"a part on a call without raw_parts", false, []string{`{}`}, llm.Event{}, "without raw_parts"},
		{"an event with its own raw after parts", true, []string{`{"a":1}`}, llm.Event{Type: llm.EventNative, Raw: []byte(`{"b":2}`)}, "a raw of its own"},
		{"joined text that is not JSON", true, []string{`{"a":`, `1`}, llm.Event{Type: llm.EventFinish}, "not valid JSON"},
		{"an empty part alone", true, []string{""}, llm.Event{Type: llm.EventFinish}, "not valid JSON"},
	} {
		t.Run(c.name, func(t *testing.T) {
			j := RawJoin{Allowed: c.allowed}
			var err error
			for _, p := range c.parts {
				ev := part(p)
				if _, err = j.Take(&ev); err != nil {
					break
				}
			}
			if err == nil {
				ev := c.next
				_, err = j.Take(&ev)
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %v, want one saying %q", err, c.want)
			}
		})
	}
}

func TestRawJoinWaitsForAnEventAfterParts(t *testing.T) {
	j := RawJoin{Allowed: true}
	if j.Waiting() {
		t.Fatal("Waiting = true before any part")
	}
	ev := part(`{}`)
	if _, err := j.Take(&ev); err != nil {
		t.Fatal(err)
	}
	if !j.Waiting() {
		t.Error("Waiting = false after a part with no event to take it, want true: a reply that ends here broke the protocol")
	}
}

func TestRawJoinRefusesPartsOverTheReplyLimit(t *testing.T) {
	limit := llm.MaxNonStreamedReplyBytes
	fill := strings.Repeat("a", MaxPiece)
	take := func(j *RawJoin, n int, open, close string) error {
		left := n - len(open) - len(close)
		for first := true; first || left > 0; first = false {
			p := fill[:min(left, len(fill))]
			left -= len(p)
			if first {
				p = open + p
			}
			if left == 0 {
				p += close
			}
			ev := part(p)
			if _, err := j.Take(&ev); err != nil {
				return err
			}
		}
		return nil
	}
	j := RawJoin{Allowed: true}
	if err := take(&j, limit, `"`, `"`); err != nil {
		t.Fatalf("parts of exactly %d bytes: %v", limit, err)
	}
	ev := llm.Event{Type: llm.EventFinish}
	if _, err := j.Take(&ev); err != nil || len(ev.Raw) != limit {
		t.Fatalf("joined raw of %d bytes, %v; want %d", len(ev.Raw), err, limit)
	}
	j = RawJoin{Allowed: true}
	if err := take(&j, limit+1, `"`, `"`); !errors.Is(err, ErrRawTooLarge) {
		t.Errorf("parts of %d bytes: %v, want ErrRawTooLarge", limit+1, err)
	}
}

func TestRawJoinJoinsIntoOneBufferOfThePartsSize(t *testing.T) {
	j := RawJoin{Allowed: true}
	piece := strings.Repeat("x", 1<<20)
	ev := part(`{"text":"`)
	_, _ = j.Take(&ev)
	for range 6 {
		ev := part(piece)
		_, _ = j.Take(&ev)
	}
	ev = part(`"}`)
	_, _ = j.Take(&ev)
	finish := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
	if _, err := j.Take(&finish); err != nil {
		t.Fatal(err)
	}
	if want := len(`{"text":""}`) + 6*len(piece); len(finish.Raw) != want || cap(finish.Raw) != want {
		t.Errorf("joined raw: %d bytes in a buffer of %d, want %d in one of %d", len(finish.Raw), cap(finish.Raw), want, want)
	}
}
