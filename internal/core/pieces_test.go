package core

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	guardPackage  = "acme/guard"
	guardManifest = `{"manifest_version": 2, "id": "acme/guard", "version": "1.0.0", "title": "Acme guard", "summary": "Hides keys.",
	"contributes": {"rules": [{"id": "mask", "phase": "request", "match": "sk-planted-[0-9]{10}", "replace": "[removed]", "on_error": "pass"}],
	"pieces": [
		{"slot": "home.card", "id": "removed-today", "title": "Acme guard", "shape": "stat", "source": "counter", "counter": "rule_matches", "label": "keys removed today"},
		{"slot": "extension.detail", "id": "removed-week", "title": "Removed this week", "shape": "chart", "source": "counter", "counter": "rule_matches"}]}}`
	quotaManifest = `{"manifest_version": 2, "id": "acme/quota", "version": "1.0.0", "title": "Acme quota", "summary": "Shows quota.",
	"contributes": {"pieces": [
		{"slot": "account.detail", "id": "left", "title": "Quota left", "shape": "meters", "source": "quota.account"},
		{"slot": "home.card", "id": "pool", "title": "Pooled quota", "shape": "meters", "source": "quota.pool"}]}}`
	livePackage = "coretest/pieces"
	silentPiece = "silent"
)

func packageFolder(t *testing.T, manifest string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func installFolder(t *testing.T, c *Core, folder string, replace bool) {
	t.Helper()
	if _, err := c.Install(context.Background(), InstallRequest{Source: &packages.Source{Kind: packages.SourceFolder, Path: folder}, AllowUnverified: true, Enable: true, Replace: replace}); err != nil {
		t.Fatal(err)
	}
}

func readPiecesReply(t *testing.T, c *Core, query string) management.PiecesReply {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, "/pieces?"+query, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /pieces?%s: %d %s", query, rec.Code, rec.Body)
	}
	var reply management.PiecesReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

func readOnePiece(t *testing.T, c *Core, pkg, piece, query string) management.Piece {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, management.PiecePath(pkg, piece)+"?"+query, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET piece %s %s: %d %s", pkg, piece, rec.Code, rec.Body)
	}
	var p management.Piece
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func corePieceData[T any](t *testing.T, p management.Piece) T {
	t.Helper()
	if p.Bad != "" || p.Error != nil || p.Data == nil {
		t.Fatalf("piece %s/%s is not good data: %+v", p.Package, p.ID, p)
	}
	if err := protocol.CheckPiece(p.Shape, p.Data); err != nil {
		t.Fatalf("piece %s/%s: core computed data that is not a %s: %v: %s", p.Package, p.ID, p.Shape, err, p.Data)
	}
	var v T
	if err := json.Unmarshal(p.Data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPiecesRouteRefusesQueriesItCannotAnswer(t *testing.T) {
	r := startEchoCore(t, nil)
	installFolder(t, r.core, packageFolder(t, quotaManifest), false)
	cases := []struct {
		target string
		status int
		code   string
	}{
		{"/pieces", 400, "invalid_request"},
		{"/pieces?slot=", 400, "invalid_request"},
		{"/pieces?slot=home.cards", 400, "invalid_request"},
		{"/pieces?slot=home.card&color=red", 400, "invalid_request"},
		{"/pieces?slot=home.card&slot=usage.chart", 400, "invalid_request"},
		{"/pieces?slot=tray", 200, ""},
		{"/pieces?slot=tray&account=a", 400, "invalid_request"},
		{"/pieces?slot=home.card&account=a", 400, "invalid_request"},
		{"/pieces?slot=home.card&request=r-1", 400, "invalid_request"},
		{"/pieces?slot=account.detail", 400, "invalid_request"},
		{"/pieces?slot=account.detail&request=r-1&account=a", 400, "invalid_request"},
		{"/pieces?slot=request.detail", 400, "invalid_request"},
		{"/pieces?slot=home.card&package=acme", 400, "invalid_request"},
		{"/pieces?slot=account.detail&account=nobody", 404, "not_found"},
		{"/pieces?slot=account.detail&account=a", 200, ""},
		{"/pieces?slot=request.detail&request=r-1", 400, "invalid_request"},
		{"/pieces?slot=request.detail&request=20261202093000-0123456789abcdef", 200, ""},
		{"/pieces?slot=request.detail&request=20261202093000-0123456789abcdef0", 400, "invalid_request"},
		{"/pieces?slot=request.detail&request=" + strings.Repeat("a", 4096), 400, "invalid_request"},
		{"/pieces?slot=routing.strategy", 200, ""},
		{"/pieces?slot=usage.chart&package=acme/none", 200, ""},
		{"/extensions/acme/none/pieces/left?account=a", 404, "not_found"},
		{"/extensions/acme/quota/pieces/nope", 404, "not_found"},
		{"/extensions/acme/quota/pieces/left", 400, "invalid_request"},
		{"/extensions/acme/quota/pieces/left?account=nobody", 404, "not_found"},
		{"/extensions/acme/quota/pieces/left?account=a&slot=home.card", 400, "invalid_request"},
		{"/extensions/acme/quota/pieces/pool?account=a", 400, "invalid_request"},
		{"/extensions/acme/quota/pieces/left?account=a", 200, ""},
	}
	for _, tc := range cases {
		rec := manageCall(t, r.core.Management(), http.MethodGet, tc.target, "")
		if rec.Code != tc.status {
			t.Errorf("GET %s: %d %s, want %d", tc.target, rec.Code, rec.Body, tc.status)
			continue
		}
		if tc.code != "" {
			if got := errorCodeOf(t, rec); got != tc.code {
				t.Errorf("GET %s: code %q, want %q", tc.target, got, tc.code)
			}
		}
	}
	if rec := manageCall(t, r.core.Management(), http.MethodGet, "/pieces", ""); !strings.Contains(rec.Body.String(), "slot is required") {
		t.Errorf("GET /pieces says %s, want that slot is required", rec.Body)
	}
	if got := readPiecesReply(t, r.core, "slot=routing.strategy"); got.Slot != "routing.strategy" || got.Pieces == nil || len(got.Pieces) != 0 || got.Suggestions == nil {
		t.Errorf("routing.strategy = %+v, want empty lists", got)
	}
}

func TestPiecesComeByPackageThenInManifestOrder(t *testing.T) {
	c := startEventsCore(t)
	piece := func(id string) string {
		return `{"slot": "home.card", "id": "` + id + `", "title": "Count ` + id + `", "shape": "stat", "source": "counter", "counter": "rule_matches"}`
	}
	manifest := func(id string, pieces ...string) string {
		return `{"manifest_version": 2, "id": "` + id + `", "version": "1.0.0", "title": "T", "summary": "S.",
		"contributes": {"rules": [{"id": "mask", "phase": "request", "match": "sk-x-[0-9]{10}", "replace": "[x]", "on_error": "pass"}],
		"pieces": [` + strings.Join(pieces, ",") + `]}}`
	}
	installFolder(t, c, packageFolder(t, manifest("acme/zeta", piece("second"), piece("first"))), false)
	installFolder(t, c, packageFolder(t, manifest("acme/alpha", piece("only"))), false)
	var got []string
	for _, p := range readPiecesReply(t, c, "slot=home.card").Pieces {
		got = append(got, p.Package+" "+p.ID)
	}
	if want := []string{"acme/alpha only", "acme/zeta second", "acme/zeta first"}; !reflect.DeepEqual(got, want) {
		t.Errorf("pieces in order %q, want %q", got, want)
	}
	if got := readPiecesReply(t, c, "slot=home.card&package=acme/zeta").Pieces; len(got) != 2 || got[0].ID != "second" {
		t.Errorf("package=acme/zeta gave %+v, want its two pieces", got)
	}
	if _, err := c.SetEnabled("acme/zeta", false); err != nil {
		t.Fatal(err)
	}
	if got := readPiecesReply(t, c, "slot=home.card").Pieces; len(got) != 1 || got[0].Package != "acme/alpha" {
		t.Errorf("with acme/zeta turned off the slot shows %+v, want acme/alpha's piece only", got)
	}
}

func TestCounterPiecesShowTodayAndTheLastSevenDays(t *testing.T) {
	r := startEchoCore(t, nil)
	installFolder(t, r.core, packageFolder(t, guardManifest), false)
	before := readPiecesReply(t, r.core, "slot=home.card")
	if len(before.Pieces) != 1 {
		t.Fatalf("home.card = %+v", before)
	}
	if got := corePieceData[protocol.Stat](t, before.Pieces[0]); got.Value != 0 || got.Label != "keys removed today" {
		t.Errorf("before any request the stat is %+v", got)
	}
	r.chat()
	r.chat()
	p := readPiecesReply(t, r.core, "slot=home.card").Pieces[0]
	if p.Package != guardPackage || p.PackageTitle != "Acme guard" || p.ID != "removed-today" || p.Title != "Acme guard" || p.Shape != "stat" || p.Source != "counter" || p.RefreshSeconds != 60 || p.FetchedAt.IsZero() {
		t.Errorf("the entry is %+v", p)
	}
	if got := corePieceData[protocol.Stat](t, p); got.Value != 2 || got.Label != "keys removed today" {
		t.Errorf("after two requests with a key the stat is %+v, want 2 keys removed today", got)
	}
	week := readPiecesReply(t, r.core, "slot=extension.detail").Pieces
	if len(week) != 1 {
		t.Fatalf("extension.detail = %+v", week)
	}
	chart := corePieceData[protocol.Chart](t, week[0])
	now := time.Now()
	y, m, d := now.Date()
	if chart.Kind != "bar" || len(chart.Series) != 1 || chart.Series[0].Label != "Removed this week" || len(chart.Series[0].Points) != 7 {
		t.Fatalf("the chart is %+v", chart)
	}
	for i, pt := range chart.Series[0].Points {
		day := time.Date(y, m, d-6+i, 0, 0, 0, 0, time.Local)
		want := 0.0
		if i == 6 {
			want = 2
		}
		if pt[0] != float64(day.Unix()) || pt[1] != want {
			t.Errorf("point %d = %v, want [%d %v] (%s)", i, pt, day.Unix(), want, day)
		}
	}
}

func TestQuotaPiecesShowTheLastReadings(t *testing.T) {
	r := startEchoCore(t, func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		for _, id := range []string{"b", "c"} {
			ext["accounts"] = append(ext["accounts"].([]any), map[string]any{"id": id, "models": []string{"m"}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-" + id + "123456789"}})
		}
	})
	installFolder(t, r.core, packageFolder(t, quotaManifest), false)
	num := func(v float64) *float64 { return &v }
	soon, later := time.Now().Add(time.Hour).Unix(), time.Now().Add(3*time.Hour).Unix()
	r.core.state.NoteQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{
		{ID: "five_hour", Label: "5 hours", UsedPercent: num(30), ResetsAt: later},
		{ID: "credits", Used: num(25), Limit: num(100), Unit: "credits"},
		{ID: "weekly", Unlimited: true},
	}}, time.Now(), time.Now())
	r.core.state.NoteQuota("b", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", Label: "5 hours", UsedPercent: num(50), ResetsAt: soon}}}, time.Now(), time.Now())

	meters := corePieceData[protocol.Meters](t, readOnePiece(t, r.core, "acme/quota", "left", "account=a"))
	want := []protocol.Meter{
		{Label: "5 hours", UsedPercent: num(30), ResetsAt: later},
		{Label: "credits", Used: num(25), Limit: num(100), Unit: "credits"},
	}
	if !reflect.DeepEqual(meters.Items, want) {
		t.Errorf("account a's meters = %s, want %s", mustJSON(t, meters.Items), mustJSON(t, want))
	}
	if got := corePieceData[protocol.Meters](t, readPiecesReply(t, r.core, "slot=account.detail&account=c").Pieces[0]); got.Items == nil || len(got.Items) != 0 {
		t.Errorf("an account with no reading has meters %+v, want none", got)
	}

	pool := corePieceData[protocol.Meters](t, readPiecesReply(t, r.core, "slot=home.card").Pieces[0])
	wantPool := []protocol.Meter{
		{Label: "Echo · 5 hours", UsedPercent: num(40), ResetsAt: soon},
		{Label: "Echo · credits", UsedPercent: num(25)},
	}
	if !reflect.DeepEqual(pool.Items, wantPool) {
		t.Errorf("the pool = %s, want %s", mustJSON(t, pool.Items), mustJSON(t, wantPool))
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type fakePieces struct {
	mu      sync.Mutex
	calls   map[string]int
	answers map[string]func() (protocol.PieceReply, *llm.Error)
	hold    chan struct{}
	entered chan struct{}
}

func newFakePieces() *fakePieces {
	return &fakePieces{calls: map[string]int{}, answers: map[string]func() (protocol.PieceReply, *llm.Error){}}
}

func (f *fakePieces) data(ctx context.Context, g *host.Managed, piece string, params protocol.PieceParams) (protocol.PieceReply, *llm.Error) {
	f.mu.Lock()
	f.calls[piece]++
	answer, hold, entered := f.answers[piece], f.hold, f.entered
	f.mu.Unlock()
	if hold != nil {
		entered <- struct{}{}
		<-hold
	}
	return answer()
}

func (f *fakePieces) answer(piece string, a func() (protocol.PieceReply, *llm.Error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[piece] = a
}

func (f *fakePieces) count(piece string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[piece]
}

func stat(value float64) func() (protocol.PieceReply, *llm.Error) {
	return func() (protocol.PieceReply, *llm.Error) {
		return protocol.PieceReply{Shape: "stat", Data: json.RawMessage(`{"value":` + strconv.FormatFloat(value, 'f', -1, 64) + `,"label":"live"}`)}, nil
	}
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func livePieces(summary string) map[string]any {
	piece := func(id string, refresh int) map[string]any {
		return map[string]any{"slot": "home.card", "id": id, "title": "Piece " + id, "shape": "stat", "refresh_seconds": refresh}
	}
	return map[string]any{"id": livePackage, "title": "Live pieces", "summary": summary,
		"contributes": map[string]any{"pieces": []any{piece("live", 60), piece("shape", 5), piece("broken", 5), piece("flaky", 60)}}}
}

func startLivePieces(t *testing.T) (*stoppable, *fakePieces, *testClock) {
	t.Helper()
	path, _ := hostCoreConfig(t)
	c := startHostCore(t, path)
	installProgram(t, c.Core, programPackageWith(t, livePieces("Serves pieces.")))
	f := newFakePieces()
	f.answer("live", stat(7))
	f.answer("shape", func() (protocol.PieceReply, *llm.Error) {
		return protocol.PieceReply{Shape: "chart", Data: json.RawMessage(`{"kind":"bar","unit":"","series":[{"label":"x","points":[]}]}`)}, nil
	})
	f.answer("broken", func() (protocol.PieceReply, *llm.Error) {
		return protocol.PieceReply{Shape: "stat", Data: json.RawMessage(`{"value":1}`)}, nil
	})
	f.answer("flaky", stat(3))
	c.pieceData = f.data
	clk := &testClock{t: time.Now()}
	c.pieces.now = clk.now
	return c, f, clk
}

func TestProgramPiecesAreJoinedCachedAndChecked(t *testing.T) {
	var logged bytes.Buffer
	var logMu sync.Mutex
	log.SetOutput(writerFunc(func(p []byte) (int, error) { logMu.Lock(); defer logMu.Unlock(); return logged.Write(p) }))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	c, f, clk := startLivePieces(t)

	f.mu.Lock()
	f.hold, f.entered = make(chan struct{}), make(chan struct{}, 8)
	f.mu.Unlock()
	var wg sync.WaitGroup
	got := make([]management.Piece, 5)
	for i := range got {
		wg.Go(func() { got[i] = readOnePiece(t, c.Core, livePackage, "live", "") })
	}
	<-f.entered
	time.Sleep(200 * time.Millisecond)
	f.mu.Lock()
	close(f.hold)
	f.hold = nil
	f.mu.Unlock()
	wg.Wait()
	for i, p := range got {
		if string(p.Data) != `{"value":7,"label":"live"}` || p.Error != nil || p.Bad != "" {
			t.Errorf("read %d = %+v", i, p)
		}
	}
	if n := f.count("live"); n != 1 {
		t.Fatalf("5 reads at once asked the program %d times, want 1", n)
	}

	pieces := readPiecesReply(t, c.Core, "slot=home.card").Pieces
	if len(pieces) != 4 || pieces[0].ID != "live" || pieces[1].ID != "shape" || pieces[2].ID != "broken" || pieces[3].ID != "flaky" {
		t.Fatalf("home.card = %+v", pieces)
	}
	if n := f.count("live"); n != 1 {
		t.Errorf("a read within refresh_seconds asked the program again (%d calls)", n)
	}
	if p := pieces[1]; p.Bad == "" || !strings.Contains(p.Bad, "chart") || p.Data != nil || p.Error != nil {
		t.Errorf("a piece that answered in another shape = %+v, want bad data", p)
	}
	if p := pieces[2]; p.Bad == "" || !strings.Contains(p.Bad, "label") || p.Data != nil || p.Error != nil {
		t.Errorf("a piece whose data fails the shape's check = %+v, want bad data", p)
	}
	if p := pieces[3]; string(p.Data) != `{"value":3,"label":"live"}` || p.Stale || p.Error != nil {
		t.Errorf("flaky = %+v", p)
	}

	f.answer("flaky", func() (protocol.PieceReply, *llm.Error) {
		return protocol.PieceReply{}, &llm.Error{Code: llm.CodeUnavailable, Message: "the upstream is down"}
	})
	clk.advance(61 * time.Second)
	p := readOnePiece(t, c.Core, livePackage, "flaky", "")
	if p.Error == nil || p.Error.Code != llm.CodeUnavailable || p.Error.Message != "the upstream is down" || !p.Stale || string(p.Data) != `{"value":3,"label":"live"}` {
		t.Errorf("after the program failed the piece is %+v, want the error with the last good data, stale", p)
	}
	calls := f.count("flaky")
	clk.advance(4 * time.Second)
	readOnePiece(t, c.Core, livePackage, "flaky", "")
	if n := f.count("flaky"); n != calls {
		t.Errorf("an error was asked again after 4 s (%d calls, want %d)", n, calls)
	}
	clk.advance(2 * time.Second)
	readOnePiece(t, c.Core, livePackage, "flaky", "")
	if n := f.count("flaky"); n != calls+1 {
		t.Errorf("an error was not asked again after 6 s (%d calls, want %d)", n, calls+1)
	}

	readOnePiece(t, c.Core, livePackage, "shape", "")
	if n := f.count("shape"); n != 2 {
		t.Errorf("the shape piece was asked %d times, want 2", n)
	}
	logMu.Lock()
	defer logMu.Unlock()
	if n := strings.Count(logged.String(), "piece shape sent bad data"); n != 1 {
		t.Errorf("the bad data was logged %d times, want once:\n%s", n, logged.String())
	}
}

type writerFunc func(p []byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

func TestProgramPieceCacheIsDroppedWhenThePackageChanges(t *testing.T) {
	c, f, _ := startLivePieces(t)
	readOnePiece(t, c.Core, livePackage, "live", "")
	readOnePiece(t, c.Core, livePackage, "live", "")
	if n := f.count("live"); n != 1 {
		t.Fatalf("%d calls, want 1", n)
	}
	installFolder(t, c.Core, programPackageWith(t, livePieces("Serves other pieces.")), true)
	readOnePiece(t, c.Core, livePackage, "live", "")
	if n := f.count("live"); n != 2 {
		t.Errorf("after the package's files changed the piece was read from the old cache (%d calls, want 2)", n)
	}
	c.pieces.mu.Lock()
	defer c.pieces.mu.Unlock()
	fp := c.cur.Load().pieces[0].fingerprint
	for k := range c.pieces.entries {
		if k.fingerprint != fp {
			t.Errorf("the cache still holds %+v of the old files", k)
		}
	}
}

func TestAProgramPieceCarriesTheErrorOfItsProgram(t *testing.T) {
	path, _ := hostCoreConfig(t)
	c := startHostCore(t, path)
	installProgram(t, c.Core, programPackageWith(t, livePieces("Serves pieces.")))
	p := readOnePiece(t, c.Core, livePackage, "live", "")
	if p.Error == nil || p.Error.Code != llm.CodeNotFound || !strings.Contains(p.Error.Message, `no piece "live"`) || p.Data != nil || p.Bad != "" {
		t.Errorf("the piece = %+v, error %+v, want the error ui.data gave", p, p.Error)
	}
}

func TestAProgramPieceShowsNoUnknownShapeAndCutsLongReasons(t *testing.T) {
	c, f, _ := startLivePieces(t)
	f.answer("shape", func() (protocol.PieceReply, *llm.Error) {
		return protocol.PieceReply{Shape: "<b>table</b>", Data: json.RawMessage(`{}`)}, nil
	})
	f.answer("broken", func() (protocol.PieceReply, *llm.Error) {
		return protocol.PieceReply{Shape: "stat", Data: json.RawMessage(`{"value":1,"label":"x","` + strings.Repeat("k", 2000) + `":1}`)}, nil
	})
	f.answer("flaky", func() (protocol.PieceReply, *llm.Error) {
		return protocol.PieceReply{}, &llm.Error{Code: llm.CodeUpstream, Message: strings.Repeat("m", 2000)}
	})
	if p := readOnePiece(t, c.Core, livePackage, "shape", ""); !strings.Contains(p.Bad, "an unknown shape") || strings.Contains(p.Bad, "table") {
		t.Errorf("a piece that answered in a shape that is none: bad %q, want it called an unknown shape and not repeated", p.Bad)
	}
	if p := readOnePiece(t, c.Core, livePackage, "broken", ""); p.Bad == "" || utf8.RuneCountInString(p.Bad) > protocol.MaxPieceDetail {
		t.Errorf("a long reason for bad data is %d characters, want 1 to %d", utf8.RuneCountInString(p.Bad), protocol.MaxPieceDetail)
	}
	if p := readOnePiece(t, c.Core, livePackage, "flaky", ""); p.Error == nil || utf8.RuneCountInString(p.Error.Message) > protocol.MaxPieceDetail {
		t.Errorf("a program's long error is %+v, want it cut to %d characters", p.Error, protocol.MaxPieceDetail)
	}
}

func TestASilentProgramPieceIsUnavailable(t *testing.T) {
	path, _ := hostCoreConfig(t)
	c := startHostCore(t, path)
	c.pieceTimeout = 300 * time.Millisecond
	installProgram(t, c.Core, programPackageWith(t, map[string]any{"id": livePackage, "title": "Live pieces", "summary": "Serves pieces.",
		"contributes": map[string]any{"pieces": []any{map[string]any{"slot": "home.card", "id": silentPiece, "title": "Silent", "shape": "stat"}}}}))
	p := readOnePiece(t, c.Core, livePackage, silentPiece, "")
	if p.Error == nil || p.Error.Code != llm.CodeUnavailable || p.Data != nil {
		t.Errorf("a piece whose program never answers = %+v, error %+v; want unavailable", p, p.Error)
	}
}

func TestPieceCacheShrinksAsConcurrentMissesFinish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pc := newPieceCache()
		pc.max = 2
		var release [4]chan struct{}
		for i := range release {
			release[i] = make(chan struct{})
			key := pieceKey{pkg: "a/b", piece: strconv.Itoa(i)}
			go pc.read(t.Context(), key, time.Minute, func() pieceAnswer {
				<-release[i]
				return pieceAnswer{data: json.RawMessage(key.piece)}
			})
		}
		synctest.Wait()
		go func() {
			got := pc.read(t.Context(), pieceKey{pkg: "a/b", piece: "0"}, time.Minute, func() pieceAnswer {
				t.Error("asked twice for the same piece")
				return pieceAnswer{}
			})
			if string(got.data) != "0" {
				t.Errorf("waiter got %s, want 0", got.data)
			}
		}()
		synctest.Wait()
		for i, want := range []int{3, 2, 2, 2} {
			close(release[i])
			synctest.Wait()
			if got := len(pc.entries); got != want {
				t.Errorf("finished %d reads: %d entries, want %d", i+1, got, want)
			}
		}
	})
}

func TestPieceCacheEvictsTheOldest(t *testing.T) {
	pc := newPieceCache()
	pc.max = 2
	clk := &testClock{t: time.Now()}
	pc.now = clk.now
	ask := func() pieceAnswer { return pieceAnswer{data: json.RawMessage(`{}`)} }
	for _, id := range []string{"one", "two", "three"} {
		pc.read(context.Background(), pieceKey{pkg: "a/b", piece: id}, time.Minute, ask)
		clk.advance(time.Second)
	}
	if len(pc.entries) != 2 || pc.entries[pieceKey{pkg: "a/b", piece: "one"}] != nil {
		t.Errorf("the cache holds %v, want the two newest", pc.entries)
	}
}
