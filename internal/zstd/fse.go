package zstd

import (
	"math"
	"math/bits"
)

const minTableLog = 5

type fseSymbol struct {
	bits  uint8
	limit uint16
	first int32
}

type fseTable struct {
	log     uint
	symbols [64]fseSymbol
	next    [512]uint16
}

func (t *fseTable) build(log uint, probabilities []int16) {
	size := 1 << log
	t.log = log
	var spread [512]uint8
	high := size - 1
	for s, p := range probabilities {
		if p == -1 {
			spread[high] = uint8(s)
			high--
		}
	}
	at, step := 0, size>>1+size>>3+3
	for s, p := range probabilities {
		for range max(p, 0) {
			spread[at] = uint8(s)
			for at = (at + step) & (size - 1); at > high; at = (at + step) & (size - 1) {
			}
		}
	}
	var slot [64]int32
	total := int32(0)
	for s, p := range probabilities {
		if p < 0 {
			p = 1
		}
		if p == 0 {
			t.symbols[s] = fseSymbol{}
			continue
		}
		slot[s] = total
		shift := log + 1 - uint(bits.Len16(uint16(p)))
		t.symbols[s] = fseSymbol{bits: uint8(shift), limit: uint16(p) << shift, first: total - int32(p)}
		total += int32(p)
	}
	for state := range size {
		s := spread[state]
		t.next[slot[s]] = uint16(size + state)
		slot[s]++
	}
}

func (t *fseTable) start(symbol uint8) uint32 {
	s := &t.symbols[symbol]
	return uint32(t.next[s.first+int32(s.limit>>s.bits)])
}

func (t *fseTable) encode(w *bitWriter, state uint32, symbol uint8) uint32 {
	s := &t.symbols[symbol]
	n := uint(s.bits)
	if state < uint32(s.limit) {
		n--
	}
	w.add(state&(1<<n-1), n)
	return uint32(t.next[s.first+int32(state>>n)])
}

func (t *fseTable) finish(w *bitWriter, state uint32) { w.add(state&(1<<t.log-1), t.log) }

func normalize(counts []uint32, total int, log uint, out []int16) {
	left := 1 << log
	for s, c := range counts {
		out[s] = 0
		if c > 0 {
			out[s] = max(1, int16(uint64(c)<<log/uint64(total)))
			left -= int(out[s])
		}
	}
	for ; left != 0; left -= sign(left) {
		best, score := -1, math.Inf(-1)
		for s, c := range counts {
			p := float64(out[s])
			if c == 0 || left < 0 && out[s] == 1 {
				continue
			}
			gain := float64(c) / (2*p + float64(sign(left)))
			if left < 0 {
				gain = -gain
			}
			if gain > score {
				best, score = s, gain
			}
		}
		out[best] += int16(sign(left))
	}
}

func sign(n int) int {
	if n < 0 {
		return -1
	}
	return 1
}

func writeProbabilities(w *bitWriter, log uint, probabilities []int16) {
	w.add(uint32(log-minTableLog), 4)
	left, width := 1<<log+1, log+1
	for s := 0; left > 1; {
		p := int(probabilities[s])
		s++
		value, threshold := p+1, 1<<(width-1)
		short := 2*threshold - 1 - left
		switch {
		case value < short:
			w.add(uint32(value), width-1)
		case value < threshold:
			w.add(uint32(value), width)
		default:
			w.add(uint32(value+short), width)
		}
		w.flush()
		left -= p
		for left < 1<<(width-1) {
			width--
		}
		if p != 0 {
			continue
		}
		run := 0
		for probabilities[s] == 0 {
			s++
			run++
		}
		for ; run >= 3; run -= 3 {
			w.add(3, 2)
			w.flush()
		}
		w.add(uint32(run), 2)
	}
	w.pad()
}

func costBits(counts []uint32, log uint, probabilities []int16) float64 {
	cost := 0.0
	for s, c := range counts {
		if c == 0 {
			continue
		}
		cost += float64(c) * (float64(log) - math.Log2(math.Abs(float64(probabilities[s]))))
	}
	return cost
}
