package format_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

const goldenDir = "testdata/golden"

var goldenRequests = []string{
	"corpus: openai-chat/openai-compatible/tool-result-turn#0",
	"corpus: openai-chat/openai-compatible/image-url-content#0",
	"corpus: openai-chat/openai-compatible/stream-text-with-usage#0",
	"corpus: openai-responses/codex/stream-text#0",
	"corpus: openai-responses/codex/tool-schema-rules#0",
	"corpus: openai-responses/codex/web-search-history-function-tools#0",
	"corpus: anthropic-messages/claude/nonstream-text#0",
	"corpus: anthropic-messages/claude/stream-tool-use#0",
	"corpus: anthropic-messages/claude/thinking-tool-replay#0",
	"corpus: gemini-generate/gemini-api-key/stream-text#0",
	"corpus: gemini-generate/gemini-api-key/function-response-turn#0",
	"corpus: gemini-generate/gemini-api-key/thinking-suffix#0",
}

var goldenReplies = []string{
	"openai-chat/openai-compatible/nonstream-tool-call#0",
	"openai-chat/openai-compatible/stream-tool-call#0",
	"openai-chat/openai-compatible/nonstream-usage-details#0",
	"openai-responses/codex/nonstream-text#0",
	"openai-responses/codex/stream-text#0",
	"openai-responses/openai-responses/stream-null-completed-output#0",
	"anthropic-messages/claude/nonstream-text#0",
	"anthropic-messages/claude/stream-tool-use#0",
	"anthropic-messages/claude/stream-thinking-signature#0",
	"gemini-generate/gemini-api-key/nonstream-text#0",
	"gemini-generate/gemini-api-key/stream-text#0",
	"gemini-generate/gemini-api-key/trailing-function-call#0",
}

type goldenWire struct {
	Body   json.RawMessage   `json:"body,omitempty"`
	Stream []json.RawMessage `json:"stream,omitempty"`
	Error  string            `json:"error,omitempty"`
	Losses []llm.Loss        `json:"losses,omitempty"`
}

type goldenRequest struct {
	Case    string                `json:"case"`
	Format  string                `json:"format"`
	Parsed  llm.Request           `json:"parsed"`
	Encoded map[string]goldenWire `json:"encoded"`
}

type goldenReply struct {
	Case     string                `json:"case"`
	Format   string                `json:"format"`
	Decoded  []llm.Event           `json:"decoded"`
	Losses   []llm.Loss            `json:"losses,omitempty"`
	Rendered map[string]goldenWire `json:"rendered"`
}

func TestGoldenDecodeAndEncode(t *testing.T) {
	want := map[string][]byte{}
	requests := map[string]clientRequest{}
	for _, c := range clientRequests(t, false) {
		for _, a := range c.aliases {
			c.name = a
			requests[a] = c
		}
	}
	for _, name := range goldenRequests {
		c, ok := requests[name]
		if !ok {
			t.Fatalf("golden request %q is not in the corpus", name)
		}
		want[goldenPath("requests", c.format.name, name)] = goldenOfRequest(t, c)
	}
	replies := map[string]upstreamReply{}
	for _, r := range corpusReplies(t) {
		for _, a := range r.aliases {
			r.name = a
			replies[a] = r
		}
	}
	for _, name := range goldenReplies {
		r, ok := replies[name]
		if !ok {
			t.Fatalf("golden reply %q is not in the corpus, or not a reply in one of the four formats", name)
		}
		want[goldenPath("replies", r.format.name, name)] = goldenOfReply(t, r)
	}
	if os.Getenv(goldenUpdateVar) == "1" {
		writeGoldenFiles(t, want)
		return
	}
	have := readGoldenFiles(t)
	for _, path := range slices.Sorted(maps.Keys(want)) {
		got, ok := have[path]
		switch {
		case !ok:
			t.Errorf("%s is missing; record it with %s=1", path, goldenUpdateVar)
		case !bytes.Equal(got, want[path]):
			t.Errorf("%s differs from what the format packages now make (%s); if the change is intended, record it with %s=1",
				path, firstDifference(got, want[path]), goldenUpdateVar)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(have)) {
		if _, ok := want[path]; !ok {
			t.Errorf("%s is not made by any golden case; record the golden files again with %s=1", path, goldenUpdateVar)
		}
	}
}

func goldenPath(kind, format, name string) string {
	name = strings.TrimPrefix(name, "corpus: ")
	slug := strings.NewReplacer("/", "_", "#", "_").Replace(name)
	return kind + "/" + format + "/" + slug + ".json"
}

func goldenOfRequest(t *testing.T, c clientRequest) []byte {
	t.Helper()
	req, err := c.format.parse(c.model, c.stream, c.body)
	if err != nil {
		t.Fatalf("%s: %v", c.name, err)
	}
	req.Native = nil
	g := goldenRequest{Case: c.name, Format: c.format.name, Parsed: req, Encoded: map[string]goldenWire{}}
	for _, up := range wireFormats {
		body, losses, err := up.encode(req)
		w := goldenWire{Losses: losses}
		if err != nil {
			w.Error = err.Error()
		} else {
			w.Body = body
		}
		g.Encoded[up.name] = w
	}
	return goldenJSON(t, g)
}

func goldenOfReply(t *testing.T, r upstreamReply) []byte {
	t.Helper()
	evs, losses, err := decodeReply(r.format, r)
	if err != nil {
		t.Fatalf("%s: %v", r.name, err)
	}
	g := goldenReply{Case: r.name, Format: r.format.name, Decoded: evs, Losses: losses, Rendered: map[string]goldenWire{}}
	clock := !hasCreated(evs)
	for _, client := range wireFormats {
		var w goldenWire
		if r.sse == nil {
			body, renLosses, err := renderBody(client, evs)
			w.Body, w.Losses = withoutClock(body, clock), renLosses
			if err != nil {
				w.Error = err.Error()
			}
		} else {
			frames, renLosses, err := renderStream(client, evs)
			w.Losses = renLosses
			if err != nil {
				w.Error = err.Error()
			}
			for _, f := range frames {
				if !json.Valid(f) {
					f, _ = json.Marshal(string(f))
				}
				w.Stream = append(w.Stream, withoutClock(f, clock))
			}
		}
		g.Rendered[client.name] = w
	}
	return goldenJSON(t, g)
}

func goldenJSON(t *testing.T, v any) []byte {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func readGoldenFiles(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(goldenDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(goldenDir, p)
		out[filepath.ToSlash(rel)] = b
		return err
	})
	if err != nil {
		t.Fatalf("%v; record the golden files with %s=1", err, goldenUpdateVar)
	}
	return out
}

func writeGoldenFiles(t *testing.T, files map[string][]byte) {
	t.Helper()
	if err := os.RemoveAll(goldenDir); err != nil {
		t.Fatal(err)
	}
	for path, b := range files {
		full := filepath.Join(goldenDir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("recorded %d golden files in %s", len(files), goldenDir)
}

func firstDifference(a, b []byte) string {
	al, bl := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	for i := range max(len(al), len(bl)) {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			return "line " + strconv.Itoa(i+1) + ": recorded " + clip(strings.TrimSpace(x)) + ", now " + clip(strings.TrimSpace(y))
		}
	}
	return "no line differs"
}

var clockField = regexp.MustCompile(`"(created|created_at)":\s*\d+`)

func hasCreated(evs []llm.Event) bool {
	for _, ev := range evs {
		if ev.Response != nil && ev.Response.Created != 0 {
			return true
		}
	}
	return false
}

func withoutClock(b []byte, clock bool) []byte {
	if !clock {
		return b
	}
	return clockField.ReplaceAll(b, []byte(`"$1":0`))
}
