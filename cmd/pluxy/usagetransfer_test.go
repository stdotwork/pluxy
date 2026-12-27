package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const exportStream = `{"seq":1,"timestamp":"2026-11-18T10:00:00Z","endpoint":"/v1/chat/completions","model":"m1","failed":false,"latency_ms":5,"ttft_ms":42,"cost_usd":1.25,"tokens":{}}` + "\n" +
	`{"seq":2,"timestamp":"2026-11-19T10:00:00Z","endpoint":"/v1/chat/completions","model":"m2","failed":false,"latency_ms":6,"tokens":{}}` + "\n"

func TestUsageExportJSONLWritesTheServersStreamUnchangedAndSendsTheFilters(t *testing.T) {
	var queries []url.Values
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != mgmt+"/usage/export" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		paths = append(paths, r.Method+" "+r.URL.Path)
		queries = append(queries, r.URL.Query())
		w.Header().Set("Content-Type", "application/x-ndjson")
		io.WriteString(w, exportStream)
	}))
	defer srv.Close()
	out, errOut, code := runLogs(srv, false, "usage", "export", "--format", "jsonl", "--since", "7d", "--until", "2026-11-21T00:00:00Z",
		"--model", "gpt-4o", "--account", "acc_1", "--provider", "p", "--client-key", "k1", "--failed", "false")
	if code != 0 || out != exportStream || errOut != "" {
		t.Errorf("usage export --format jsonl: %d %q %q, want the stream unchanged", code, out, errOut)
	}
	if len(paths) != 1 || paths[0] != "GET "+mgmt+"/usage/export" {
		t.Fatalf("calls %v, want one GET /usage/export", paths)
	}
	q := queries[0]
	if q.Get("since") != "7d" || q.Get("until") != "2026-11-21T00:00:00Z" || q.Get("model") != "gpt-4o" || q.Get("account") != "acc_1" ||
		q.Get("provider") != "p" || q.Get("key") != "k1" || q.Get("failed") != "false" {
		t.Errorf("asked %v", q)
	}
}

func TestUsageExportJSONLOnATerminalStillWritesTheStreamUnchanged(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, exportStream) }))
	defer srv.Close()
	if out, _, code := runLogs(srv, true, "usage", "export", "--format", "jsonl"); code != 0 || out != exportStream {
		t.Errorf("on a terminal: %d %q", code, out)
	}
}

func TestUsageExportRefusesAmbiguousDeviceNames(t *testing.T) {
	for _, format := range []string{"csv", "jsonl"} {
		srv, calls := fakeConfigCore(t, map[string]string{
			"GET /devices":      `{"devices":[{"id":"dev1","name":"Laptop"},{"id":"dev2","name":"laptop"}]}`,
			"GET /usage/export": exportStream,
		})
		out, errOut, code := runLogs(srv, false, "usage", "export", "--format", format, "--device", "laptop")
		if code != exitUsage || out != "" || !strings.Contains(errOut, "--device: dev1, dev2") || len(calls()) != 1 {
			t.Errorf("%s: exit %d, out %q, err %q, calls %v", format, code, out, errOut, calls())
		}
	}
}

func TestUsageExportJSONLReportsAServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"code":"invalid_request","message":"bad since"}}`)
	}))
	defer srv.Close()
	out, errOut, code := runLogs(srv, false, "usage", "export", "--format", "jsonl")
	if code != 2 || out != "" || !strings.Contains(errOut, "bad since") {
		t.Errorf("%d %q %q, want the server's message and no output", code, out, errOut)
	}
}

func TestUsageExportRefusesAFormatThatIsNeitherCSVNorJSONL(t *testing.T) {
	var queries []url.Values
	srv := usageServer(nil, &queries)
	defer srv.Close()
	out, errOut, code := runLogs(srv, false, "usage", "export", "--format", "xml")
	if code != 2 || out != "" || !strings.Contains(errOut, "xml") || !strings.Contains(errOut, "jsonl") || len(queries) != 0 {
		t.Errorf("--format xml: %d %q %q after %d calls, want a usage error naming the formats and no call", code, out, errOut, len(queries))
	}
}

func TestUsageExportFormatCSVIsTheDefaultOutput(t *testing.T) {
	var queries []url.Values
	srv := usageServer(map[string]string{"0": usagePage1, "2": usagePage2}, &queries)
	defer srv.Close()
	if out, _, code := runLogs(srv, false, "usage", "export", "--format", "csv"); code != 0 || out != usageCSV {
		t.Errorf("--format csv: %d %q", code, out)
	}
}

type importServer struct {
	*httptest.Server
	mu      sync.Mutex
	batches [][]json.RawMessage
	paths   []string
}

func newImportServer(t *testing.T, reply func(n int) string) *importServer {
	t.Helper()
	s := &importServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		var body struct {
			Events []json.RawMessage `json:"events"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.batches = append(s.batches, body.Events)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, reply(len(s.batches)))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *importServer) sizes() []int {
	var out []int
	for _, b := range s.batches {
		out = append(out, len(b))
	}
	return out
}

func runImport(srv *httptest.Server, stdin string, args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, env, false)
	return out.String(), errOut.String(), code
}

func importLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, `{"seq":%d,"timestamp":"2026-11-18T10:00:00Z","endpoint":"/v1/chat/completions","model":"m%d","failed":false,"latency_ms":1,"ttft_ms":%d,"cost_usd":0.5,"tokens":{}}`+"\n", i, i, i)
	}
	return b.String()
}

func writeImportFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "usage.jsonl")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func batchReply(n int) string {
	switch n {
	case 1:
		return `{"imported":400,"duplicates":100,"too_old":0}`
	case 2:
		return `{"imported":300,"duplicates":150,"too_old":50}`
	}
	return `{"imported":10,"duplicates":20,"too_old":170}`
}

func TestUsageImportSendsAFileOf1200LinesInBatchesOf500And500And200AndPrintsTheSums(t *testing.T) {
	srv := newImportServer(t, batchReply)
	path := writeImportFile(t, importLines(1200))
	out, errOut, code := runImport(srv.Server, "", "usage", "import", path)
	const want = "records imported: 710; already there: 270; older than usage.keep_days, left out: 220\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("usage import: %d %q %q, want %q", code, out, errOut, want)
	}
	if sizes := srv.sizes(); fmt.Sprint(sizes) != "[500 500 200]" {
		t.Errorf("batches %v, want [500 500 200]", sizes)
	}
	for _, p := range srv.paths {
		if p != "POST "+mgmt+"/usage/import" {
			t.Errorf("call %q, want POST /usage/import", p)
		}
	}
	var first struct {
		Model string   `json:"model"`
		TTFT  *int64   `json:"ttft_ms"`
		Cost  *float64 `json:"cost_usd"`
	}
	if err := json.Unmarshal(srv.batches[0][0], &first); err != nil || first.Model != "m1" || first.TTFT == nil || *first.TTFT != 1 || first.Cost == nil || *first.Cost != 0.5 {
		t.Errorf("first record sent %s (%v), want its model, time to first token and cost kept", srv.batches[0][0], err)
	}
	if err := json.Unmarshal(srv.batches[2][199], &first); err != nil || first.Model != "m1200" {
		t.Errorf("last record sent %s", srv.batches[2][199])
	}
}

func TestUsageImportSendsExactly500LinesAsOneBatch(t *testing.T) {
	srv := newImportServer(t, func(int) string { return `{"imported":500,"duplicates":0,"too_old":0}` })
	out, _, code := runImport(srv.Server, importLines(500), "usage", "import", "-")
	if code != 0 || fmt.Sprint(srv.sizes()) != "[500]" || !strings.HasPrefix(out, "records imported: 500;") {
		t.Errorf("%d %q batches %v", code, out, srv.sizes())
	}
}

func TestUsageImportJSONPrintsTheSummedReply(t *testing.T) {
	srv := newImportServer(t, batchReply)
	out, errOut, code := runImport(srv.Server, "", "usage", "import", writeImportFile(t, importLines(1200)), "--json")
	if code != 0 || errOut != "" || out != `{"imported":710,"duplicates":270,"too_old":220}`+"\n" {
		t.Errorf("usage import --json: %d %q %q", code, out, errOut)
	}
}

func TestUsageImportReadsStandardInputForADash(t *testing.T) {
	srv := newImportServer(t, func(int) string { return `{"imported":3,"duplicates":0,"too_old":0}` })
	out, errOut, code := runImport(srv.Server, importLines(3), "usage", "import", "-")
	if code != 0 || errOut != "" || out != "records imported: 3; already there: 0; older than usage.keep_days, left out: 0\n" {
		t.Errorf("usage import -: %d %q %q", code, out, errOut)
	}
	if fmt.Sprint(srv.sizes()) != "[3]" {
		t.Errorf("batches %v", srv.sizes())
	}
}

func TestUsageImportSkipsBlankLinesAndTakesALastLineWithoutANewline(t *testing.T) {
	srv := newImportServer(t, func(int) string { return `{"imported":2,"duplicates":0,"too_old":0}` })
	lines := strings.Split(strings.TrimSuffix(importLines(2), "\n"), "\n")
	input := "\n" + lines[0] + "\n\n  \n" + lines[1]
	if _, errOut, code := runImport(srv.Server, input, "usage", "import", "-"); code != 0 || fmt.Sprint(srv.sizes()) != "[2]" {
		t.Errorf("%d %q batches %v, want one batch of 2", code, errOut, srv.sizes())
	}
}

func TestUsageImportOfAnEmptyFileCallsNothingAndSaysZero(t *testing.T) {
	srv := newImportServer(t, func(int) string { return `{}` })
	out, _, code := runImport(srv.Server, "", "usage", "import", writeImportFile(t, ""))
	if code != 0 || len(srv.batches) != 0 || !strings.HasPrefix(out, "records imported: 0;") {
		t.Errorf("%d %q after %d calls", code, out, len(srv.batches))
	}
}

func TestUsageImportBadLineIsAUsageErrorNamingTheLine(t *testing.T) {
	srv := newImportServer(t, func(int) string { return `{"imported":1,"duplicates":0,"too_old":0}` })
	lines := strings.Split(strings.TrimSuffix(importLines(3), "\n"), "\n")
	path := writeImportFile(t, lines[0]+"\n"+lines[1]+"\nthis is not json\n"+lines[2]+"\n")
	out, errOut, code := runImport(srv.Server, "", "usage", "import", path)
	if code != 2 || out != "" || !strings.Contains(errOut, "line 3") || !strings.Contains(errOut, path) {
		t.Errorf("bad line: %d %q %q, want exit 2 naming %s line 3", code, out, errOut, path)
	}
	if len(srv.batches) != 0 {
		t.Errorf("sent %d batches before the bad line, want none for 2 good lines of a short file", len(srv.batches))
	}
}

func TestUsageImportBadLineOnStandardInputNamesTheLine(t *testing.T) {
	srv := newImportServer(t, func(int) string { return `{}` })
	_, errOut, code := runImport(srv.Server, importLines(1)+"{\n", "usage", "import", "-")
	if code != 2 || !strings.Contains(errOut, "line 2") {
		t.Errorf("%d %q, want exit 2 naming line 2", code, errOut)
	}
}

func TestUsageImportMissingFileIsAnError(t *testing.T) {
	srv := newImportServer(t, func(int) string { return `{}` })
	out, errOut, code := runImport(srv.Server, "", "usage", "import", filepath.Join(t.TempDir(), "nope.jsonl"))
	if code == 0 || out != "" || errOut == "" || len(srv.batches) != 0 {
		t.Errorf("%d %q %q after %d calls", code, out, errOut, len(srv.batches))
	}
}

func TestUsageImportStopsAndReportsWhenCoreRefusesABatch(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"code":"invalid_request","message":"record 2 has no timestamp"}}`)
	}))
	defer srv.Close()
	out, errOut, code := runImport(srv, importLines(1200), "usage", "import", "-")
	if code != 2 || !strings.Contains(errOut, "record 2 has no timestamp") || !strings.Contains(errOut, "the batch of lines 1 to 500 of -") ||
		calls != 1 || strings.Contains(out, "imported") {
		t.Errorf("%d %q %q after %d calls, want an error after the first batch", code, out, errOut, calls)
	}
}

func TestUsageImportNeedsAFile(t *testing.T) {
	srv := newImportServer(t, func(int) string { return `{}` })
	if _, _, code := runImport(srv.Server, "", "usage", "import"); code != 2 {
		t.Errorf("usage import without a file exited %d, want 2", code)
	}
}
