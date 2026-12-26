package openairesponses

import "testing"

func TestAnItemWithANegativeOutputIndexEndsWithTheReply(t *testing.T) {
	d := NewStreamDecoder()
	for _, ev := range []string{
		`{"type":"response.output_item.added","output_index":-1,"item":{"type":"message","id":"m1"}}`,
		`{"type":"response.output_text.delta","output_index":-1,"delta":"Hello"}`,
		`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","id":"m1","content":[{"type":"output_text","text":"Hello"}]}]}}`,
	} {
		if _, err := d.Decode([]byte(ev)); err != nil {
			t.Fatalf("Decode(%s): %v", ev, err)
		}
	}
}
