package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/casefold"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type RequestLog struct {
	Dir           string
	All           bool
	ErrorMaxFiles int
	Redact        *protocol.Redactor
	Trim          func()

	Writer *LogWriter

	mu sync.Mutex
}

type LogWriter struct {
	mu       sync.Mutex
	queue    []queuedLog
	draining bool
	queued   uint64
	settled  uint64
	moved    chan struct{}
	room     chan struct{}
}

type queuedLog struct {
	log   *RequestLog
	entry *requestEntry
}

const requestLogQueue = 64

const (
	loggedHead      = 256 << 10
	loggedTail      = 768 << 10
	errorLoggedHead = 32 << 10
	errorLoggedTail = 96 << 10
)

type capture struct {
	mu        sync.Mutex
	prefix    [][]byte
	head      []byte
	tail      []byte
	at        int
	written   int64
	headLimit int
	tailLimit int
	redact    *protocol.Redactor
}

func (l *RequestLog) newCapture() *capture {
	if l.All {
		return &capture{headLimit: loggedHead, tailLimit: loggedTail, redact: l.Redact}
	}
	return &capture{headLimit: errorLoggedHead, tailLimit: errorLoggedTail, redact: l.Redact}
}

func (l *RequestLog) cut(body []byte) []byte {
	c := l.newCapture()
	if len(body) <= c.headLimit+c.tailLimit {
		return body
	}
	_, _ = c.Write(body)
	return c.bytes()
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(p)
	if c.written < int64(c.headLimit) {
		room := c.headLimit - int(c.written)
		k := min(room, n)
		c.appendHead(p[:k], room)
		p = p[k:]
	}
	c.written += int64(n)
	for len(p) > 0 {
		if len(c.tail) < c.tailLimit {
			k := min(c.tailLimit-len(c.tail), len(p))
			c.tail = append(c.tail, p[:k]...)
			p = p[k:]
			continue
		}
		k := copy(c.tail[c.at:], p)
		c.at = (c.at + k) % c.tailLimit
		p = p[k:]
	}
	return n, nil
}

func (c *capture) appendHead(p []byte, room int) {
	const minBlock = 2 << 10
	if cap(c.head) >= minBlock && len(p) > cap(c.head)-len(c.head) {
		n := copy(c.head[len(c.head):cap(c.head)], p)
		c.prefix = append(c.prefix, c.head[:cap(c.head)])
		p = p[n:]
		next := min(2*cap(c.head), 8<<10)
		c.head = make([]byte, 0, min(room-n, max(next, len(p))))
	}
	c.head = append(c.head, p...)
}

func (c *capture) bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	skipped := c.written - int64(c.headLimit+c.tailLimit)
	if skipped <= 0 {
		out := slices.Grow([]byte(nil), int(c.written))
		for _, block := range c.prefix {
			out = append(out, block...)
		}
		out = append(out, c.head...)
		out = append(out, c.tail[c.at:]...)
		return append(out, c.tail[:c.at]...)
	}
	first := c.head
	if len(c.prefix) > 0 {
		first = slices.Concat(append(c.prefix, first)...)
	}
	tail := slices.Concat(c.tail[c.at:], c.tail[:c.at])
	head, end := trimGap(c.redact, string(first), string(tail))
	skipped += int64(len(first) - len(head) + len(tail) - len(end))
	return fmt.Appendf([]byte(head), "\n[... %d bytes not logged ...]\n%s", skipped, end)
}

type recorder struct {
	http.ResponseWriter
	status int
	header http.Header
	body   *capture
}

func (w *recorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
		w.header = w.ResponseWriter.Header().Clone()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *recorder) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	_, _ = w.body.Write(p)
	return w.ResponseWriter.Write(p)
}

func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type requestEntry struct {
	at         time.Time
	method     string
	url        *url.URL
	client     netip.Addr
	headers    http.Header
	body       []byte
	bodyCut    bool
	trace      *trace
	status     int
	rHeaders   http.Header
	reply      *capture
	replyTitle string
	panicked   bool
}

func (e *requestEntry) needsErrorLog() bool {
	reached := e.trace != nil && e.trace.attempts > 0
	return e.panicked || reached && (e.status >= 400 || e.trace.failed)
}

func (l *RequestLog) write(e *requestEntry) {
	if l == nil || !l.All && !e.needsErrorLog() {
		return
	}
	e.body, e.bodyCut = l.cut(e.body), true
	l.writer().add(l, e)
}

func (l *RequestLog) writer() *LogWriter {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.Writer == nil {
		l.Writer = &LogWriter{}
	}
	return l.Writer
}

func (l *RequestLog) Wait() {
	if l != nil {
		_ = l.writer().Wait(context.Background())
	}
}

func (w *LogWriter) add(l *RequestLog, e *requestEntry) {
	w.slots() <- struct{}{}
	w.mu.Lock()
	w.queue = append(w.queue, queuedLog{l, e})
	w.queued++
	if !w.draining {
		w.draining = true
		go w.drain()
	}
	w.mu.Unlock()
}

func (w *LogWriter) slots() chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.room == nil {
		w.room = make(chan struct{}, requestLogQueue)
	}
	return w.room
}

func (w *LogWriter) settledMoved() chan struct{} {
	if w.moved == nil {
		w.moved = make(chan struct{})
	}
	return w.moved
}

func (w *LogWriter) drain() {
	for {
		w.mu.Lock()
		batch := w.queue
		w.queue = nil
		if len(batch) == 0 {
			w.draining = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
		for _, q := range batch {
			survive("writing a request log", func() { q.log.store(q.entry) })
			<-w.room
		}
		var errorsOnly *RequestLog
		for _, q := range batch {
			if !q.log.All {
				errorsOnly = q.log
			}
		}
		if errorsOnly != nil {
			survive("capping the error logs", errorsOnly.keepNewestErrors)
		}
		if newest := batch[len(batch)-1].log; newest.Trim != nil {
			survive("trimming the logs folder", newest.Trim)
		}
		w.mu.Lock()
		w.settled += uint64(len(batch))
		if w.moved != nil {
			close(w.moved)
			w.moved = nil
		}
		w.mu.Unlock()
	}
}

func survive(what string, f func()) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("request log: %s panicked, so it was skipped: %v\n%s", what, v, debug.Stack())
		}
	}()
	f()
}

func (w *LogWriter) Wait(ctx context.Context) error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	target := w.queued
	for w.settled < target {
		moved := w.settledMoved()
		w.mu.Unlock()
		select {
		case <-moved:
		case <-ctx.Done():
			return ctx.Err()
		}
		w.mu.Lock()
	}
	w.mu.Unlock()
	return nil
}

const maxLogNameTries = 100

func (l *RequestLog) store(e *requestEntry) {
	root, err := private.Dir{Path: l.Dir}.OpenRoot(true)
	if err != nil {
		log.Printf("request log: %v", err)
		return
	}
	defer root.Close()
	data := l.format(e)
	for n := range maxLogNameTries {
		name := logFileName(e.url.Path, e.at, e.trace.id, n)
		if !l.All {
			name = "error-" + name
		}
		err = private.Write(root, l.Dir, ".writing-", name, data, private.WriteOptions{NoReplace: true, NoSync: true})
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		log.Printf("request log: %v", err)
	}
}

const maxLogNamePath = 100

func logFileName(path string, at time.Time, id string, n int) string {
	suffix := ""
	if n > 0 {
		suffix = "-" + strconv.Itoa(n)
	}
	var b strings.Builder
	for _, r := range strings.Trim(path, "/") {
		if b.Len() >= maxLogNamePath-len(suffix) {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return fmt.Sprintf("%s%s-%s-%s.log", b.String(), suffix, at.Format("2006-01-02T150405"), id)
}

func (l *RequestLog) keepNewestErrors() {
	if l.ErrorMaxFiles <= 0 {
		return
	}
	files, err := ErrorLogs(l.Dir)
	if err != nil {
		return
	}
	for _, f := range files[min(l.ErrorMaxFiles, len(files)):] {
		_ = os.Remove(filepath.Join(l.Dir, f.Name))
	}
}

type LogFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

func ErrorLogs(dir string) ([]LogFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []LogFile{}, nil
		}
		return nil, err
	}
	files := []LogFile{}
	mod := map[string]time.Time{}
	for _, e := range entries {
		if !e.Type().IsRegular() || !IsErrorLogName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, LogFile{Name: e.Name(), Size: info.Size(), Modified: info.ModTime().Unix()})
		mod[e.Name()] = info.ModTime()
	}
	slices.SortFunc(files, func(a, b LogFile) int {
		if c := mod[b.Name].Compare(mod[a.Name]); c != 0 {
			return c
		}
		return strings.Compare(b.Name, a.Name)
	})
	return files, nil
}

var requestLogName = regexp.MustCompile(`^(error-)?[A-Za-z0-9._-]{0,100}-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{6}-([0-9]{14}-[0-9a-f]{16})\.log$`)

func IsErrorLogName(name string) bool {
	m := requestLogName.FindStringSubmatch(name)
	return m != nil && m[1] != ""
}

func FindRequestLog(dir, id string) string {
	if !traceID.MatchString(id) {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var best string
	var bestMod time.Time
	for _, e := range entries {
		m := requestLogName.FindStringSubmatch(e.Name())
		if !e.Type().IsRegular() || m == nil || m[2] != id {
			continue
		}
		info, err := e.Info()
		if err == nil && (best == "" || info.ModTime().After(bestMod)) {
			best, bestMod = e.Name(), info.ModTime()
		}
	}
	return best
}

var traceID = regexp.MustCompile(`^[0-9]{14}-[0-9a-f]{16}$`)

func IsTraceID(id string) bool { return traceID.MatchString(id) }

func sensitiveName(name string) bool {
	n := casefold.String(name)
	for _, s := range []string{"authorization", "api-key", "apikey", "api_key", "token", "secret", "cookie", "password"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	if n == "upload_id" || n == "x-goog-upload-url" {
		return true
	}
	return n == "key"
}

func secretLogName(name string) bool {
	return sensitiveName(name) || protocol.SecretName(name)
}

func secretLogQueryName(name string) bool {
	return sensitiveName(name) || protocol.SecretQueryName(name)
}

func maskValue(name, v string) string {
	if scheme, _, ok := strings.Cut(v, " "); ok && strings.Contains(strings.ToLower(name), "authorization") && scheme != "" {
		return scheme + " " + protocol.Redacted
	}
	return protocol.Redacted
}

func writeHeaders(b *bytes.Buffer, h http.Header) {
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range h {
			if !yield(k) {
				return
			}
		}
	}) {
		for _, v := range h[name] {
			if secretLogName(name) {
				v = maskValue(name, v)
			}
			fmt.Fprintf(b, "%s: %s\n", name, v)
		}
	}
}

func (l *RequestLog) format(e *requestEntry) []byte {
	u := *e.url
	if q := u.Query(); len(q) > 0 {
		for k := range q {
			if secretLogQueryName(k) {
				q[k] = []string{protocol.Redacted}
			}
		}
		u.RawQuery = q.Encode()
	}
	var b bytes.Buffer
	b.WriteString("=== REQUEST INFO ===\n")
	fmt.Fprintf(&b, "URL: %s\nMethod: %s\nTimestamp: %s\n", u.RequestURI(), e.method, e.at.Format(time.RFC3339Nano))
	if e.client.IsValid() {
		fmt.Fprintf(&b, "Client IP: %s\n", e.client)
	}
	if e.trace != nil {
		fmt.Fprintf(&b, "Trace ID: %s\n", e.trace.id)
		if e.trace.account != "" {
			fmt.Fprintf(&b, "Account: %s\n", e.trace.account)
		}
	}
	b.WriteString("\n=== HEADERS ===\n")
	writeHeaders(&b, e.headers)
	b.WriteString("\n=== REQUEST BODY ===\n")
	body := e.body
	if !e.bodyCut {
		body = l.cut(body)
	}
	b.Write(body)
	b.WriteString("\n\n")
	if e.trace != nil {
		e.trace.upstream.write(&b)
	}
	fmt.Fprintf(&b, "=== %s ===\n", e.replyTitle)
	if e.status != 0 {
		fmt.Fprintf(&b, "Status: %d\n", e.status)
	}
	writeHeaders(&b, e.rHeaders)
	b.WriteString("\n")
	if e.reply != nil {
		b.Write(e.reply.bytes())
	}
	b.WriteString("\n")
	return []byte(l.Redact.String(b.String()))
}

func keepBody(r *http.Request, body []byte) {
	if t := traceOf(r); t != nil {
		t.body = body
	}
}

func logged(w http.ResponseWriter, r *http.Request, g *Generation, h func(w http.ResponseWriter, r *http.Request)) {
	if g.RequestLog == nil {
		h(w, r)
		return
	}
	at := time.Now()
	r, t := requestTrace(r)
	if g.RequestLog.All {
		r = r.WithContext(t.captureUpstream(r.Context(), g.RequestLog.Redact))
	}
	rec := &recorder{ResponseWriter: w, body: g.RequestLog.newCapture()}
	finished := false
	defer func() {
		g.RequestLog.write(&requestEntry{at: at, method: r.Method, url: r.URL, client: ClientIP(r), headers: r.Header, body: t.body, trace: t,
			status: rec.status, rHeaders: rec.header, reply: rec.body, replyTitle: "RESPONSE", panicked: !finished})
	}()
	h(rec, r)
	finished = true
}

func requestTrace(r *http.Request) (*http.Request, *trace) {
	if t := traceOf(r); t != nil {
		return r, t
	}
	t := newTrace()
	if s := accessStateOf(r); s != nil {
		s.trace = t
	}
	return withTrace(r, t), t
}
