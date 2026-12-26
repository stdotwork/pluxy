package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestSummary(t *testing.T) {
	s := summary{}
	if s.list(time.Unix(0, 0).UTC()).Items[0].Title != "No requests recorded today" {
		t.Fatal(s.list(time.Unix(0, 0).UTC()))
	}
	for _, m := range []string{"z", "d", "b", "c", "a", "z", "e"} {
		s.add(protocol.UsageRecord{Model: m})
	}
	n := int64(12)
	s.add(protocol.UsageRecord{Model: "z", Failed: true, Tokens: protocol.UsageTokens{Total: &n}})
	items := s.list(time.Unix(0, 0).UTC()).Items
	if len(items) != 5 || items[0].Title != "z" || items[0].Badge != "3 requests" || items[0].Detail != "1 failed · 12 reported tokens" || items[0].Href != "#/requests?failed=1&model=z&since=1970-01-01T00%3A00%3A00Z" || items[1].Title != "a" || items[4].Title != "d" {
		t.Fatal(items)
	}
}

func TestOddModelNames(t *testing.T) {
	s := summary{}
	s.add(protocol.UsageRecord{Model: "\n"})
	s.add(protocol.UsageRecord{Model: strings.Repeat("值\r", 120)})
	b, err := json.Marshal(s.list(time.Unix(0, 0).UTC()))
	if err != nil {
		t.Fatal(err)
	}
	if err := protocol.CheckPiece(protocol.ShapeList, b); err != nil {
		t.Fatal(err)
	}
}
