package zstd

import "encoding/binary"

type bitWriter struct {
	out  []byte
	acc  uint64
	held uint
}

func (w *bitWriter) reset() { w.out, w.acc, w.held = w.out[:0], 0, 0 }

func (w *bitWriter) add(v uint32, n uint) {
	w.acc |= uint64(v) << w.held
	w.held += n
}

func (w *bitWriter) flush() {
	n := len(w.out)
	w.out = binary.LittleEndian.AppendUint64(w.out, w.acc)[:n+int(w.held>>3)]
	w.acc >>= w.held &^ 7
	w.held &= 7
}

func (w *bitWriter) pad() {
	w.held = (w.held + 7) &^ 7
	w.flush()
}

func (w *bitWriter) end() {
	w.add(1, 1)
	w.pad()
}
