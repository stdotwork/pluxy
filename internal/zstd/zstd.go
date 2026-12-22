package zstd

import (
	"encoding/binary"
	"sync"
)

const (
	magic    = 0xfd2fb528
	maxBlock = 128 << 10
	// The zstd content coding allows windows up to 8 MiB: https://www.rfc-editor.org/rfc/rfc9659#section-3
	maxWindowLog = 23
	maxWindow    = 1 << maxWindowLog

	singleSegment = 1 << 5
	contentSize64 = 3 << 6
	blockRaw      = 0
	blockCompress = 2
)

type encoder struct {
	matcher
	block bitWriter
	alt   bitWriter
}

var encoders = sync.Pool{New: func() any { return new(encoder) }}

func Compress(src []byte) []byte {
	e := encoders.Get().(*encoder)
	defer encoders.Put(e)
	return e.frame(make([]byte, 0, len(src)/2+64), src)
}

func (e *encoder) frame(dst, src []byte) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, magic)
	if len(src) <= maxWindow {
		dst = append(dst, contentSize64|singleSegment)
	} else {
		dst = append(dst, contentSize64, (maxWindowLog-10)<<3)
	}
	dst = binary.LittleEndian.AppendUint64(dst, uint64(len(src)))
	e.matcher.reset()
	for start := 0; ; {
		end := min(start+maxBlock, len(src))
		dst = e.appendBlock(dst, src, start, end)
		if end == len(src) {
			return dst
		}
		start = end
	}
}

func (e *encoder) appendBlock(dst, src []byte, start, end int) []byte {
	recent := e.recent
	e.find(src, start, end)
	e.block.reset()
	e.writeLiterals(&e.block)
	e.writeSequences(&e.block)
	kind, content := uint32(blockCompress), e.block.out
	if len(content) >= end-start {
		kind, content = blockRaw, src[start:end]
		e.recent = recent
	}
	header := uint32(len(content))<<3 | kind<<1
	if end == len(src) {
		header |= 1
	}
	dst = append(dst, byte(header), byte(header>>8), byte(header>>16))
	return append(dst, content...)
}
