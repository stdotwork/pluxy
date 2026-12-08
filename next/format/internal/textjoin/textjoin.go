package textjoin

import "strings"

const bigPiece = 64 << 10

type Builder struct {
	parts []string
	small strings.Builder
	n     int
}

func (b *Builder) WriteString(s string) (int, error) {
	b.n += len(s)
	if len(s) < bigPiece {
		return b.small.WriteString(s)
	}
	b.flush()
	b.parts = append(b.parts, s)
	return len(s), nil
}

func (b *Builder) Len() int { return b.n }

func (b *Builder) String() string {
	if len(b.parts) == 0 {
		return b.small.String()
	}
	b.flush()
	if len(b.parts) > 1 {
		b.parts = []string{strings.Join(b.parts, "")}
	}
	return b.parts[0]
}

func (b *Builder) flush() {
	if b.small.Len() > 0 {
		b.parts = append(b.parts, b.small.String())
		b.small = strings.Builder{}
	}
}
