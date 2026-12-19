// Package wirecasetest re-cases the case-insensitive values a test's fake upstream sends or a test
// client sends, so a test fails when the code under test compares one of them by its exact case.
package wirecasetest

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"strings"
	"unicode"
)

// Mix returns s with its letters in alternating case, starting upper: "text/event-stream"
// becomes "TeXt/EvEnT-sTrEaM". It differs from the all-lower and the all-upper spelling of every
// value with two or more letters.
func Mix(s string) string {
	upper := false
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) {
			return r
		}
		upper = !upper
		if upper {
			return unicode.ToUpper(r)
		}
		return unicode.ToLower(r)
	}, s)
}

func mixMediaType(v string) string {
	base, params, found := strings.Cut(v, ";")
	if !found {
		return Mix(base)
	}
	return Mix(base) + ";" + params
}

func mixAuth(v string) string {
	scheme, rest, found := strings.Cut(v, " ")
	if !found {
		return v
	}
	return Mix(scheme) + " " + rest
}

func mixHeader(h http.Header, auth string) {
	for i, v := range h["Content-Type"] {
		h["Content-Type"][i] = mixMediaType(v)
	}
	for i, v := range h["Content-Encoding"] {
		h["Content-Encoding"][i] = Mix(v)
	}
	for i, v := range h[auth] {
		h[auth][i] = mixAuth(v)
	}
}

// Handler serves next with each reply's Content-Type media type (not its parameters),
// Content-Encoding and WWW-Authenticate scheme re-cased by Mix. Header names are left alone:
// Go's HTTP client puts every received name in canonical form, so their case cannot reach the
// code under test. Flush and Hijack reach next's writer, so streaming and WebSocket fakes work.
func Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&writer{ResponseWriter: w}, r)
	})
}

type writer struct {
	http.ResponseWriter
	sent bool
}

func (w *writer) mix() {
	if !w.sent {
		w.sent = true
		mixHeader(w.Header(), "Www-Authenticate")
	}
}

func (w *writer) WriteHeader(code int) {
	if code >= 200 {
		w.mix()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *writer) Write(b []byte) (int, error) {
	w.mix()
	return w.ResponseWriter.Write(b)
}

func (w *writer) Flush() {
	w.mix()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *writer) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("wirecasetest: the response writer cannot be hijacked")
	}
	w.sent = true
	return h.Hijack()
}

func (w *writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Transport sends each request through rt (http.DefaultTransport when nil) with its
// Content-Type media type, Content-Encoding and Authorization scheme re-cased by Mix.
func Transport(rt http.RoundTripper) http.RoundTripper {
	if rt == nil {
		rt = http.DefaultTransport
	}
	return roundTripper{rt}
}

type roundTripper struct{ next http.RoundTripper }

func (t roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	mixHeader(r.Header, "Authorization")
	return t.next.RoundTrip(r)
}
