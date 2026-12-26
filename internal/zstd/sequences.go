package zstd

import "math/bits"

const (
	modePredefined = 0
	modeRLE        = 1
	modeFSE        = 2
)

type field struct {
	maxLog     uint
	defaultLog uint
	defaults   []int16
	table      fseTable
}

var (
	literalLengths = field{maxLog: 9, defaultLog: 6, defaults: []int16{
		4, 3, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 3, 2, 1, 1, 1, 1, 1, -1, -1, -1, -1}}
	offsets = field{maxLog: 8, defaultLog: 5, defaults: []int16{
		1, 1, 1, 1, 1, 1, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1}}
	matchLengths = field{maxLog: 9, defaultLog: 6, defaults: []int16{
		1, 4, 3, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
		1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1, -1, -1}}
)

func init() {
	for _, f := range []*field{&literalLengths, &offsets, &matchLengths} {
		f.table.build(f.defaultLog, f.defaults)
	}
}

type lengthCode struct {
	base uint32
	bits uint8
}

var (
	literalLengthCodes = lengthCodes(0, 16, 1, 1, 1, 1, 2, 2, 3, 3, 4, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16)
	matchLengthCodes   = lengthCodes(3, 32, 1, 1, 1, 1, 2, 2, 3, 3, 4, 4, 5, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16)
	literalLengthIndex = smallLengths(literalLengthCodes)
	matchLengthIndex   = smallLengths(matchLengthCodes)
)

func lengthCodes(base uint32, plain int, extra ...uint8) []lengthCode {
	var codes []lengthCode
	for _, b := range append(make([]uint8, plain), extra...) {
		codes = append(codes, lengthCode{base, b})
		base += 1 << b
	}
	return codes
}

func smallLengths(codes []lengthCode) (index [256]uint8) {
	code := 0
	for i := range index {
		for code+1 < len(codes) && codes[code+1].base <= uint32(i)+codes[0].base {
			code++
		}
		index[i] = uint8(code)
	}
	return index
}

func literalLengthCode(n uint32) uint8 {
	if n < 256 {
		return literalLengthIndex[n]
	}
	return uint8(bits.Len32(n) + 18)
}

func matchLengthCode(n uint32) uint8 {
	if n < 256+3 {
		return matchLengthIndex[n-3]
	}
	return uint8(bits.Len32(n-3) + 35)
}

func (f *field) choose(w, scratch *bitWriter, counts []uint32, total int, own *fseTable) (*fseTable, byte) {
	var probabilities [64]int16
	distinct, last := 0, 0
	for s, c := range counts {
		if c > 0 {
			distinct, last = distinct+1, s
		}
	}
	if distinct == 1 && total > 2 {
		probabilities[last] = 1
		own.build(0, probabilities[:last+1])
		w.out = append(w.out, byte(last))
		return own, modeRLE
	}
	counts = counts[:last+1]
	predefined := costBits(counts, f.defaultLog, f.defaults)
	log := uint(max(minTableLog, bits.Len(uint(distinct)), min(int(f.maxLog), bits.Len(uint(total))-2)))
	normalize(counts, total, log, probabilities[:last+1])
	scratch.reset()
	writeProbabilities(scratch, log, probabilities[:last+1])
	if costBits(counts, log, probabilities[:last+1])+float64(8*len(scratch.out)) >= predefined {
		return &f.table, modePredefined
	}
	own.build(log, probabilities[:last+1])
	w.out = append(w.out, scratch.out...)
	return own, modeFSE
}

func (e *encoder) writeSequences(w *bitWriter) {
	n := len(e.sequences)
	switch {
	case n < 128:
		w.out = append(w.out, byte(n))
	case n < 0x7f00:
		w.out = append(w.out, byte(n>>8+128), byte(n))
	default:
		w.out = append(w.out, 255, byte(n-0x7f00), byte((n-0x7f00)>>8))
	}
	if n == 0 {
		return
	}
	var ll, of, ml [64]uint32
	for _, s := range e.sequences {
		ll[literalLengthCode(s.literals)]++
		of[bits.Len32(s.offset)-1]++
		ml[matchLengthCode(s.match)]++
	}
	modes := len(w.out)
	w.out = append(w.out, 0)
	var own [3]fseTable
	llTable, llMode := literalLengths.choose(w, &e.alt, ll[:], n, &own[0])
	ofTable, ofMode := offsets.choose(w, &e.alt, of[:], n, &own[1])
	mlTable, mlMode := matchLengths.choose(w, &e.alt, ml[:], n, &own[2])
	w.out[modes] = llMode<<6 | ofMode<<4 | mlMode<<2

	var llState, ofState, mlState uint32
	for i := n - 1; i >= 0; i-- {
		s := e.sequences[i]
		llCode, ofCode, mlCode := literalLengthCode(s.literals), uint8(bits.Len32(s.offset)-1), matchLengthCode(s.match)
		if i == n-1 {
			llState, ofState, mlState = llTable.start(llCode), ofTable.start(ofCode), mlTable.start(mlCode)
		} else {
			ofState = ofTable.encode(w, ofState, ofCode)
			mlState = mlTable.encode(w, mlState, mlCode)
			llState = llTable.encode(w, llState, llCode)
			w.flush()
		}
		literal, match := literalLengthCodes[llCode], matchLengthCodes[mlCode]
		w.add(s.literals-literal.base, uint(literal.bits))
		w.add(s.match-match.base, uint(match.bits))
		w.flush()
		w.add(s.offset-1<<ofCode, uint(ofCode))
		w.flush()
	}
	mlTable.finish(w, mlState)
	ofTable.finish(w, ofState)
	llTable.finish(w, llState)
	w.end()
}
