package gzipped

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const MinSize = 1024

func Accepted(h http.Header) bool {
	gzipQ, identityQ, anyQ := -1.0, -1.0, -1.0
	for _, line := range h.Values("Accept-Encoding") {
		for part := range strings.SplitSeq(line, ",") {
			coding, params, _ := strings.Cut(part, ";")
			q := quality(params)
			switch strings.ToLower(strings.TrimSpace(coding)) {
			case "gzip", "x-gzip":
				gzipQ = max(gzipQ, q)
			case "identity":
				identityQ = q
			case "*":
				anyQ = q
			}
		}
	}
	if gzipQ < 0 {
		gzipQ = anyQ
	}
	return gzipQ > 0 && gzipQ >= identityQ
}

func quality(params string) float64 {
	for p := range strings.SplitSeq(params, ";") {
		k, v, _ := strings.Cut(p, "=")
		if !strings.EqualFold(strings.TrimSpace(k), "q") {
			continue
		}
		q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || q < 0 || q > 1 {
			return 0
		}
		return q
	}
	return 1
}

var gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

func startGzip(dst io.Writer) *gzip.Writer {
	w := gzipWriters.Get().(*gzip.Writer)
	w.Reset(dst)
	return w
}

func finishGzip(w *gzip.Writer) {
	_ = w.Close()
	w.Reset(io.Discard)
	gzipWriters.Put(w)
}

func Compress(b []byte) ([]byte, bool) {
	if len(b) < MinSize {
		return nil, false
	}
	var out bytes.Buffer
	zw := startGzip(&out)
	_, _ = zw.Write(b)
	finishGzip(zw)
	if out.Len()*10 > len(b)*9 {
		return nil, false
	}
	return out.Bytes(), true
}

func JSON(w http.ResponseWriter, r *http.Request, serve func(http.ResponseWriter)) {
	if r.Method == http.MethodHead || !Accepted(r.Header) {
		serve(w)
		return
	}
	zw := &writer{ResponseWriter: w}
	serve(zw)
	zw.finish()
}

type state int

const (
	unwritten state = iota
	holding
	plain
	zipped
)

type writer struct {
	http.ResponseWriter
	state   state
	status  int
	pending []byte
	gz      *gzip.Writer
}

func (w *writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *writer) WriteHeader(status int) {
	switch {
	case w.state != unwritten:
		return
	case status < http.StatusOK:
		w.ResponseWriter.WriteHeader(status)
	case compressible(w.Header(), status):
		w.state, w.status = holding, status
	default:
		w.state = plain
		w.ResponseWriter.WriteHeader(status)
	}
}

func compressible(h http.Header, status int) bool {
	if status == http.StatusNoContent || status == http.StatusNotModified || h.Get("Content-Encoding") != "" {
		return false
	}
	return wirecase.IsMediaType(h.Get("Content-Type"), "application/json")
}

func (w *writer) Write(b []byte) (int, error) {
	if w.state == unwritten {
		w.WriteHeader(http.StatusOK)
	}
	switch w.state {
	case holding:
		w.pending = append(w.pending, b...)
		if len(w.pending) >= MinSize {
			if err := w.startZip(); err != nil {
				return 0, err
			}
		}
		return len(b), nil
	case zipped:
		return w.gz.Write(b)
	default:
		return w.ResponseWriter.Write(b)
	}
}

func (w *writer) startZip() error {
	h := w.Header()
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	w.ResponseWriter.WriteHeader(w.status)
	w.gz = startGzip(w.ResponseWriter)
	w.state = zipped
	held := w.pending
	w.pending = nil
	_, err := w.gz.Write(held)
	return err
}

func (w *writer) sendPlain() error {
	w.Header().Add("Vary", "Accept-Encoding")
	w.ResponseWriter.WriteHeader(w.status)
	w.state = plain
	held := w.pending
	w.pending = nil
	_, err := w.ResponseWriter.Write(held)
	return err
}

func (w *writer) FlushError() error {
	if w.state == unwritten {
		w.WriteHeader(http.StatusOK)
	}
	switch w.state {
	case holding:
		if err := w.sendPlain(); err != nil {
			return err
		}
	case zipped:
		if err := w.gz.Flush(); err != nil {
			return err
		}
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *writer) Flush() { _ = w.FlushError() }

func (w *writer) finish() {
	switch w.state {
	case holding:
		_ = w.sendPlain()
	case zipped:
		finishGzip(w.gz)
		w.gz = nil
	}
}
