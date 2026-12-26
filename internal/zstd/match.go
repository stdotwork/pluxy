package zstd

import (
	"encoding/binary"
	"math/bits"
)

const (
	longLog   = 17
	shortLog  = 16
	minMatch  = 4
	skipShift = 7
)

type sequence struct {
	literals uint32
	match    uint32
	offset   uint32
}

type recentOffsets [3]uint32

func (r *recentOffsets) value(offset, literals uint32) uint32 {
	a, b, c := r[0], r[1], r[2]
	if literals > 0 {
		switch offset {
		case a:
			return 1
		case b:
			*r = recentOffsets{b, a, c}
			return 2
		case c:
			*r = recentOffsets{c, a, b}
			return 3
		}
	} else {
		switch offset {
		case b:
			*r = recentOffsets{b, a, c}
			return 1
		case c:
			*r = recentOffsets{c, a, b}
			return 2
		case a - 1:
			*r = recentOffsets{a - 1, a, b}
			return 3
		}
	}
	*r = recentOffsets{offset, a, b}
	return offset + 3
}

type matcher struct {
	long      [1 << longLog]uint32
	short     [1 << shortLog]uint32
	recent    recentOffsets
	literals  []byte
	sequences []sequence
}

func (m *matcher) reset() {
	clear(m.long[:])
	clear(m.short[:])
	m.recent = recentOffsets{1, 4, 8}
}

func load32(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }
func load64(b []byte, i int) uint64 { return binary.LittleEndian.Uint64(b[i:]) }

func hashLong(v uint64) uint64  { return v * 0x9e3779b97f4a7c15 >> (64 - longLog) }
func hashShort(v uint64) uint64 { return v << 24 * 0x9e3779b97f4a7c15 >> (64 - shortLog) }

func (m *matcher) insert(src []byte, i int) {
	v := load64(src, i)
	m.long[hashLong(v)] = uint32(i)
	m.short[hashShort(v)] = uint32(i)
}

func common(src []byte, a, b, end int) int {
	n := 0
	for b+n+8 <= end {
		if diff := load64(src, a+n) ^ load64(src, b+n); diff != 0 {
			return n + bits.TrailingZeros64(diff)>>3
		}
		n += 8
	}
	for b+n < end && src[a+n] == src[b+n] {
		n++
	}
	return n
}

func inWindow(from, at int) bool { return from < at && at-from <= maxWindow }

func (m *matcher) find(src []byte, start, end int) {
	m.literals, m.sequences = m.literals[:0], m.sequences[:0]
	anchor, limit := start, end-8
	for i := max(start, 1); i <= limit; {
		at, from, length := m.search(src, i, limit, end)
		if length < minMatch {
			i += (i-anchor)>>skipShift + 1
			continue
		}
		for at > anchor && from > 0 && inWindow(from-1, at-1) && src[at-1] == src[from-1] {
			at, from, length = at-1, from-1, length+1
		}
		m.emit(src[anchor:at], at-from, length)
		anchor = at + length
		if next := i + 2; next <= limit {
			m.insert(src, next)
		}
		if last := anchor - 2; last <= limit {
			m.insert(src, last)
		}
		for anchor <= limit {
			from := anchor - int(m.recent[1])
			if from < 0 || load32(src, from) != load32(src, anchor) {
				break
			}
			length := common(src, from, anchor, end)
			m.insert(src, anchor)
			m.emit(nil, anchor-from, length)
			anchor += length
		}
		i = anchor
	}
	m.literals = append(m.literals, src[anchor:end]...)
}

func (m *matcher) search(src []byte, i, limit, end int) (at, from, length int) {
	v := load64(src, i)
	hl, hs := hashLong(v), hashShort(v)
	long, short := int(m.long[hl]), int(m.short[hs])
	m.long[hl], m.short[hs] = uint32(i), uint32(i)
	if rep := i + 1 - int(m.recent[0]); rep >= 0 && i < limit && load32(src, rep) == load32(src, i+1) {
		return i + 1, rep, common(src, rep, i+1, end)
	}
	if inWindow(long, i) && load64(src, long) == v {
		return i, long, common(src, long, i, end)
	}
	if !inWindow(short, i) || load32(src, short) != uint32(v) {
		return i, 0, 0
	}
	length = common(src, short, i, end)
	if i < limit {
		next := load64(src, i+1)
		h := hashLong(next)
		ahead := int(m.long[h])
		m.long[h] = uint32(i + 1)
		if inWindow(ahead, i+1) && load64(src, ahead) == next {
			if n := common(src, ahead, i+1, end); n > length {
				return i + 1, ahead, n
			}
		}
	}
	return i, short, length
}

func (m *matcher) emit(literals []byte, offset, length int) {
	m.literals = append(m.literals, literals...)
	n := uint32(len(literals))
	m.sequences = append(m.sequences, sequence{literals: n, match: uint32(length), offset: m.recent.value(uint32(offset), n)})
}
