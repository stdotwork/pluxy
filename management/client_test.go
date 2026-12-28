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

func TestStreamRefusalsKeepTheHTTPTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	c := &Client{URL: srv.URL, HTTP: &http.Client{Timeout: 200 * time.Millisecond}}
	for name, call := range map[string]func(context.Context) error{
		"Stream": func(ctx context.Context) error { return c.Stream(ctx, http.MethodGet, "/log", nil, io.Discard) },
		"Events": func(ctx context.Context) error { return c.Events(ctx, nil, func(Event) error { return nil }) },
		"RunCommand": func(ctx context.Context) error {
			return c.RunCommand(ctx, CommandRunRequest{Command: "count"}, func(CommandOutput) error { return nil })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			err := call(ctx)
			if ctx.Err() != nil || err == nil || IsUnreachable(err) || !strings.Contains(err.Error(), "was cut off") {
				t.Errorf("stalled 502 returned %v with caller context %v, want a cut-off reply before the caller deadline", err, ctx.Err())
			}
		})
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
	c := &Client{URL: srv.URL, HTTP: &http.Client{Timeout: 200 * time.Millisecond}, IdleTimeout: 500 * time.Millisecond}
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

func TestCallRawErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case Prefix + "/structured":
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":{"code":"bad_request","message":"missing field"}}`))
		case Prefix + "/plain":
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte("upstream failed"))
		case Prefix + "/empty-code":
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"error":{"code":"","message":"ignored"}}`))
		case Prefix + "/bad-json":
			w.Write([]byte("{not json"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL}
	ctx := context.Background()

	t.Run("structured error", func(t *testing.T) {
		b, err := c.callRaw(ctx, http.MethodPost, "/structured", nil, "application/json", strings.NewReader(`{}`), nil)
		var ae *APIError
		if !errors.As(err, &ae) {
			t.Fatalf("got %T (%v); want *APIError", err, err)
		}
		if ae.Status != http.StatusBadRequest || ae.Code != "bad_request" || ae.Message != "missing field" {
			t.Errorf("APIError = %+v; want 400 bad_request / missing field", ae)
		}
		if ae.Error() != "missing field" {
			t.Errorf("Error() = %q; want %q", ae.Error(), "missing field")
		}
		if string(b) != `{"error":{"code":"bad_request","message":"missing field"}}` || !bytes.Equal(ae.Body, b) {
			t.Errorf("Body = %q (returned %q); want exact reply", ae.Body, b)
		}
	})

	t.Run("plain error", func(t *testing.T) {
		b, err := c.callRaw(ctx, http.MethodPost, "/plain", nil, "application/json", strings.NewReader(`{}`), nil)
		var ae *APIError
		if !errors.As(err, &ae) {
			t.Fatalf("got %T (%v); want *APIError", err, err)
		}
		if ae.Status != http.StatusBadGateway || ae.Code != "" || ae.Message != "core answered 502 Bad Gateway" {
			t.Errorf("APIError = %+v; want 502 with status fallback", ae)
		}
		if ae.Error() != "core answered 502 Bad Gateway" {
			t.Errorf("Error() = %q; want %q", ae.Error(), "core answered 502 Bad Gateway")
		}
		if string(b) != "upstream failed" || !bytes.Equal(ae.Body, b) {
			t.Errorf("Body = %q (returned %q); want exact reply", ae.Body, b)
		}
	})

	t.Run("empty code falls back to status", func(t *testing.T) {
		b, err := c.callRaw(ctx, http.MethodPost, "/empty-code", nil, "application/json", strings.NewReader(`{}`), nil)
		var ae *APIError
		if !errors.As(err, &ae) {
			t.Fatalf("got %T (%v); want *APIError", err, err)
		}
		if ae.Status != http.StatusInternalServerError || ae.Code != "" || ae.Message != "core answered 500 Internal Server Error" {
			t.Errorf("APIError = %+v; want 500 with status fallback", ae)
		}
		if !bytes.Equal(ae.Body, b) {
			t.Errorf("Body = %q; want %q", ae.Body, b)
		}
	})

	t.Run("invalid json reply", func(t *testing.T) {
		var st Status
		b, err := c.callRaw(ctx, http.MethodPost, "/bad-json", nil, "application/json", strings.NewReader(`{}`), &st)
		if err == nil || !strings.HasPrefix(err.Error(), "reading the reply of POST /bad-json: ") {
			t.Errorf("err = %v; want decode error for POST /bad-json", err)
		}
		if string(b) != "{not json" {
			t.Errorf("body = %q; want raw reply", b)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		_, err := (&Client{URL: "http://127.0.0.1:1"}).callRaw(ctx, http.MethodPost, "/x", nil, "application/json", strings.NewReader(`{}`), nil)
		if !IsUnreachable(err) {
			t.Errorf("got %v; want unreachable error", err)
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		_, err := c.callRaw(cctx, http.MethodPost, "/structured", nil, "application/json", strings.NewReader(`{}`), nil)
		if !errors.Is(err, context.Canceled) || IsUnreachable(err) {
			t.Errorf("got %v; want context.Canceled (not unreachable)", err)
		}
	})
}

func TestCallRawHeadersAndContentType(t *testing.T) {
	var gotCT, gotAuth, gotQuery string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		gotAuth = r.Header.Get("Authorization")
		gotQuery = r.URL.RawQuery
		gotBody, _ = io.ReadAll(r.Body)
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := &Client{URL: srv.URL + "/", Key: "secret"}
	ctx := context.Background()

	form, err := NewMultipartBody("file", "a.json", []byte(`{"k":1}`), map[string]string{"name": "n"})
	if err != nil {
		t.Fatalf("NewMultipartBody: %v", err)
	}

	cases := []struct {
		name   string
		run    func() error
		wantCT string
		wantQ  string
		body   string
	}{
		{
			name: "Call with body",
			run: func() error {
				_, err := c.Call(ctx, http.MethodPost, "/t", url.Values{"a": {"1"}}, map[string]int{"x": 2}, nil)
				return err
			},
			wantCT: "application/json",
			wantQ:  "a=1",
			body:   `{"x":2}`,
		},
		{
			name: "Call without body",
			run: func() error {
				_, err := c.Call(ctx, http.MethodGet, "/t", nil, nil, nil)
				return err
			},
			wantCT: "",
		},
		{
			name: "CallBytes with body",
			run: func() error {
				_, err := c.CallBytes(ctx, http.MethodPut, "/t", url.Values{"b": {"2"}}, []byte(`{"ok":true}`), nil)
				return err
			},
			wantCT: "application/json",
			wantQ:  "b=2",
			body:   `{"ok":true}`,
		},
		{
			name: "CallBytes with nil body",
			run: func() error {
				_, err := c.CallBytes(ctx, http.MethodPut, "/t", nil, nil, nil)
				return err
			},
			wantCT: "",
		},
		{
			name: "CallForm",
			run: func() error {
				_, err := c.CallForm(ctx, http.MethodPost, "/t", nil, form, nil)
				return err
			},
			wantCT: form.contentType,
			body:   string(form.bytes),
		},
		{
			name: "callRaw custom content type",
			run: func() error {
				_, err := c.callRaw(ctx, http.MethodPost, "/t", nil, "text/plain", strings.NewReader("hello"), nil)
				return err
			},
			wantCT: "text/plain",
			body:   "hello",
		},
		{
			name: "callRaw empty content type",
			run: func() error {
				_, err := c.callRaw(ctx, http.MethodPost, "/t", nil, "", strings.NewReader("hello"), nil)
				return err
			},
			wantCT: "",
			body:   "hello",
		},
		{
			name: "callRaw nil body with content type",
			run: func() error {
				_, err := c.callRaw(ctx, http.MethodPost, "/t", nil, "text/plain", nil, nil)
				return err
			},
			wantCT: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotCT, gotAuth, gotQuery, gotBody = "", "", "", nil
			if err := tc.run(); err != nil {
				t.Fatalf("call failed: %v", err)
			}
			if gotCT != tc.wantCT {
				t.Errorf("Content-Type = %q; want %q", gotCT, tc.wantCT)
			}
			if gotAuth != "Bearer secret" {
				t.Errorf("Authorization = %q; want %q", gotAuth, "Bearer secret")
			}
			if gotQuery != tc.wantQ {
				t.Errorf("RawQuery = %q; want %q", gotQuery, tc.wantQ)
			}
			if string(gotBody) != tc.body {
				t.Errorf("Body = %q; want %q", gotBody, tc.body)
			}
		})
	}
}

func TestConfigVersionIsTheSettingsETagAndIfMatchIsSent(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Method+" "+r.URL.Path+" If-Match="+r.Header.Get("If-Match"))
		if r.URL.Path == Prefix+"/settings" {
			w.Header().Set("ETag", `"sha256:abc"`)
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL, Key: "k"}
	version, err := c.ConfigVersion(context.Background())
	if err != nil || version != `"sha256:abc"` {
		t.Fatalf("ConfigVersion = %q, %v, want the ETag of GET /settings", version, err)
	}
	guarded := *c
	guarded.IfMatch = version
	if _, err := guarded.Call(context.Background(), http.MethodPost, "/setup/switch", nil, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call(context.Background(), http.MethodPost, "/setup/switch", nil, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET " + Prefix + "/settings If-Match=", "POST " + Prefix + "/setup/switch If-Match=\"sha256:abc\"", "POST " + Prefix + "/setup/switch If-Match="}
	if strings.Join(sent, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests = %q, want %q", sent, want)
	}
}
