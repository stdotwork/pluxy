package sdk

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	minGzipBody = 16 << 10
	gzipLevel   = 4
)

type gzipBodyKey struct{}

// WithGzipBody returns ctx saying that the upstream accepts gzip-compressed request bodies.
// Upstream sends the JSON body of a request made with it with Content-Encoding: gzip when the body
// is 16 KiB or more and compressing it saves at least a tenth. Use it only for a host known to
// accept such bodies. Payload rules, and a capture core asked for, see the body before it is
// compressed. When the host answers 415, Upstream sends the request again uncompressed and
// compresses nothing more for that host while the extension runs. The account's timeouts cover each
// of those two sends on its own, and not the time spent compressing. A request with a
// Content-Encoding of its own, one without GetBody, and one tracked with TrackSend or
// TrackSendContext are sent as they are.
func WithGzipBody(ctx context.Context) context.Context {
	return context.WithValue(ctx, gzipBodyKey{}, true)
}

func wantsGzipBody(req *http.Request) bool {
	on, _ := req.Context().Value(gzipBodyKey{}).(bool)
	return on && !wantsNewConn(req.Context()) && req.GetBody != nil && req.ContentLength >= minGzipBody &&
		req.Header.Get("Content-Encoding") == "" && wirecase.IsJSON(req.Header.Get("Content-Type"))
}

type gzipTransport struct {
	next    http.RoundTripper
	refused *sync.Map
}

func (t gzipTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, refused := t.refused.Load(req.URL.Host); refused {
		return t.next.RoundTrip(req)
	}
	compressed, err := gzipRequest(req)
	if err != nil {
		req.Body.Close()
		return nil, err
	}
	if compressed == nil {
		return t.next.RoundTrip(req)
	}
	resp, err := t.next.RoundTrip(compressed)
	if err != nil || resp.StatusCode != http.StatusUnsupportedMediaType {
		req.Body.Close()
		return resp, err
	}
	resp.Body.Close()
	t.refused.Store(req.URL.Host, true)
	return t.next.RoundTrip(req)
}

var gzipWriters = sync.Pool{New: func() any {
	w, err := gzip.NewWriterLevel(io.Discard, gzipLevel)
	if err != nil {
		panic(err)
	}
	return w
}}

func gzipRequest(req *http.Request) (*http.Request, error) {
	plain, err := req.GetBody()
	if err != nil {
		return nil, fmt.Errorf("reading the request body to compress it: %w", err)
	}
	defer plain.Close()
	var out bytes.Buffer
	w := gzipWriters.Get().(*gzip.Writer)
	defer func() {
		w.Reset(io.Discard)
		gzipWriters.Put(w)
	}()
	w.Reset(&out)
	if _, err := io.Copy(w, plain); err != nil {
		return nil, fmt.Errorf("reading the request body to compress it: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("compressing the request body: %w", err)
	}
	if int64(out.Len()) > req.ContentLength/10*9 {
		return nil, nil
	}
	r := req.Clone(req.Context())
	r.Header.Set("Content-Encoding", "gzip")
	r.ContentLength = int64(out.Len())
	r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(out.Bytes())), nil }
	r.Body, _ = r.GetBody()
	return r, nil
}
