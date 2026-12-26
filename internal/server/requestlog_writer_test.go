package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestAuditRequestLogBodyUncapped(t *testing.T) {
	u, _ := url.Parse("/v1/chat/completions")
	l := &RequestLog{All: true, Redact: protocol.NewRedactor()}
	body := []byte(strings.Repeat("x", 6<<20))
	out := l.format(&requestEntry{at: time.Now(), method: "POST", url: u, headers: http.Header{}, body: body, trace: newTrace(),
		reply: l.newCapture(), replyTitle: "RESPONSE"})
	if len(out) > 2<<20 {
		t.Errorf("a %d MiB request body is written to the log whole (%d MiB entry); the reply side is capped at %d KiB", len(body)>>20, len(out)>>20, (loggedHead+loggedTail)>>10)
	}
}

func TestRequestLogCapsTheRequestBodyLikeTheReply(t *testing.T) {
	for _, all := range []bool{true, false} {
		l := &RequestLog{All: all, Redact: protocol.NewRedactor()}
		body := "HEAD " + strings.Repeat("word ", 6<<20/5) + " TAIL"
		got := string(l.cut([]byte(body)))
		c := l.newCapture()
		if len(got) > c.headLimit+c.tailLimit+100 || !strings.HasPrefix(got, "HEAD") || !strings.HasSuffix(got, "TAIL") ||
			!strings.Contains(got, "bytes not logged") {
			t.Errorf("all=%v: a 6 MiB body logged as %d bytes, starting %.20q", all, len(got), got)
		}
		if short := "small body"; string(l.cut([]byte(short))) != short {
			t.Errorf("all=%v: a small body was changed", all)
		}
	}
}

func TestRequestLogCutsAWrittenBodyOnce(t *testing.T) {
	dir := t.TempDir()
	l := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor()}
	e := logEntry("/v1/responses", newTrace().id, time.Now())
	body := strings.Repeat("word ", 6<<20/5)
	e.body = []byte(body)
	l.write(e)
	l.Wait()
	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	if len(files) != 1 {
		t.Fatalf("request logs: %v", files)
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	logged := string(b)
	_, after, ok := strings.Cut(logged, "\n[... ")
	count, _, _ := strings.Cut(after, " bytes not logged ...]")
	var n int
	if _, err := fmt.Sscan(count, &n); !ok || err != nil || strings.Count(logged, "bytes not logged") != 1 ||
		n < len(body)-loggedHead-loggedTail || n > len(body)-loggedHead-loggedTail+16 {
		t.Fatalf("the body's gap is logged as %q (%d markers); %d bytes were left out", count, strings.Count(logged, "bytes not logged"), len(body)-loggedHead-loggedTail)
	}
}

func logEntry(path, id string, at time.Time) *requestEntry {
	return &requestEntry{at: at, method: "POST", url: &url.URL{Path: path}, headers: http.Header{}, trace: &trace{id: id},
		body: []byte("{}"), status: http.StatusOK, replyTitle: "RESPONSE"}
}

func TestRequestLogWritesAnErrorLogOnlyForAFailureAtAnAccount(t *testing.T) {
	cases := []struct {
		name     string
		all      bool
		status   int
		attempts int
		failed   bool
		panicked bool
		want     int
	}{
		{name: "an account's failure", status: http.StatusBadGateway, attempts: 1, want: 1},
		{name: "a stream that failed after its 200", status: http.StatusOK, attempts: 1, failed: true, want: 1},
		{name: "an account's success", status: http.StatusOK, attempts: 1},
		{name: "a cooldown refusal", status: http.StatusTooManyRequests},
		{name: "an internal error before routing", status: http.StatusInternalServerError},
		{name: "a panic before routing", panicked: true, want: 1},
		{name: "a refusal while every request is logged", all: true, status: http.StatusTooManyRequests, want: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			l := &RequestLog{Dir: dir, All: c.all, Redact: protocol.NewRedactor()}
			e := logEntry("/v1/chat/completions", newTrace().id, time.Now())
			e.status, e.panicked = c.status, c.panicked
			e.trace.attempts, e.trace.failed = c.attempts, c.failed
			l.write(e)
			l.Wait()
			if files, _ := filepath.Glob(filepath.Join(dir, "*.log")); len(files) != c.want {
				t.Fatalf("logs written: %v, want %d", files, c.want)
			}
		})
	}
}

func TestRequestLogTrimsOncePerBatch(t *testing.T) {
	dir := t.TempDir()
	var trims atomic.Int32
	l := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor(), Trim: func() {
		trims.Add(1)
		time.Sleep(20 * time.Millisecond)
	}}
	const n = 40
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { l.write(logEntry("/v1/responses", newTrace().id, time.Now())) })
	}
	wg.Wait()
	l.Wait()
	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	if len(files) != n {
		t.Fatalf("%d request logs, want %d", len(files), n)
	}
	if got := trims.Load(); got >= n {
		t.Fatalf("the log folder was trimmed %d times for %d requests", got, n)
	}
}

func TestRequestLogKeepsEntriesThatShareATraceAndSecond(t *testing.T) {
	dir := t.TempDir()
	l := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor()}
	id := newTrace().id
	at := time.Now()
	for range 3 {
		l.write(logEntry("/"+strings.Repeat("a", 300), id, at))
	}
	l.Wait()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("%d request logs for three entries sharing a trace and second", len(entries))
	}
	for _, e := range entries {
		if !IsErrorLogName("error-" + e.Name()) {
			t.Errorf("%s is not a request log's name", e.Name())
		}
	}
	if FindRequestLog(dir, id) == "" {
		t.Fatal("the trace finds no request log")
	}
}

func TestRequestLogWriteDoesNotWaitForTheDisk(t *testing.T) {
	dir := t.TempDir()
	release := make(chan struct{})
	l := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor(), Trim: func() { <-release }}
	l.write(logEntry("/v1/responses", newTrace().id, time.Now()))
	done := make(chan struct{})
	go func() {
		l.write(logEntry("/v1/responses", newTrace().id, time.Now()))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a request waited for the log of the one before it")
	}
	close(release)
	l.Wait()
}

func TestRequestLogWaitReturnsOnceTheFolderIsTrimmed(t *testing.T) {
	t.Parallel()
	var trimmed atomic.Bool
	l := &RequestLog{Dir: t.TempDir(), All: true, Redact: protocol.NewRedactor(), Trim: func() {
		time.Sleep(50 * time.Millisecond)
		trimmed.Store(true)
	}}
	l.write(logEntry("/v1/responses", newTrace().id, time.Now()))
	l.Wait()
	if !trimmed.Load() {
		t.Fatal("Wait returned before the log folder was trimmed")
	}
}

func TestRequestLogWaitCoversEarlierGenerations(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	w := &LogWriter{}
	release := make(chan struct{})
	old := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor(), Writer: w, Trim: func() { <-release }}
	current := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor(), Writer: w}
	id := newTrace().id
	old.write(logEntry("/v1/responses", id, time.Now()))
	waited := make(chan struct{})
	go func() {
		current.Wait()
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("the current generation's Wait returned while an earlier one's log was still being written")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-waited
	if FindRequestLog(dir, id) == "" {
		t.Fatal("the earlier generation's request log is missing after Wait")
	}
}

func TestRequestLogCapsErrorLogsOfABatchThatEndsWithAFullLog(t *testing.T) {
	dir := t.TempDir()
	w := &LogWriter{}
	release := make(chan struct{})
	held := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor(), Writer: w, Trim: func() { <-release }}
	errorsOnly := &RequestLog{Dir: dir, ErrorMaxFiles: 1, Redact: protocol.NewRedactor(), Writer: w}
	full := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor(), Writer: w}
	held.write(logEntry("/v1/responses", newTrace().id, time.Now()))
	for range 2 {
		e := logEntry("/v1/responses", newTrace().id, time.Now())
		e.status, e.trace.attempts = http.StatusBadGateway, 1
		errorsOnly.write(e)
	}
	full.write(logEntry("/v1/responses", newTrace().id, time.Now()))
	close(release)
	_ = w.Wait(context.Background())
	if files, _ := ErrorLogs(dir); len(files) != 1 {
		t.Fatalf("%d error logs kept, want 1", len(files))
	}
}

func TestRequestLogWriterSkipsAnEntryThatPanics(t *testing.T) {
	dir := t.TempDir()
	l := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor()}
	broken := logEntry("/v1/responses", newTrace().id, time.Now())
	broken.reply = &capture{at: 1}
	l.write(broken)
	id := newTrace().id
	l.write(logEntry("/v1/responses", id, time.Now()))
	waited := make(chan struct{})
	go func() {
		l.Wait()
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return after an entry panicked")
	}
	if FindRequestLog(dir, id) == "" {
		t.Fatal("the entry after the one that panicked was not written")
	}
}

func TestRequestLogWaitEndsWithItsContext(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	w := &LogWriter{}
	l := &RequestLog{Dir: t.TempDir(), All: true, Redact: protocol.NewRedactor(), Writer: w, Trim: func() { <-release }}
	t.Cleanup(func() {
		close(release)
		_ = w.Wait(context.Background())
	})
	l.write(logEntry("/v1/responses", newTrace().id, time.Now()))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := w.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait on a stuck writer returned %v, want the context's deadline", err)
	}
}
