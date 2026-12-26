package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type wsTraceCore struct {
	g      *Generation
	store  *usage.Store
	logDir string
	addr   string
}

func startWSTraceCore(t *testing.T) wsTraceCore {
	t.Helper()
	store, err := usage.Open(usage.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		return &events{evs: hello(llm.Request{})}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "a1"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	logDir := t.TempDir()
	g := &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: attempt, Usage: store,
		Requests: NewRequests(), RequestLog: &RequestLog{Dir: logDir, All: true, Redact: protocol.NewRedactor()}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewHandler(fixedSource{g}, nil)}
	go srv.Serve(ln)
	t.Cleanup(g.RequestLog.Wait)
	t.Cleanup(func() { srv.Close() })
	return wsTraceCore{g: g, store: store, logDir: logDir, addr: ln.Addr().String()}
}

func (c wsTraceCore) dial(t *testing.T, ctx context.Context) (*websocket.Conn, string) {
	t.Helper()
	conn, resp, err := websocket.Dial(ctx, "ws://"+c.addr+"/v1/responses", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer k"}}, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadLimit(-1)
	t.Cleanup(func() { conn.CloseNow() })
	return conn, resp.Header.Get(TraceHeader)
}

func sendTurn(t *testing.T, ctx context.Context, c *websocket.Conn, msg map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(msg)
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(data, &m)
		if m.Type == "response.completed" || m.Type == "error" {
			return string(data)
		}
	}
}

func TestAuditWebSocketTraceIDMatchesRequestLog(t *testing.T) {
	core := startWSTraceCore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, traceID := core.dial(t, ctx)
	sendTurn(t, ctx, c, map[string]any{"type": "response.create", "model": "gpt-test", "input": []any{}})
	files := logFilesOnceWritten(core.logDir, 1)
	if len(files) != 1 {
		t.Fatalf("request log files: %v", files)
	}
	if got := FindRequestLog(core.logDir, traceID); got == "" {
		t.Errorf("the trace ID the client saw (%s) finds no request log; the log file is %s", traceID, filepath.Base(files[0]))
	}
	for _, e := range core.store.Events(usage.Filter{}, 0, 10).Events {
		if e.ID == "" {
			t.Errorf("the websocket turn's usage event has an empty ID (HTTP requests carry the trace ID): %+v", e.ID)
		}
	}
}

func TestWebSocketTurnsCarryTheTraceTheClientSaw(t *testing.T) {
	core := startWSTraceCore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, traceID := core.dial(t, ctx)
	for range 3 {
		sendTurn(t, ctx, c, map[string]any{"type": "response.create", "model": "gpt-test", "input": []any{}})
	}
	files := logFilesOnceWritten(core.logDir, 3)
	if len(files) != 3 {
		t.Fatalf("three turns wrote %d request logs: %v", len(files), files)
	}
	for _, f := range files {
		if !strings.Contains(filepath.Base(f), traceID) {
			t.Errorf("request log %s is not named for the trace the client saw (%s)", filepath.Base(f), traceID)
		}
	}
	evs := core.store.Events(usage.Filter{}, 0, 10).Events
	if len(evs) != 3 {
		t.Fatalf("usage events: %d, want 3", len(evs))
	}
	for _, e := range evs {
		if e.ID != traceID || e.Account != "a1" {
			t.Errorf("usage event ID %q account %q, want %q a1", e.ID, e.Account, traceID)
		}
	}
}

func TestWebSocketRequestsListsTheTurnByTheClientsTrace(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	attempt := func(ctx context.Context, _ string, _ protocol.Account, _ llm.Request) route.Stream {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return &events{evs: hello(llm.Request{})}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "a1"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	g := &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: attempt, Requests: NewRequests()}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewHandler(fixedSource{g}, nil)}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	core := wsTraceCore{g: g, addr: ln.Addr().String()}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, traceID := core.dial(t, ctx)
	b, _ := json.Marshal(map[string]any{"type": "response.create", "model": "gpt-test", "input": []any{}})
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	<-started
	list := g.Requests.List()
	close(release)
	if len(list) != 1 || list[0].ID != traceID || list[0].Account != "a1" {
		t.Fatalf("running requests %+v, want one turn with ID %s on account a1", list, traceID)
	}
}

func TestWebSocketMergedConversationOverTheLimitIsRefused(t *testing.T) {
	t.Parallel()
	core := startWSTraceCore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, _ := core.dial(t, ctx)
	big := []any{map[string]any{"role": "user", "content": strings.Repeat("x", MaxRequestBody/2+1<<20)}}
	if got := sendTurn(t, ctx, c, map[string]any{"type": "response.create", "model": "gpt-test", "input": big}); isErrorMessage(got) {
		t.Fatalf("first turn: %s", got)
	}
	got := sendTurn(t, ctx, c, map[string]any{"type": "response.append", "input": big})
	if !strings.Contains(got, `"status":413`) || !strings.Contains(got, "larger than the request limit") {
		t.Fatalf("second turn merged past the limit answered %.300s", got)
	}
	if got := sendTurn(t, ctx, c, map[string]any{"type": "response.create", "model": "gpt-test", "input": []any{}}); isErrorMessage(got) {
		t.Fatalf("a new conversation on the same socket failed: %s", got)
	}
	if files := logFilesOnceWritten(core.logDir, 3); len(files) != 3 {
		t.Fatalf("request logs %v, want one per turn", files)
	}
}

func TestWebSocketReaderKeepsReadingWhileALargeTurnRuns(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{}, 2)
	attempt := func(ctx context.Context, _ string, _ protocol.Account, _ llm.Request) route.Stream {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return &events{evs: hello(llm.Request{})}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "a1"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	g := &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: attempt, Requests: NewRequests()}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewHandler(fixedSource{g}, nil)}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, _ := wsTraceCore{g: g, addr: ln.Addr().String()}.dial(t, ctx)
	send := func(msg map[string]any) {
		b, _ := json.Marshal(msg)
		if err := c.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	turn := func(size int) map[string]any {
		return map[string]any{"type": "response.create", "model": "gpt-test",
			"input": []any{map[string]any{"role": "user", "content": strings.Repeat("x", size)}}}
	}
	send(turn(13 << 20))
	<-started
	send(turn(12 << 20))
	send(map[string]any{"type": "response.interrupt"})
	read, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	_, data, err := c.Read(read)
	if err != nil {
		t.Fatalf("the socket stopped reading while a large turn ran and another waited: %v", err)
	}
	if !strings.Contains(string(data), "response.interrupt requires response_id") {
		t.Fatalf("answered %.300s, want the interrupt's own error", data)
	}
}

func TestWebSocketQueueHoldsAtMostTheBodyLimit(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &wsSocket{ctx: ctx, room: make(chan struct{}, 1)}
	if !s.waitRoom(MaxRequestBody) {
		t.Fatal("an empty queue refused a message at the limit")
	}
	admitted := make(chan bool, 1)
	go func() { admitted <- s.waitRoom(1) }()
	select {
	case <-admitted:
		t.Fatal("a second message was queued past the limit")
	case <-time.After(50 * time.Millisecond):
	}
	s.unqueue(MaxRequestBody)
	select {
	case ok := <-admitted:
		if !ok {
			t.Fatal("the waiting message was refused")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting message was not queued once there was room")
	}
	if q := s.queued.Load(); q != 1 {
		t.Fatalf("queued bytes %d, want 1", q)
	}
}

func logFilesOnceWritten(dir string, want int) []string {
	var files []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if files, _ = filepath.Glob(filepath.Join(dir, "*.log")); len(files) >= want {
			break
		}
	}
	return files
}

func isErrorMessage(msg string) bool {
	var m struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal([]byte(msg), &m)
	return m.Type == "error"
}
