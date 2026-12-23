package sdk

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"

	"github.com/stdotwork/pluxy/internal/zstd"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	minCompressedBody = 16 << 10
	gzipLevel         = 4
)

type bodyCoding struct {
	name     string
	compress func(plain io.Reader, size int64) ([]byte, error)
}

var (
	gzipCoding = &bodyCoding{name: "gzip", compress: gzipBody}
	zstdCoding = &bodyCoding{name: "zstd", compress: zstdBody}
)

type bodyCodingKey struct{}

// WithGzipBody returns ctx saying that the upstream accepts gzip-compressed request bodies.
// Upstream sends the JSON body of a request made with it with Content-Encoding: gzip when the body
// is 16 KiB or more and compressing it saves at least a tenth. Use it only for a host known to
// accept such bodies. Payload rules, and a capture core asked for, see the body before it is
// compressed. When the host answers 415, Upstream sends the request again uncompressed and
// uses that coding no more for that host while the extension runs. Until the host has answered such a
// body with a 2xx, a 400 is treated the same way, except that the coding is given up only when the
// uncompressed request gets a 2xx. The account's timeouts cover each of those two sends on its own, and not the time spent compressing. A request with a
// Content-Encoding of its own, one without GetBody, and one tracked with TrackSend or
// TrackSendContext are sent as they are.
func WithGzipBody(ctx context.Context) context.Context {
	return context.WithValue(ctx, bodyCodingKey{}, gzipCoding)
}

// WithZstdBody is WithGzipBody for an upstream that accepts zstd-compressed request bodies
// (Content-Encoding: zstd). Of the two, the one applied to ctx last counts.
func WithZstdBody(ctx context.Context) context.Context {
	return context.WithValue(ctx, bodyCodingKey{}, zstdCoding)
}

func codingFor(req *http.Request) *bodyCoding {
	coding, _ := req.Context().Value(bodyCodingKey{}).(*bodyCoding)
	if coding == nil || wantsNewConn(req.Context()) || req.GetBody == nil || req.ContentLength < minCompressedBody ||
		req.Header.Get("Content-Encoding") != "" || !wirecase.IsJSON(req.Header.Get("Content-Type")) {
		return nil
	}
	return coding
}

type hostCoding struct {
	host   string
	coding *bodyCoding
}

type codingAnswer int

const (
	codingUnknown codingAnswer = iota
	codingAccepted
	codingRefused
)

type compressingTransport struct {
	next    http.RoundTripper
	coding  *bodyCoding
	answers *sync.Map
}

func (t compressingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	key := hostCoding{host: req.URL.Host, coding: t.coding}
	if t.answer(key) == codingRefused {
		return t.next.RoundTrip(req)
	}
	compressed, err := t.coding.request(req)
	if err != nil {
		req.Body.Close()
		return nil, err
	}
	if compressed == nil {
		return t.next.RoundTrip(req)
	}
	resp, err := t.next.RoundTrip(compressed)
	if err != nil {
		req.Body.Close()
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusUnsupportedMediaType:
		if before, _ := t.answers.Swap(key, codingRefused); before != codingRefused {
			logRefusedCoding(key, resp.StatusCode)
		}
		resp.Body.Close()
		return t.next.RoundTrip(req)
	case resp.StatusCode == http.StatusBadRequest && t.answer(key) != codingAccepted:
		resp.Body.Close()
		plain, err := t.next.RoundTrip(req)
		if err == nil && succeeded(plain) {
			if _, known := t.answers.LoadOrStore(key, codingRefused); !known {
				logRefusedCoding(key, resp.StatusCode)
			}
		}
		return plain, err
	case succeeded(resp):
		t.answers.LoadOrStore(key, codingAccepted)
	}
	req.Body.Close()
	return resp, nil
}

func (t compressingTransport) answer(key hostCoding) codingAnswer {
	answer, _ := t.answers.Load(key)
	known, _ := answer.(codingAnswer)
	return known
}

func succeeded(resp *http.Response) bool { return resp.StatusCode/100 == 2 }

var (
	codingLogMu sync.Mutex
	codingLog   io.Writer = os.Stderr
)

func logRefusedCoding(key hostCoding, status int) {
	codingLogMu.Lock()
	defer codingLogMu.Unlock()
	fmt.Fprintf(codingLog, "upstream compression: %q refused a %s request body with status %d; it gets uncompressed ones from now on\n",
		key.host, key.coding.name, status)
}

func (c *bodyCoding) request(req *http.Request) (*http.Request, error) {
	plain, err := req.GetBody()
	if err != nil {
		return nil, fmt.Errorf("reading the request body to compress it: %w", err)
	}
	defer plain.Close()
	out, err := c.compress(plain, req.ContentLength)
	if err != nil {
		return nil, fmt.Errorf("compressing the request body: %w", err)
	}
	if int64(len(out)) > req.ContentLength/10*9 {
		return nil, nil
	}
	r := req.Clone(req.Context())
	r.Header.Set("Content-Encoding", c.name)
	r.ContentLength = int64(len(out))
	r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(out)), nil }
	r.Body, _ = r.GetBody()
	return r, nil
}

var gzipWriters = sync.Pool{New: func() any {
	w, err := gzip.NewWriterLevel(io.Discard, gzipLevel)
	if err != nil {
		panic(err)
	}
	return w
}}

func gzipBody(plain io.Reader, _ int64) ([]byte, error) {
	var out bytes.Buffer
	w := gzipWriters.Get().(*gzip.Writer)
	defer func() {
		w.Reset(io.Discard)
		gzipWriters.Put(w)
	}()
	w.Reset(&out)
	if _, err := io.Copy(w, plain); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func zstdBody(plain io.Reader, size int64) ([]byte, error) {
	body := bytes.NewBuffer(make([]byte, 0, size+bytes.MinRead))
	if _, err := body.ReadFrom(plain); err != nil {
		return nil, err
	}
	return zstd.Compress(body.Bytes()), nil
}
