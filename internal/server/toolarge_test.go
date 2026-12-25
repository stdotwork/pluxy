package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type endless struct{ left int64 }

func (e *endless) Read(p []byte) (int, error) {
	if e.left == 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), e.left)
	for i := range p[:n] {
		p[i] = 'x'
	}
	e.left -= n
	return int(n), nil
}

func TestAClientThatSendsTooMuchStillGetsItsAnswer(t *testing.T) {
	srv := httptest.NewServer(WithBodyStall(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, e, ok := readRequestBody(w, r); ok && e != nil {
			http.Error(w, e.Message, e.Status)
		}
	}), time.Minute))
	defer srv.Close()
	for _, known := range []bool{true, false} {
		size := int64(MaxRequestBody + 64<<20)
		req, err := http.NewRequest(http.MethodPost, srv.URL, io.NopCloser(&endless{left: size}))
		if err != nil {
			t.Fatal(err)
		}
		if known {
			req.ContentLength = size
		}
		body := req.Body.(io.ReadCloser)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("known length %v: %v", known, err)
		}
		said, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if rest, _ := io.Copy(io.Discard, body); resp.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(said), "32 MiB") || rest != 0 {
			t.Errorf("known length %v: %d %q with %d bytes never taken", known, resp.StatusCode, said, rest)
		}
	}
}
