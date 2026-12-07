package management

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGettersReturnTheDecodedReply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case Prefix + "/status":
			w.Write([]byte(`{"version":"1.2.3","active":{"revision":7},"extensions":[{"id":"pluxy/claude","state":"running"}]}`))
		case Prefix + "/accounts":
			w.Write([]byte(`{"accounts":[{"id":"a1"},{"id":"a2"}]}`))
		case Prefix + "/client-keys":
			w.Write([]byte(`{"keys":[{"id":"k1","masked":"sk**1"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL}
	ctx := context.Background()

	st, err := c.Status(ctx)
	if err != nil || st.Version != "1.2.3" || st.Active.Revision != 7 || len(st.Extensions) != 1 || st.Extensions[0].State != "running" {
		t.Errorf("Status = %+v, %v; want the reply's version, revision and extension", st, err)
	}
	accounts, err := c.Accounts(ctx)
	if err != nil || len(accounts) != 2 || accounts[1].ID != "a2" {
		t.Errorf("Accounts = %+v, %v; want both accounts", accounts, err)
	}
	keys, err := c.ClientKeys(ctx)
	if err != nil || len(keys) != 1 || keys[0].Masked != "sk**1" {
		t.Errorf("ClientKeys = %+v, %v; want the reply's key", keys, err)
	}
}

type repeatReader struct {
	n int64
	b byte
}

func (r *repeatReader) Read(p []byte) (int, error) {
	if r.n == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.n {
		n = r.n
	}
	for i := range p[:n] {
		p[i] = r.b
	}
	r.n -= n
	return int(n), nil
}

func TestStreamCopiesAReplyAboveTheCallLimit(t *testing.T) {
	size := maxReply + 5<<20
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != Prefix+"/big" || r.URL.Query().Get("x") != "1" || r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		io.Copy(w, &repeatReader{n: size, b: 'a'})
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL, Key: "k"}
	var n countWriter
	if err := c.Stream(context.Background(), http.MethodGet, "/big", url.Values{"x": {"1"}}, &n); err != nil || n.n != size {
		t.Fatalf("Stream wrote %d bytes, %v; want all %d", n.n, err, size)
	}
}

type countWriter struct{ n int64 }

func (w *countWriter) Write(p []byte) (int, error) { w.n += int64(len(p)); return len(p), nil }

func TestStreamErrorsAreCallErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == Prefix+"/plain" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":{"code":"not_found","message":"no log file of that name"}}`))
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL}
	var out bytes.Buffer
	err := c.Stream(context.Background(), http.MethodGet, "/x", nil, &out)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 404 || ae.Code != "not_found" || ae.Message != "no log file of that name" || out.Len() != 0 {
		t.Errorf("Stream of a 404 = %v, %d bytes written; want the API error and nothing written", err, out.Len())
	}
	err = c.Stream(context.Background(), http.MethodGet, "/plain", nil, &out)
	if !errors.As(err, &ae) || ae.Status != 502 || ae.Code != "" || out.Len() != 0 {
		t.Errorf("Stream of a bare 502 = %v; want an API error with the status in its message", err)
	}
	if err := (&Client{URL: "http://127.0.0.1:1"}).Stream(context.Background(), http.MethodGet, "/x", nil, &out); !IsUnreachable(err) {
		t.Errorf("Stream with no core = %v, want an unreachable error", err)
	}
}

func TestStreamBrokenMidway(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	var out bytes.Buffer
	err := (&Client{URL: srv.URL}).Stream(context.Background(), http.MethodGet, "/x", nil, &out)
	want := "the reply of GET /x from " + srv.URL + " was cut off: unexpected EOF"
	if err == nil || err.Error() != want || IsUnreachable(err) || out.String() != "partial" {
		t.Errorf("Stream of a broken reply = %v, wrote %q; want %q after the bytes that arrived", err, out.String(), want)
	}
}

func TestStreamStopsWhenCoreGoesSilent(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("one\n"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := &Client{URL: srv.URL, IdleTimeout: 200 * time.Millisecond}
	var out bytes.Buffer
	err := c.Stream(ctx, http.MethodGet, "/x", nil, &out)
	if want := "core at " + srv.URL + " sent nothing for 200ms on GET /x"; err == nil || err.Error() != want {
		t.Errorf("Stream of a silent core = %v, want %q", err, want)
	}
	if IsUnreachable(err) {
		t.Errorf("Stream of a silent core = %v, want an error that is not unreachable", err)
	}
	if out.String() != "one\n" {
		t.Errorf("Stream wrote %q, want the event that arrived", out.String())
	}
}

func TestStreamKeepsGoingWhileCoreSendsWithinTheIdleLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for range 12 {
			w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL, IdleTimeout: 500 * time.Millisecond}
	var out bytes.Buffer
	if err := c.Stream(context.Background(), http.MethodGet, "/x", nil, &out); err != nil || out.String() != strings.Repeat("x", 12) {
		t.Errorf("Stream of a slow steady reply = %v, wrote %q; want all 12 bytes", err, out.String())
	}
}

func TestStreamWriterError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("x")) }))
	defer srv.Close()
	want := errors.New("pipe closed")
	err := (&Client{URL: srv.URL}).Stream(context.Background(), http.MethodGet, "/x", nil, failWriter{want})
	if !errors.Is(err, want) || IsUnreachable(err) {
		t.Errorf("Stream into a failing writer = %v, want that writer's error", err)
	}
}

type failWriter struct{ err error }

func (w failWriter) Write([]byte) (int, error) { return 0, w.err }

func TestReplyOverLimitFails(t *testing.T) {
	const limit = 64
	if maxReply != 64<<20 {
		t.Fatalf("default maxReply = %d; want %d", maxReply, int64(64<<20))
	}
	prev := maxReply
	t.Cleanup(func() { maxReply = prev })

	okJSON := `{"version":"1.2.3"}`
	exactOK := okJSON + strings.Repeat(" ", limit-len(okJSON))
	overOK := exactOK + " "

	errJSON := `{"error":{"code":"bad","message":"failed"}}`
	exactErr := errJSON + strings.Repeat(" ", limit-len(errJSON))
	overErr := exactErr + " "

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case Prefix + "/ok-exact":
			w.Write([]byte(exactOK))
		case Prefix + "/ok-over":
			w.Write([]byte(overOK))
		case Prefix + "/err-exact":
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte(exactErr))
		case Prefix + "/err-over":
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte(overErr))
		case Prefix + "/mib-over":
			io.Copy(w, &repeatReader{n: (1 << 20) + 1, b: ' '})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL}
	ctx := context.Background()

	checkOverLimit := func(t *testing.T, body []byte, err error, wantLimit string) {
		t.Helper()
		if err == nil {
			t.Fatalf("got nil error (body len %d); want over-limit error", len(body))
		}
		if body != nil {
			t.Errorf("returned %d bytes on over-limit error; want nil body", len(body))
		}
		var ae *APIError
		if errors.As(err, &ae) {
			t.Errorf("got *APIError (%v); want a plain error", err)
		}
		if IsUnreachable(err) {
			t.Errorf("got *UnreachableError (%v); want a plain error", err)
		}
		if !strings.Contains(err.Error(), wantLimit) {
			t.Errorf("error %q does not name the %s limit", err.Error(), wantLimit)
		}
	}

	maxReply = limit

	t.Run("Call exact limit", func(t *testing.T) {
		var st Status
		b, err := c.Call(ctx, http.MethodGet, "/ok-exact", nil, nil, &st)
		if err != nil || st.Version != "1.2.3" || len(b) != limit {
			t.Fatalf("Call exact limit = len %d, %+v, %v; want decoded status", len(b), st, err)
		}
	})

	t.Run("Call 2xx over limit", func(t *testing.T) {
		var st Status
		b, err := c.Call(ctx, http.MethodGet, "/ok-over", nil, nil, &st)
		checkOverLimit(t, b, err, "64 bytes")
	})

	t.Run("Call non-2xx over limit", func(t *testing.T) {
		b, err := c.Call(ctx, http.MethodGet, "/err-over", nil, nil, nil)
		checkOverLimit(t, b, err, "64 bytes")
	})

	t.Run("CallBytes exact limit", func(t *testing.T) {
		var st Status
		b, err := c.CallBytes(ctx, http.MethodPost, "/ok-exact", nil, []byte(`{}`), &st)
		if err != nil || st.Version != "1.2.3" || len(b) != limit {
			t.Fatalf("CallBytes exact limit = len %d, %+v, %v; want decoded status", len(b), st, err)
		}
	})

	t.Run("CallBytes 2xx over limit", func(t *testing.T) {
		var st Status
		b, err := c.CallBytes(ctx, http.MethodPost, "/ok-over", nil, []byte(`{}`), &st)
		checkOverLimit(t, b, err, "64 bytes")
	})

	t.Run("CallBytes non-2xx over limit", func(t *testing.T) {
		b, err := c.CallBytes(ctx, http.MethodPost, "/err-over", nil, []byte(`{}`), nil)
		checkOverLimit(t, b, err, "64 bytes")
	})

	t.Run("CallForm 2xx over limit", func(t *testing.T) {
		form, err := NewMultipartBody("file", "a.json", []byte(`{}`), nil)
		if err != nil {
			t.Fatalf("NewMultipartBody: %v", err)
		}
		b, err := c.CallForm(ctx, http.MethodPost, "/ok-over", nil, form, nil)
		checkOverLimit(t, b, err, "64 bytes")
	})

	t.Run("Stream exact non-2xx", func(t *testing.T) {
		var out bytes.Buffer
		err := c.Stream(ctx, http.MethodGet, "/err-exact", nil, &out)
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusBadGateway || ae.Code != "bad" || out.Len() != 0 {
			t.Fatalf("Stream exact non-2xx = %v, wrote %d bytes; want decoded APIError", err, out.Len())
		}
	})

	t.Run("Stream non-2xx over limit", func(t *testing.T) {
		var out bytes.Buffer
		err := c.Stream(ctx, http.MethodGet, "/err-over", nil, &out)
		checkOverLimit(t, nil, err, "64 bytes")
		if out.Len() != 0 {
			t.Errorf("Stream non-2xx wrote %d bytes; want 0", out.Len())
		}
	})

	t.Run("MiB limit wording", func(t *testing.T) {
		maxReply = 1 << 20
		b, err := c.Call(ctx, http.MethodGet, "/mib-over", nil, nil, nil)
		checkOverLimit(t, b, err, "1 MiB")
	})
}

func TestCallReplyCutOffAfterTheStatusIsNotUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"accounts\":[{\"id\":")
		buf.Flush()
		conn.Close()
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL}
	calls := map[string]func() error{
		"Call": func() error {
			_, err := c.Call(context.Background(), http.MethodGet, "/accounts", nil, nil, new(AccountsReply))
			return err
		},
		"CallBytes": func() error {
			_, err := c.CallBytes(context.Background(), http.MethodGet, "/accounts", nil, nil, new(AccountsReply))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			err := call()
			want := "the reply of GET /accounts from " + srv.URL + " was cut off: unexpected EOF"
			if err == nil || err.Error() != want {
				t.Errorf("got %v, want %q", err, want)
			}
			if IsUnreachable(err) || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("got %#v, want a wrapped io.ErrUnexpectedEOF that is not unreachable", err)
			}
		})
	}
}
