package geminiembed

import (
	"io"
	"unicode/utf8"
)

type bodyWriter struct {
	body      func(string) error
	chunkSize int
	buf       []byte
}

func NewBodyWriter(body func(string) error, chunkSize int) io.WriteCloser {
	if chunkSize <= 0 {
		chunkSize = 1 << 20
	}
	return &bodyWriter{body: body, chunkSize: chunkSize}
}

func (w *bodyWriter) Write(p []byte) (int, error) {
	written := len(p)
	for len(p) > 0 {
		n := min(len(p), w.chunkSize-len(w.buf))
		w.buf = append(w.buf, p[:n]...)
		p = p[n:]
		if len(w.buf) == w.chunkSize {
			if err := w.flush(false); err != nil {
				return 0, err
			}
		}
	}
	return written, nil
}

func (w *bodyWriter) Close() error {
	return w.flush(true)
}

func (w *bodyWriter) flush(all bool) error {
	if len(w.buf) == 0 {
		return nil
	}
	cut := len(w.buf)
	if !all {
		for i := len(w.buf) - 1; i >= 0 && i > len(w.buf)-utf8.UTFMax; i-- {
			if utf8.RuneStart(w.buf[i]) {
				if !utf8.FullRune(w.buf[i:]) {
					cut = i
				}
				break
			}
		}
	}
	if cut == 0 {
		return io.ErrShortBuffer
	}
	if err := w.body(string(w.buf[:cut])); err != nil {
		return err
	}
	rem := copy(w.buf, w.buf[cut:])
	w.buf = w.buf[:rem]
	return nil
}
