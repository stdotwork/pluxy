//go:build unix

package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func piecesFake(mode string) {
	minor, ops := protocol.Minor, []string{protocol.OpAttach}
	switch mode {
	case "pieces-old":
		minor = protocol.UIMinor - 1
	case "pieces-noattach":
		ops = []string{protocol.OpGenerate}
	}
	exitWhenStdinCloses()
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult}, Info: &protocol.Info{
					ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor, Operations: ops}})
				conn.Close()
			case protocol.OpAttach:
				_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeAttachReady})
				piecesConn(conn)
			}
		}()
	}
}

func piecesConn(conn net.Conn) {
	var wmu sync.Mutex
	write := func(f protocol.AttachFrame) {
		wmu.Lock()
		defer wmu.Unlock()
		_ = protocol.WriteFrame(conn, f)
	}
	stat := func(id, data string) protocol.AttachFrame {
		return protocol.AttachFrame{Type: protocol.TypeUIDataResult, ID: id, Result: json.RawMessage(`{"shape":"stat","data":` + data + `}`)}
	}
	asked, _ := os.OpenFile("uidata.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	defer asked.Close()
	sent, _ := os.OpenFile("frames.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	defer sent.Close()
	frames := protocol.NewFrameReader(conn)
	for {
		var f protocol.AttachFrame
		if frames.Read(&f) != nil {
			return
		}
		if f.Type != protocol.TypeUIData {
			continue
		}
		fmt.Fprintln(asked, f.Piece)
		if b, err := json.Marshal(f); err == nil {
			fmt.Fprintf(sent, "%s\n", b)
		}
		result := func(raw string) {
			write(protocol.AttachFrame{Type: protocol.TypeUIDataResult, ID: f.ID, Result: json.RawMessage(raw)})
		}
		var params protocol.PieceParams
		_ = json.Unmarshal(f.Params, &params)
		switch f.Piece {
		case "stat":
			write(stat(f.ID, `{"value":3,"label":"for `+params.Account+`"}`))
		case "leak":
			write(stat(f.ID, `{"value":1,"label":"key `+listenSecret+`"}`))
		case "fail":
			write(protocol.AttachFrame{Type: protocol.TypeUIDataResult, ID: f.ID, Error: &llm.Error{Code: llm.CodeUpstream, Message: "upstream refused key " + listenSecret}})
		case "garbled":
			result(`[1]`)
		case "null":
			result(`null`)
		case "noshape":
			result(`{"data":{"value":1,"label":"x"}}`)
		case "nodata":
			result(`{"shape":"stat"}`)
		case "extra":
			result(`{"shape":"stat","data":{"value":1,"label":"x"},"note":"more"}`)
		case "unanswered":
			write(protocol.AttachFrame{Type: protocol.TypeUIDataResult, ID: f.ID})
		case "longfail":
			write(protocol.AttachFrame{Type: protocol.TypeUIDataResult, ID: f.ID, Error: &llm.Error{Code: llm.CodeUpstream,
				Message: strings.Repeat("a", 290) + listenSecret + strings.Repeat("b", 5000)}})
		case "twice":
			answer := stat(f.ID, `{"value":2,"label":"twice"}`)
			write(answer)
			write(answer)
			write(stat("c-unknown", `{"value":0,"label":"unasked"}`))
		case "slow":
			go func() {
				time.Sleep(300 * time.Millisecond)
				write(stat(f.ID, `{"value":4,"label":"slow"}`))
			}()
		}
	}
}

type piecesSetup struct {
	mode   string
	limit  time.Duration
	policy *Policy
	log    io.Writer
}

func startPieces(t *testing.T, s piecesSetup) (*Managed, string) {
	t.Helper()
	g, dir, err := preparePieces(t, s)
	if err != nil {
		t.Fatal(err)
	}
	return g, dir
}

func preparePieces(t *testing.T, s piecesSetup) (*Managed, string, error) {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(dir, "ext")); err != nil {
		t.Fatal(err)
	}
	var pieces []any
	for _, id := range []string{"leak", "fail", "garbled", "null", "noshape", "nodata", "extra", "unanswered", "longfail", "twice", "slow", "silent"} {
		pieces = append(pieces, map[string]any{"slot": "home.card", "id": id, "title": id, "shape": "stat"})
	}
	pieces = append(pieces,
		map[string]any{"slot": "account.detail", "id": "stat", "title": "Stat", "shape": "stat", "source": "program"},
		map[string]any{"slot": "usage.chart", "id": "pool", "title": "Pool", "shape": "meters", "source": "quota.pool"})
	m := map[string]any{"manifest_version": 2, "id": "hosttest/" + s.mode, "version": "0.0.0", "title": "Pieces", "summary": "Gives pieces.",
		"protocol": []int{protocol.Version}, "programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "ext"},
		"contributes": map[string]any{"pieces": pieces}}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if s.log == nil {
		s.log = io.Discard
	}
	policy := DefaultPolicy()
	if s.policy != nil {
		policy = *s.policy
	}
	g, err := Prepare(filepath.Join(dir, ManifestFile), 1, policy, Options{Log: s.log, uiDataLimit: s.limit,
		Settings: func(*Manifest) (Settings, error) {
			return Settings{Values: json.RawMessage(`{}`), Secrets: []string{listenSecret}}, nil
		}})
	if err != nil {
		return nil, dir, err
	}
	g.logf = t.Logf
	t.Cleanup(g.Stop)
	return g, dir, nil
}

func askedPieces(dir string) []string {
	b, _ := os.ReadFile(filepath.Join(dir, "uidata.log"))
	return strings.Fields(string(b))
}

func waitAsked(t *testing.T, dir string, n int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); len(askedPieces(dir)) < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the program was asked for %v, want %d pieces", askedPieces(dir), n)
		}
	}
}

func uiData(g *Managed, piece string, params protocol.PieceParams) (protocol.PieceReply, *llm.Error) {
	return g.UIData(context.Background(), piece, params)
}

func TestUIDataReturnsTheProgramsAnswer(t *testing.T) {
	g, _ := startPieces(t, piecesSetup{mode: "pieces"})
	reply, e := uiData(g, "stat", protocol.PieceParams{Account: "alpha"})
	if e != nil || reply.Shape != protocol.ShapeStat || string(reply.Data) != `{"value":3,"label":"for alpha"}` {
		t.Fatalf("stat: %+v %s, %v; want the program's stat for account alpha", reply, reply.Data, e)
	}
	if reply, e := uiData(g, "leak", protocol.PieceParams{}); e != nil || strings.Contains(string(reply.Data), listenSecret) || !strings.Contains(string(reply.Data), protocol.Redacted) {
		t.Errorf("a piece carrying the package's secret: %s, %v; want the secret redacted", reply.Data, e)
	}
	if _, e := uiData(g, "fail", protocol.PieceParams{}); e == nil || e.Code != llm.CodeUpstream || strings.Contains(e.Message, listenSecret) {
		t.Errorf("a failing piece: %+v; want the program's upstream error with the secret redacted", e)
	}
	if _, e := uiData(g, "garbled", protocol.PieceParams{}); e == nil || e.Code != llm.CodeExtensionProtocol {
		t.Errorf("a result that is not a piece reply: %+v; want extension_protocol", e)
	}
}

func TestUIDataTakesOnlyAResultOfShapeAndData(t *testing.T) {
	g, _ := startPieces(t, piecesSetup{mode: "pieces"})
	for _, piece := range []string{"null", "noshape", "nodata", "extra", "unanswered"} {
		if reply, e := uiData(g, piece, protocol.PieceParams{}); e == nil || e.Code != llm.CodeExtensionProtocol {
			t.Errorf("%s: %+v, %+v; want extension_protocol", piece, reply, e)
		}
	}
}

func TestUIDataCutsAndRedactsTheProgramsErrorMessage(t *testing.T) {
	g, _ := startPieces(t, piecesSetup{mode: "pieces"})
	_, e := uiData(g, "longfail", protocol.PieceParams{})
	if e == nil || e.Code != llm.CodeUpstream {
		t.Fatalf("longfail: %+v; want the program's upstream error", e)
	}
	if n := utf8.RuneCountInString(e.Message); n > protocol.MaxPieceDetail {
		t.Errorf("the message is %d characters, want at most %d", n, protocol.MaxPieceDetail)
	}
	if strings.Contains(e.Message, listenSecret[:8]) || !strings.HasPrefix(e.Message, strings.Repeat("a", 290)) {
		t.Errorf("the message %q; want its start kept and no piece of the secret", e.Message)
	}
}

func TestUIDataSendsParamsOnlyWhenTheSlotHasThem(t *testing.T) {
	g, dir := startPieces(t, piecesSetup{mode: "pieces"})
	if _, e := uiData(g, "stat", protocol.PieceParams{Account: "alpha"}); e != nil {
		t.Fatal(e)
	}
	if _, e := uiData(g, "leak", protocol.PieceParams{}); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "frames.log"))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := []string{`{"params":{"account":"alpha"},"piece":"stat","type":"ui.data"}`, `{"piece":"leak","type":"ui.data"}`}
	if len(lines) != len(want) {
		t.Fatalf("the program got %d frames, want %d:\n%s", len(lines), len(want), b)
	}
	for i, line := range lines {
		var f map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			t.Fatal(err)
		}
		if len(f["id"]) <= 2 {
			t.Errorf("frame %s has no id", line)
		}
		delete(f, "id")
		if got, _ := json.Marshal(f); string(got) != want[i] {
			t.Errorf("frame %d = %s, want %s with an id", i, got, want[i])
		}
	}
}

func TestAUIDataCallThatEndedWhileTheQueueWasFullSendsNothingLate(t *testing.T) {
	g, _ := startPieces(t, piecesSetup{mode: "pieces", limit: 100 * time.Millisecond})
	g.mu.Lock()
	ext := g.ext
	g.mu.Unlock()
	core, program := net.Pipe()
	a := newAttachment(ext, core)
	t.Cleanup(func() { a.close() })
	a.mu.Lock()
	for range maxQueuedFrames {
		a.enqueue(protocol.AttachFrame{Type: "test.filler"})
	}
	a.mu.Unlock()
	if _, e := a.uiData(context.Background(), "leak", protocol.PieceParams{}); e == nil || e.Code != llm.CodeUnavailable {
		t.Fatalf("a call whose frame could not be queued: %+v; want unavailable", e)
	}
	a.mu.Lock()
	a.queue, a.queued = nil, 0
	a.room.Broadcast()
	a.mu.Unlock()
	a.sendWait(protocol.AttachFrame{Type: "test.marker"})
	frames := protocol.NewFrameReader(program)
	for {
		var f protocol.AttachFrame
		if err := frames.Read(&f); err != nil {
			t.Fatal(err)
		}
		if f.Type == "test.marker" {
			break
		}
		t.Errorf("the program was sent a %s frame for piece %q: the ended call's frame went out late", f.Type, f.Piece)
	}
}

func TestUIDataPastTheCallersDeadlineIsUnavailable(t *testing.T) {
	g, _ := startPieces(t, piecesSetup{mode: "pieces"})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, e := g.UIData(ctx, "silent", protocol.PieceParams{})
	if e == nil || e.Code != llm.CodeUnavailable {
		t.Fatalf("a piece the program never answers, past the caller's deadline: %+v; want unavailable", e)
	}
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if _, e := g.UIData(ctx, "silent", protocol.PieceParams{}); e == nil || e.Code != llm.CodeCancelled {
		t.Errorf("a cancelled call: %+v; want cancelled", e)
	}
}

func TestUIDataIsOnlyForPiecesTheProgramGives(t *testing.T) {
	g, dir := startPieces(t, piecesSetup{mode: "pieces"})
	for _, id := range []string{"nope", "pool"} {
		if _, e := uiData(g, id, protocol.PieceParams{}); e == nil || e.Code != llm.CodeNotFound {
			t.Errorf("piece %s: %+v; want not_found", id, e)
		}
	}
	if asked := askedPieces(dir); len(asked) != 0 {
		t.Errorf("the program was asked for %v", asked)
	}
}

func TestUIDataPastItsTimeLimitIsUnavailable(t *testing.T) {
	g, _ := startPieces(t, piecesSetup{mode: "pieces", limit: 100 * time.Millisecond})
	start := time.Now()
	_, e := uiData(g, "silent", protocol.PieceParams{})
	if e == nil || e.Code != llm.CodeUnavailable || !strings.Contains(e.Message, "within 100ms") {
		t.Fatalf("a piece the program never answers: %+v; want unavailable naming the limit", e)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the call took %s", took)
	}
	if _, e := uiData(g, "stat", protocol.PieceParams{}); e != nil {
		t.Errorf("after a call passed its limit: %+v", e)
	}
}

func TestUIDataWaitersFailWhenTheAttachConnectionCloses(t *testing.T) {
	g, dir := startPieces(t, piecesSetup{mode: "pieces"})
	done := make(chan *llm.Error, 1)
	go func() {
		_, e := uiData(g, "silent", protocol.PieceParams{})
		done <- e
	}()
	waitAsked(t, dir, 1)
	g.Detach()
	select {
	case e := <-done:
		if e == nil || e.Code != llm.CodeUnavailable || !strings.Contains(e.Message, "closed") {
			t.Fatalf("a waiting call when the connection closed: %+v; want unavailable", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a waiting call did not end when the attach connection closed")
	}
}

func TestTheSeventeenthWaitingUIDataCallIsRateLimited(t *testing.T) {
	g, dir := startPieces(t, piecesSetup{mode: "pieces"})
	ended := make(chan *llm.Error, protocol.MaxPieceCallsWaiting)
	for range protocol.MaxPieceCallsWaiting {
		go func() {
			_, e := uiData(g, "silent", protocol.PieceParams{})
			ended <- e
		}()
	}
	waitAsked(t, dir, protocol.MaxPieceCallsWaiting)
	start := time.Now()
	if _, e := uiData(g, "stat", protocol.PieceParams{}); e == nil || e.Code != llm.CodeRateLimit {
		t.Fatalf("the 17th call while 16 wait: %+v; want rate_limit", e)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("the refusal took %s; want it at once", took)
	}
	if asked := askedPieces(dir); len(asked) != protocol.MaxPieceCallsWaiting {
		t.Errorf("the program was asked for %d pieces, want 16", len(asked))
	}
	g.Detach()
	for range protocol.MaxPieceCallsWaiting {
		if e := <-ended; e == nil || e.Code != llm.CodeUnavailable {
			t.Errorf("a waiting call after the connection closed: %+v", e)
		}
	}
}

func TestAnUnknownOrRepeatedUIDataAnswerIsSkippedAndLoggedOnce(t *testing.T) {
	log := &syncBuffer{}
	g, _ := startPieces(t, piecesSetup{mode: "pieces", log: log})
	reply, e := uiData(g, "twice", protocol.PieceParams{})
	if e != nil || string(reply.Data) != `{"value":2,"label":"twice"}` {
		t.Fatalf("twice: %s, %+v", reply.Data, e)
	}
	const note = "answered a ui.data call core is not waiting for"
	log.waitFor(t, note)
	if _, e := uiData(g, "stat", protocol.PieceParams{}); e != nil {
		t.Fatalf("after the stray answers: %+v", e)
	}
	if n := strings.Count(log.String(), note); n != 1 {
		t.Errorf("two stray answers were logged %d times, want once:\n%s", n, log.String())
	}
	if st := g.Status(); st.State != StateActive || st.Crashes != 0 {
		t.Errorf("after stray answers: %+v", st)
	}
}

func TestUIDataStartsAStoppedProgramAndKeepsItWhileItWaits(t *testing.T) {
	policy := DefaultPolicy()
	policy.IdleStop = 50 * time.Millisecond
	g, _ := startPieces(t, piecesSetup{mode: "pieces", policy: &policy})
	g.Park()
	if hasProgram(g) || g.State() != StateIdle {
		t.Fatalf("after Park: running %v, state %s", hasProgram(g), g.State())
	}
	reply, e := uiData(g, "slow", protocol.PieceParams{})
	if e != nil || string(reply.Data) != `{"value":4,"label":"slow"}` {
		t.Fatalf("a stopped program's slow piece: %s, %+v; want it started and kept running for the answer", reply.Data, e)
	}
}

func TestAProgramThatCannotServeItsPiecesIsRefusedAtItsCheck(t *testing.T) {
	for _, mode := range []string{"pieces-old", "pieces-noattach"} {
		t.Run(mode, func(t *testing.T) {
			g, dir, err := preparePieces(t, piecesSetup{mode: mode})
			if err == nil {
				g.Stop()
				t.Fatal("the package was accepted with a program that cannot serve its pieces")
			}
			for _, want := range []string{"hosttest/" + mode, "declares pieces whose data its program gives", `"attach"`, "protocol_minor 44"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error %q lacks %q", err, want)
				}
			}
			if asked := askedPieces(dir); len(asked) != 0 {
				t.Errorf("the program was asked for %v", asked)
			}
		})
	}
}
