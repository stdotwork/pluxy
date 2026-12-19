package textjoin

import (
	"strings"
	"testing"
)

func TestBuilderJoinsPiecesInOrder(t *testing.T) {
	big := strings.Repeat("b", bigPiece)
	for _, pieces := range [][]string{
		nil,
		{"a"},
		{"a", "b", "c"},
		{big},
		{"a", big, "c", "d", big, big, "e"},
		{big, "", big},
	} {
		var b Builder
		for _, p := range pieces {
			if n, err := b.WriteString(p); n != len(p) || err != nil {
				t.Fatalf("WriteString = %d, %v", n, err)
			}
		}
		want := strings.Join(pieces, "")
		if got := b.String(); got != want || b.Len() != len(want) {
			t.Errorf("%d pieces: %d bytes (Len %d), want %d", len(pieces), len(got), b.Len(), len(want))
		}
		if got := b.String(); got != want {
			t.Errorf("%d pieces: a second String gave %d bytes", len(pieces), len(got))
		}
		b.WriteString("z")
		if got := b.String(); got != want+"z" {
			t.Errorf("%d pieces: after String and a write: %d bytes, want %d", len(pieces), len(got), len(want)+1)
		}
	}
}

func TestBuilderDoesNotCopyLargePiecesAsItGrows(t *testing.T) {
	piece := strings.Repeat("x", 4<<20)
	var b Builder
	allocs := testing.AllocsPerRun(1, func() {
		b = Builder{}
		for range 8 {
			b.WriteString(piece)
		}
	})
	if allocs > 5 {
		t.Errorf("8 writes of 4 MiB made %.0f allocations, want the parts list's few", allocs)
	}
	if got := b.String(); len(got) != 8*len(piece) {
		t.Errorf("joined %d bytes, want %d", len(got), 8*len(piece))
	}
}
