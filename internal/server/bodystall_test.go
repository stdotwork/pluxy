package server

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	mu        sync.Mutex
	deadlines []time.Time
}

func (d *deadlineRecorder) SetReadDeadline(t time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deadlines = append(d.deadlines, t)
	return nil
}

func (d *deadlineRecorder) last() time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.deadlines[len(d.deadlines)-1]
}

func TestBodyStallMovesTheDeadlineEachReadAndClearsItAtTheEnd(t *testing.T) {
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	h := WithBodyStall(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 2)
		start := time.Now()
		if _, err := r.Body.Read(buf); err != nil {
			t.Fatal(err)
		}
		if d := rec.last(); d.Before(start.Add(time.Hour)) {
			t.Errorf("deadline during the body %v, want an hour on", d)
		}
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Fatal(err)
		}
		if d := rec.last(); !d.IsZero() {
			t.Errorf("deadline after the body ended %v, want none", d)
		}
	}), time.Hour)
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("hello")))
}

func TestBodyStallHonorsCancellationBeforeTheFirstRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		h := WithBodyStall(testHandler(t, &Config{ClientKeys: []string{t.Name()}}, hello), time.Hour)
		first, release := io.Pipe()
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions",
			io.MultiReader(first, strings.NewReader(chatBody)))
		r.Header.Set("Authorization", "Bearer "+t.Name())
		go h.ServeHTTP(rec, r)

		synctest.Wait()
		deadline := rec.last()
		if deadline.IsZero() || deadline.After(time.Now()) {
			t.Errorf("first read deadline %v, want an immediate abort", deadline)
		}

		release.Close()
		synctest.Wait()
		if got := rec.last(); !got.Equal(deadline) {
			t.Errorf("deadline after EOF %v, want the abort deadline %v", got, deadline)
		}
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "the request was cancelled") {
			t.Errorf("status %d, body %q, want a cancellation", rec.Code, rec.Body)
		}
	})
}

func TestBodyStallKeepsAnAbortBetweenReads(t *testing.T) {
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	h := WithBodyStall(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		r = r.WithContext(ctx)
		buf := make([]byte, 2)
		if _, err := r.Body.Read(buf); err != nil {
			t.Fatal(err)
		}
		aborted := time.Now()
		abortBodyRead(w, r)
		_, _ = io.ReadAll(r.Body)
		if d := rec.last(); d.IsZero() || d.After(aborted.Add(time.Second)) {
			t.Errorf("deadline after an abort and more reads %v, want the abort's, about %v", d, aborted)
		}
	}), time.Hour)
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("hello")))
}

func TestBodyStallWithoutReadDeadlines(t *testing.T) {
	rec := httptest.NewRecorder()
	h := WithBodyStall(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading the body: %v", err)
		}
		_, _ = w.Write(b)
	}), time.Hour)
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("plain")))
	if rec.Code != http.StatusOK || rec.Body.String() != "plain" {
		t.Fatalf("reply %d %q, want 200 plain", rec.Code, rec.Body)
	}
}

func TestAStalledBodyIsARequestTimeout(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(WithBodyStall(testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello), 200*time.Millisecond))
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer right-key\r\n"+
		"Content-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"model\":")
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusRequestTimeout || !strings.Contains(string(body), "stopped arriving") {
		t.Errorf("a body that stopped arriving: %d %s, want 408", resp.StatusCode, body)
	}
}

func TestAStalledBodyIsARequestTimeoutEveryTime(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(WithBodyStall(testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello), 20*time.Millisecond))
	defer srv.Close()
	for i := range 100 {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer right-key\r\n"+
			"Content-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"model\":")
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusRequestTimeout {
			t.Fatalf("stalled body %d answered %d, want 408", i+1, resp.StatusCode)
		}
	}
}
