package zstd

import (
	"cmp"
	"encoding/binary"
	"math/bits"
	"slices"
)

const (
	literalsRaw      = 0
	literalsHuffman  = 2
	maxCodeBits      = 11
	maxWeightLog     = 6
	singleStreamMax  = 1023
	minHuffman       = 64
	directWeightsMax = 128
)

func (e *encoder) writeLiterals(w *bitWriter) {
	if len(e.literals) >= minHuffman && e.writeHuffman(w) {
		return
	}
	n := uint32(len(e.literals))
	switch {
	case n < 32:
		w.out = append(w.out, byte(n<<3|literalsRaw))
	case n < 4096:
		w.out = binary.LittleEndian.AppendUint16(w.out, uint16(n<<4|1<<2|literalsRaw))
	default:
		header := n<<4 | 3<<2 | literalsRaw
		w.out = append(w.out, byte(header), byte(header>>8), byte(header>>16))
	}
	w.out = append(w.out, e.literals...)
}

func (e *encoder) writeHuffman(w *bitWriter) bool {
	var codes huffmanCodes
	if !codes.build(e.literals) {
		return false
	}
	n := len(e.literals)
	if codes.bits>>3 >= n-n>>6 {
		return false
	}
	start := len(w.out)
	headerLen, sizeBits, format := 5, uint(18), uint64(3)
	switch {
	case n <= singleStreamMax:
		headerLen, sizeBits, format = 3, 10, 0
	case n < 1<<14:
		headerLen, sizeBits, format = 4, 14, 2
	}
	w.out = append(w.out, make([]byte, headerLen)...)
	if !codes.writeWeights(w, &e.alt) {
		w.out = w.out[:start]
		return false
	}
	if n <= singleStreamMax {
		codes.writeStream(w, e.literals)
	} else {
		jump := len(w.out)
		w.out = append(w.out, make([]byte, 6)...)
		for i, part := 0, (n+3)/4; i < 4; i++ {
			from := len(w.out)
			codes.writeStream(w, e.literals[i*part:min((i+1)*part, n)])
			if i < 3 {
				binary.LittleEndian.PutUint16(w.out[jump+2*i:], uint16(len(w.out)-from))
			}
		}
	}
	size := len(w.out) - start - headerLen
	if size+headerLen >= n {
		w.out = w.out[:start]
		return false
	}
	header := literalsHuffman | format<<2 | uint64(n)<<4 | uint64(size)<<(4+sizeBits)
	for i := range headerLen {
		w.out[start+i] = byte(header >> (8 * i))
	}
	return true
}

type huffmanCode struct {
	code uint16
	bits uint8
}

type huffmanCodes struct {
	codes   [256]huffmanCode
	weights [256]uint8
	last    int
	bits    int
}

type huffmanNode struct {
	count  uint32
	parent uint16
}

func (h *huffmanCodes) build(literals []byte) bool {
	var counts [256]uint32
	for _, b := range literals {
		counts[b]++
	}
	var symbols []uint8
	for s, c := range counts {
		if c > 0 {
			symbols = append(symbols, uint8(s))
		}
	}
	if len(symbols) < 2 {
		return false
	}
	h.last = int(symbols[len(symbols)-1])
	slices.SortStableFunc(symbols, func(a, b uint8) int { return cmp.Compare(counts[a], counts[b]) })
	scaled := counts
	var lengths [256]uint8
	longest := codeLengths(symbols, &scaled, &lengths)
	for longest > maxCodeBits {
		for _, s := range symbols {
			scaled[s] = (scaled[s] + 1) / 2
		}
		longest = codeLengths(symbols, &scaled, &lengths)
	}
	var next [maxCodeBits + 2]uint32
	for _, s := range symbols {
		h.weights[s] = longest + 1 - lengths[s]
		next[h.weights[s]+1] += 1 << (h.weights[s] - 1)
		h.bits += int(counts[s]) * int(lengths[s])
	}
	for i := 1; i < len(next); i++ {
		next[i] += next[i-1]
	}
	for s := range h.last + 1 {
		if weight := h.weights[s]; weight > 0 {
			h.codes[s] = huffmanCode{uint16(next[weight] >> (weight - 1)), lengths[s]}
			next[weight] += 1 << (weight - 1)
		}
	}
	return true
}

func codeLengths(symbols []uint8, counts *[256]uint32, lengths *[256]uint8) uint8 {
	var nodes [511]huffmanNode
	n := len(symbols)
	for i, s := range symbols {
		nodes[i].count = counts[s]
	}
	leaf, inner := 0, n
	for made := n; made < 2*n-1; made++ {
		for range 2 {
			pick := &inner
			if leaf < n && (inner == made || nodes[leaf].count <= nodes[inner].count) {
				pick = &leaf
			}
			nodes[made].count += nodes[*pick].count
			nodes[*pick].parent = uint16(made)
			*pick++
		}
	}
	var depth [511]uint8
	for i := 2*n - 3; i >= 0; i-- {
		depth[i] = depth[nodes[i].parent] + 1
	}
	for i, s := range symbols {
		lengths[s] = depth[i]
	}
	return depth[0]
}

func (h *huffmanCodes) writeWeights(w, scratch *bitWriter) bool {
	weights := h.weights[:h.last]
	scratch.reset()
	if packed := packWeights(scratch, weights); packed && len(scratch.out) < directWeightsMax && len(scratch.out) < (len(weights)+1)/2 {
		w.out = append(w.out, byte(len(scratch.out)))
		w.out = append(w.out, scratch.out...)
		return true
	}
	if len(weights) > directWeightsMax {
		return false
	}
	w.out = append(w.out, byte(directWeightsMax-1+len(weights)))
	for i := 0; i < len(weights); i += 2 {
		pair := weights[i] << 4
		if i+1 < len(weights) {
			pair |= weights[i+1]
		}
		w.out = append(w.out, pair)
	}
	return true
}

func packWeights(w *bitWriter, weights []uint8) bool {
	var counts [maxCodeBits + 1]uint32
	largest := 0
	for _, v := range weights {
		counts[v]++
		largest = max(largest, int(v))
	}
	if len(weights) < 3 || int(counts[largest]) == len(weights) {
		return false
	}
	log := uint(max(minTableLog, min(maxWeightLog, bits.Len(uint(len(weights)))-2)))
	var probabilities [maxCodeBits + 1]int16
	normalize(counts[:largest+1], len(weights), log, probabilities[:largest+1])
	writeProbabilities(w, log, probabilities[:largest+1])
	var table fseTable
	table.build(log, probabilities[:largest+1])
	n := len(weights)
	var states [2]uint32
	states[(n-1)&1] = table.start(weights[n-1])
	states[n&1] = table.start(weights[n-2])
	for i := n - 3; i >= 0; i-- {
		states[i&1] = table.encode(w, states[i&1], weights[i])
		w.flush()
	}
	table.finish(w, states[1])
	table.finish(w, states[0])
	w.end()
	return true
}

func (h *huffmanCodes) writeStream(w *bitWriter, literals []byte) {
	n := len(w.out)
	w.out = slices.Grow(w.out, len(literals)*maxCodeBits/8+16)
	out := w.out[:cap(w.out)]
	acc, held := uint64(0), uint(0)
	i := len(literals)
	for ; i&3 != 0; i-- {
		c := h.codes[literals[i-1]]
		acc |= uint64(c.code) << held
		held += uint(c.bits)
	}
	for ; i > 0; i -= 4 {
		binary.LittleEndian.PutUint64(out[n:], acc)
		n += int(held >> 3)
		acc >>= held &^ 7
		held &= 7
		four := literals[i-4 : i : i]
		for j := range four {
			c := h.codes[four[3-j]]
			acc |= uint64(c.code) << (held & 63)
			held += uint(c.bits)
		}
	}
	w.out, w.acc, w.held = w.out[:n], acc, held
	w.flush()
	w.end()
}
