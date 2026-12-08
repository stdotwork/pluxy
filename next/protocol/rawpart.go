package protocol

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/stdotwork/pluxy/next/llm"
)

// MaxPiece is the most bytes of text one piece carries where the SDK splits what would not fit one
// frame: the delta of a text.delta, reasoning.delta or tool_input.delta piece, the raw of a
// raw.part event, and a piece of an endpoint call's body.
const MaxPiece = 4 << 20

// RawPartsMinor is the minor version from which core sets RawParts on a generate call or a
// session.turn, and takes raw.part events on it.
const RawPartsMinor = 49

// ErrRawTooLarge is RawJoin's error for raw.part events that join to more than
// llm.MaxNonStreamedReplyBytes.
var ErrRawTooLarge = fmt.Errorf("protocol: raw.part events join to more than %d bytes", llm.MaxNonStreamedReplyBytes)

// RawJoin joins the raw.part events of one call or turn (minor version 49), in order, into the raw
// of the next event that is not a raw.part. The zero value refuses every raw.part: set Allowed
// when the call or turn has RawParts.
type RawJoin struct {
	Allowed bool
	parts   []string
	size    int
	waiting bool
}

// Take takes the next event of a reply. It keeps a raw.part and reports true; any other event gets
// the raw joined from the raw.part events before it. It fails for a raw.part when Allowed is not
// set, with ErrRawTooLarge for parts that join to too much, for an event that has its own raw after
// parts, and for joined raw that is not valid JSON.
func (j *RawJoin) Take(ev *llm.Event) (part bool, err error) {
	if ev.Type == llm.EventRawPart {
		if !j.Allowed {
			return true, errors.New("a raw.part event on a call without raw_parts")
		}
		if j.size+len(ev.Delta) > llm.MaxNonStreamedReplyBytes {
			j.parts, j.size = nil, 0
			return true, ErrRawTooLarge
		}
		j.parts = append(j.parts, ev.Delta)
		j.size += len(ev.Delta)
		j.waiting = true
		return true, nil
	}
	if !j.waiting {
		return false, nil
	}
	raw := make(json.RawMessage, 0, j.size)
	for _, p := range j.parts {
		raw = append(raw, p...)
	}
	j.parts, j.size, j.waiting = nil, 0, false
	if len(ev.Raw) > 0 {
		return false, fmt.Errorf("a %q event with a raw of its own after raw.part events", ev.Type)
	}
	if !json.Valid(raw) {
		return false, errors.New("the raw joined from raw.part events is not valid JSON")
	}
	ev.Raw = raw
	return false, nil
}

// Waiting reports whether raw.part events wait for the event that takes them.
func (j *RawJoin) Waiting() bool { return j.waiting }
