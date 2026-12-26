package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/internal/zstd"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func namedResourcesByWholeBodySearch(format string, body []byte) []binding {
	switch format {
	case llm.FormatXAIVideosEdits, llm.FormatXAIVideosExtensions:
		return continuedVideo(body)
	}
	responses := format == llm.FormatOpenAIResponses || format == llm.FormatOpenAIResponsesCompact || format == llm.FormatOpenAIResponsesInputTokens
	var refs []binding
	if responses && bytes.Contains(body, []byte(`"previous_response_id"`)) {
		var req struct {
			PreviousResponseID string `json:"previous_response_id"`
		}
		if json.Unmarshal(body, &req) == nil && strings.TrimSpace(req.PreviousResponseID) != "" {
			refs = append(refs, binding{kind: kindResponse, id: req.PreviousResponseID})
		}
	}
	if !bytes.Contains(body, []byte(`"file_id"`)) {
		return refs
	}
	var ids []string
	switch {
	case format == llm.FormatOpenAIChat:
		ids = chatFileIDs(body)
	case format == llm.FormatAnthropicMessages:
		ids = messagesFileIDs(body)
	case responses:
		ids = responsesFileIDs(body)
	}
	for _, id := range ids {
		refs = append(refs, binding{kind: kindFile, id: id})
	}
	return refs
}

func bodySessionByFullWalk(body []byte) (session, parent string) {
	if _, ok := jsonscan.Object(body); !ok {
		return "", ""
	}
	return bodySession(append([]byte(`{"metadata":0,`), bytes.TrimLeft(body, " \t\r\n")[1:]...))
}

var scannedFormats = []string{
	llm.FormatAnthropicMessages, llm.FormatOpenAIChat, llm.FormatOpenAIResponses, llm.FormatOpenAIResponsesCompact,
	llm.FormatOpenAIResponsesInputTokens, llm.FormatGeminiGenerate, llm.FormatOpenAIREST, llm.FormatXAIVideosEdits, llm.FormatXAIVideosExtensions,
}

var scannedKeys = []string{
	`"previous_response_id"`, `"Previous_Response_ID"`, `"previou\u0073_response_id"`, "\"previou\u017f_response_id\"", `"file_id"`, `"FILE_ID"`,
	`"prompt_cache_key"`, "\"prompt_cache_\u212aey\"", `"metadata"`, `"Metadata"`, `"user_id"`, `"session_id"`, `"\u0073ession_id"`, `"sessionId"`,
	`"conversation"`, `"conversation_id"`, `"id"`, `"input"`, `"messages"`, `"content"`, `"type"`, `"file"`, `"video"`, `"output"`, `"a\\"`, "\"\xff\"",
}

var scannedStrings = []string{
	`"resp_1"`, `"resp_2"`, `" "`, `""`, `"file"`, `"input_file"`, `"function_call_output"`, `"\"previous_response_id\":\"x\""`, `"\"file_id\""`,
	`"user_a_account_b_session_0c1d"`, `"{\"session_id\":\"s\",\"parent_session_id\":\"p\"}"`, `"\ud800"`, "\"\xff\"", `"a\\"`,
}

func randomJSON(r *rand.Rand, depth int) string {
	space := []string{"", "", "", " ", "\n\t"}[r.IntN(5)]
	n := r.IntN(8)
	if depth == 0 || n < 4 {
		n = 4 + r.IntN(4)
	} else {
		n = r.IntN(4)
	}
	switch {
	case n < 3:
		var members []string
		for range r.IntN(5) {
			members = append(members, space+scannedKeys[r.IntN(len(scannedKeys))]+space+":"+randomJSON(r, depth-1))
		}
		return space + "{" + strings.Join(members, ",") + space + "}" + space
	case n == 3:
		var elems []string
		for range r.IntN(4) {
			elems = append(elems, randomJSON(r, depth-1))
		}
		return "[" + strings.Join(elems, ",") + space + "]"
	case n == 4:
		return []string{"null", "true", "1", "-2.5e3", "01", "nul"}[r.IntN(6)]
	}
	return scannedStrings[r.IntN(len(scannedStrings))]
}

func checkBodyScans(t *testing.T, body []byte) (named, sessions int) {
	t.Helper()
	for _, format := range scannedFormats {
		got, want := namedResources(format, body), namedResourcesByWholeBodySearch(format, body)
		if !slices.Equal(got, want) {
			t.Fatalf("namedResources(%s, %q) = %v, want %v", format, body, got, want)
		}
		continues := slices.ContainsFunc(want, func(b binding) bool { return b.kind == kindResponse })
		if continuesResponse(format, body) != continues {
			t.Fatalf("continuesResponse(%s, %q) = %v, want %v", format, body, !continues, continues)
		}
		named += len(want)
	}
	session, parent := bodySession(body)
	if members, ok := jsonscan.Object(body); ok && len(members) > 0 {
		if s, p := bodySessionByFullWalk(body); s != session || p != parent {
			t.Fatalf("bodySession(%q) = %q, %q; want %q, %q", body, session, parent, s, p)
		}
	} else if session != "" || parent != "" {
		t.Fatalf("bodySession(%q) = %q, %q for a body that is no JSON object", body, session, parent)
	}
	if session != "" {
		sessions++
	}
	return named, sessions
}

func TestBodyScansMatchAWholeBodySearch(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	named, sessions := 0, 0
	for range 20000 {
		body := []byte(randomJSON(r, 5))
		if r.IntN(20) == 0 && len(body) > 0 {
			body = body[:r.IntN(len(body))]
		}
		n, s := checkBodyScans(t, body)
		named, sessions = named+n, sessions+s
	}
	if named < 300 || sessions < 300 {
		t.Errorf("the bodies named %d resources and %d sessions, too few to compare", named, sessions)
	}
}

func FuzzBodyScansMatchAWholeBodySearch(f *testing.F) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 50 {
		f.Add([]byte(randomJSON(r, 5)))
	}
	f.Fuzz(func(t *testing.T, body []byte) { checkBodyScans(t, body) })
}

func TestReadRequestBodyDoesNotRelyOnTheContentLength(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	big := strings.Repeat("x", MaxRequestBody)
	for _, size := range []int{0, 1, 511, 512, 4096, 1<<20 - 1, 1 << 20, 1<<20 + 1, 3 << 20} {
		body := big[:size]
		for _, length := range []int64{-1, 0, 1, int64(size) - 1, int64(size), int64(size) + 1, 2 * int64(size), 1 << 62} {
			for name, reader := range map[string]io.Reader{"whole": strings.NewReader(body), "halves": iotest.HalfReader(strings.NewReader(body)), "data with EOF": iotest.DataErrReader(strings.NewReader(body))} {
				got, e, ok := readBodyOf(reader, length, "")
				if !ok || e != nil || string(got) != body || got == nil {
					t.Fatalf("%d bytes (%s) said to be %d: %d bytes, %v, %v", size, name, length, len(got), e, ok)
				}
			}
			if got, e, ok := readBodyOf(io.MultiReader(strings.NewReader(body), iotest.ErrReader(boom)), length, ""); ok || e != nil || got != nil {
				t.Fatalf("%d bytes said to be %d, then a broken connection: %d bytes, %v, %v", size, length, len(got), e, ok)
			}
		}
	}
	for _, length := range []int64{-1, 5, MaxRequestBody, MaxRequestBody + 1} {
		if got, e, ok := readBodyOf(strings.NewReader(big), length, ""); !ok || e != nil || len(got) != MaxRequestBody {
			t.Errorf("a body of the limit said to be %d: %d bytes, %v, %v", length, len(got), e, ok)
		}
		if _, e, ok := readBodyOf(strings.NewReader(big+"x"), length, ""); !ok || e == nil || e.Status != http.StatusRequestEntityTooLarge {
			t.Errorf("a body over the limit said to be %d: %v, %v; want 413", length, e, ok)
		}
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write([]byte(big[:3<<20]))
	_ = zw.Close()
	if got, e, ok := readBodyOf(bytes.NewReader(zipped.Bytes()), int64(zipped.Len()), "gzip"); !ok || e != nil || len(got) != 3<<20 {
		t.Errorf("a gzip body: %d bytes, %v, %v", len(got), e, ok)
	}
	if _, e, ok := readBodyOf(bytes.NewReader(zipped.Bytes()[:zipped.Len()-9]), int64(zipped.Len()), "gzip"); !ok || e == nil || e.Status != http.StatusBadRequest {
		t.Errorf("a cut gzip body: %v, %v; want 400", e, ok)
	}
	frame := zstd.Compress([]byte(big[:3<<20]))
	if got, e, ok := readBodyOf(bytes.NewReader(frame), int64(len(frame)), "zstd"); !ok || e != nil || string(got) != big[:3<<20] {
		t.Errorf("a zstd body: %d bytes, %v, %v", len(got), e, ok)
	}
	for name, body := range map[string][]byte{"cut": frame[:len(frame)-9], "empty": nil, "other": []byte("{}")} {
		if _, e, ok := readBodyOf(bytes.NewReader(body), int64(len(body)), "zstd"); !ok || e == nil || e.Status != http.StatusBadRequest {
			t.Errorf("a zstd body that is %s: %v, %v; want 400", name, e, ok)
		}
	}
	bomb := zstd.Compress(make([]byte, MaxRequestBody+1))
	if _, e, ok := readBodyOf(bytes.NewReader(bomb), int64(len(bomb)), "zstd"); !ok || e == nil || e.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("a small zstd body that is too large once decoded: %v, %v; want 413", e, ok)
	}
}

func readBodyOf(body io.Reader, length int64, encoding string) ([]byte, *llm.Error, bool) {
	r := httptest.NewRequest(http.MethodPost, "/v1/messages", io.NopCloser(body))
	r.ContentLength = length
	if encoding != "" {
		r.Header.Set("Content-Encoding", encoding)
	}
	return readRequestBody(httptest.NewRecorder(), r)
}

func BenchmarkBodyScans(b *testing.B) {
	for _, kb := range []int{1, 100, 800} {
		text := strings.Repeat("func handle(w http.ResponseWriter) { return }\\n", kb*1024/48)
		body := []byte(`{"model":"m","messages":[{"role":"user","content":"` + text + `"}]}`)
		for name, run := range map[string]func(){
			"readRequestBody":          func() { readBodyOf(bytes.NewReader(body), int64(len(body)), "") },
			"namedResources/anthropic": func() { namedResources(llm.FormatAnthropicMessages, body) },
			"namedResources/responses": func() { namedResources(llm.FormatOpenAIResponses, body) },
			"bodySession":              func() { bodySession(body) },
		} {
			b.Run(fmt.Sprintf("%s/%dKB", name, kb), func(b *testing.B) {
				b.SetBytes(int64(len(body)))
				b.ReportAllocs()
				for b.Loop() {
					run()
				}
			})
		}
	}
}
