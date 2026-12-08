package main

import (
	"encoding/json"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/llm"
)

type streamDecoder struct {
	*geminigenerate.StreamDecoder
	added placeholders
}

func newStreamDecoder(added placeholders) *streamDecoder {
	return &streamDecoder{
		StreamDecoder: geminigenerate.NewStreamDecoder(),
		added:         added,
	}
}

func (d *streamDecoder) Decode(data []byte) ([]llm.Event, error) {
	return d.StreamDecoder.Decode(d.added.strip(unwrap(data)))
}

func unwrap(raw []byte) []byte {
	var env struct {
		Response json.RawMessage `json:"response"`
	}
	if json.Unmarshal(raw, &env) == nil && len(env.Response) > 0 && env.Response[0] == '{' {
		return env.Response
	}
	return raw
}
