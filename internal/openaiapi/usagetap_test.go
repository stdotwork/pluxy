package openaiapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func i64(v int64) *int64 { return &v }

func equalCount(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestUsageTapStaysBoundedOnLargeBodies(t *testing.T) {
	old := MaxUsageBody
	MaxUsageBody = 64 << 10
	t.Cleanup(func() { MaxUsageBody = old })

	pad := strings.Repeat("A", 1<<20)
	tap := newUsageTap(false)
	for range 64 {
		if _, err := tap.Write([]byte(pad[:1<<14])); err != nil {
			t.Fatal(err)
		}
		if len(tap.buf) > MaxUsageBody {
			t.Fatalf("tap holds %d bytes, over its %d limit", len(tap.buf), MaxUsageBody)
		}
	}

	stream := newUsageTap(true)
	line := "data: " + pad + "\n"
	for range 3 {
		if _, err := stream.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		if len(stream.buf) > MaxUsageBody {
			t.Fatalf("stream tap holds %d bytes, over its %d limit", len(stream.buf), MaxUsageBody)
		}
	}
	if _, err := stream.Write([]byte("data: {\"usage\":{\"input_tokens\":1,\"output_tokens\":2}}\n")); err != nil {
		t.Fatal(err)
	}
	if u := stream.Usage(); u == nil || !equalCount(u.InputTokens, i64(1)) || !equalCount(u.OutputTokens, i64(2)) {
		t.Errorf("usage after oversized lines = %+v, want the later event's 1 and 2", u)
	}
}

func TestUsageTapSplitsSSELinesOnAnyLineEnd(t *testing.T) {
	const event = `data: {"usage":{"input_tokens":3,"output_tokens":4}}`
	cases := []struct {
		name   string
		chunks []string
	}{
		{"LF", []string{event + "\n\n"}},
		{"CRLF", []string{event + "\r\n\r\n"}},
		{"CRLF split between writes", []string{event + "\r", "\ndata: {\"type\":\"done\"}\r\n"}},
		{"bare CR", []string{event + "\rdata: {\"type\":\"done\"}\r"}},
		{"bare CR split between writes", []string{event + "\r", "data: {\"type\":\"done\"}\r"}},
		{"event split mid-line", []string{event[:20], event[20:] + "\r\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tap := newUsageTap(true)
			for _, chunk := range c.chunks {
				if _, err := tap.Write([]byte(chunk)); err != nil {
					t.Fatal(err)
				}
			}
			u := tap.Usage()
			if u == nil || !equalCount(u.InputTokens, i64(3)) || !equalCount(u.OutputTokens, i64(4)) {
				t.Errorf("usage = %s, want input 3 output 4", mustJSON(u))
			}
		})
	}
}
