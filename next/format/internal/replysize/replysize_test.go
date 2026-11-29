package replysize

import (
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"
)

func marshalledText(t *testing.T, s string) int {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return len(b) - 2
}

func TestTextIsTheEscapedLength(t *testing.T) {
	cases := []string{"", "plain", `"quoted" \ back`, "<a href=\"x\">&amp;</a>", "tab\tnew\nline\rcr\bbs\fff", "\x00\x01\x1f\x7f",
		"é ü 日本 😀", "line\u2028para\u2029", "bad \xff\xfe utf-8 \xe2\x80", strings.Repeat("<>&", 1000)}
	for c := range 256 {
		cases = append(cases, string([]byte{byte(c)}))
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		b := make([]byte, r.IntN(64))
		for i := range b {
			b[i] = byte(r.IntN(256))
		}
		cases = append(cases, string(b))
	}
	for _, s := range cases {
		if got, want := Text(s), marshalledText(t, s); got != want {
			t.Errorf("Text(%q) = %d, encoding/json writes %d", s, got, want)
		}
	}
}

func TestJSONIsAtLeastTheReencodedLength(t *testing.T) {
	cases := []string{`{}`, `{"a":"<b>&</b>"}`, `{"t":"\u003c"}`, `["line` + "\u2028" + `", "para` + "\u2029" + `"]`,
		`{"x": [1, 2, 3], "y": {"z": "é 日本"}}`, `"` + strings.Repeat("<", 4096) + `"`}
	for _, raw := range cases {
		b, err := json.Marshal(json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		if got := JSON([]byte(raw)); got < len(b) {
			t.Errorf("JSON(%s) = %d, encoding/json writes %d", raw, got, len(b))
		}
		if got := JSON([]byte(raw)); got > len(raw)*6 {
			t.Errorf("JSON(%s) = %d, more than six times the input", raw, got)
		}
	}
}

func TestMeterCountsAnUpstreamReplyOnce(t *testing.T) {
	var m Meter
	m.Built(100)
	m.Copied(120)
	if got := m.Size(); got != 120 {
		t.Errorf("events and the raw JSON they came from: Size = %d, want the larger, 120", got)
	}
	m.Verbatim(90)
	if got := m.Size(); got != 90 {
		t.Errorf("a reply sent as its upstream body: Size = %d, want that body's 90", got)
	}
	m.NotVerbatim()
	m.Built(-30)
	if got := m.Size(); got != 120 {
		t.Errorf("after the reply stops being one body: Size = %d, want 120", got)
	}
}
