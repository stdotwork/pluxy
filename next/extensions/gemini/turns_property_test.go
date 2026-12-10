package main

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func decodeTurn(t *testing.T, raw string) (role string, parts []map[string]json.RawMessage) {
	t.Helper()
	var turn struct {
		Role  string                       `json:"role"`
		Parts []map[string]json.RawMessage `json:"parts"`
	}
	if err := json.Unmarshal([]byte(raw), &turn); err != nil {
		t.Fatalf("turn %s is not JSON: %v", raw, err)
	}
	return turn.Role, turn.Parts
}

func modelRole(role string) bool { return role == "model" || role == "assistant" }

func trailingThoughts(t *testing.T, raw string, translated bool) bool {
	t.Helper()
	role, parts := decodeTurn(t, raw)
	if !modelRole(role) || len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		_, call := p["functionCall"]
		_, response := p["functionResponse"]
		switch {
		case call || response:
			return false
		case string(p["thought"]) == "true":
		case translated && len(p) == 2 && string(p["text"]) == `""` && len(p["thoughtSignature"]) > 0:
		default:
			return false
		}
	}
	return true
}

func unansweredModelTurn(t *testing.T, raw string) bool {
	t.Helper()
	role, parts := decodeTurn(t, raw)
	if !modelRole(role) {
		return false
	}
	answered, media := false, false
	for _, p := range parts {
		fr, ok := p["functionResponse"]
		if !ok {
			continue
		}
		answered = true
		if bytes.Contains(fr, []byte("inlineData")) || bytes.Contains(fr, []byte("fileData")) || bytes.Contains(fr, []byte("file_data")) {
			media = true
		}
	}
	return !answered || media
}

func compactTurns(t *testing.T, body []byte) []string {
	t.Helper()
	var b struct {
		Contents []json.RawMessage `json:"contents"`
	}
	if err := json.Unmarshal(body, &b); err != nil {
		t.Fatalf("body is not JSON: %v: %s", err, body)
	}
	out := make([]string, len(b.Contents))
	for i, c := range b.Contents {
		var buf bytes.Buffer
		if err := json.Compact(&buf, c); err != nil {
			t.Fatal(err)
		}
		out[i] = buf.String()
	}
	return out
}

func TestFixTurnsAddsOnlyEmptyUserTurnsAndDropsOnlyTrailingThoughts(t *testing.T) {
	kinds := []string{
		`{"role":"user","parts":[{"text":"hi"}]}`,
		`{"role":"user","parts":[{"functionResponse":{"name":"f","response":{}}}]}`,
		`{"role":"model","parts":[{"text":"hello"}]}`,
		`{"role":"model","parts":[{"text":"hmm","thought":true}]}`,
		`{"role":"model","parts":[{"text":"hmm","thought":true},{"text":"more","thought":true}]}`,
		`{"role":"model","parts":[{"functionCall":{"name":"f","args":{}}}]}`,
		`{"role":"model","parts":[{"functionResponse":{"name":"f","response":{}}}]}`,
		`{"role":"model","parts":[{"functionResponse":{"name":"f","response":{},"parts":[{"inlineData":{"mimeType":"image/png","data":"AAAA"}}]}}]}`,
		`{"role":"model","parts":[{"functionResponse":{"name":"f","response":{},"parts":[{"file_data":{"mime_type":"image/png","file_uri":"gs://b/a.png"}}]}}]}`,
		`{"role":"assistant","parts":[{"text":"a"}]}`,
		`{"role":"model","parts":[{"text":"","thoughtSignature":"sig"}]}`,
		`{"role":"model","parts":[{"text":"","thoughtSignature":"sig"},{"text":"a"}]}`,
		`{"role":"model","parts":[{"thought":true,"functionCall":{"name":"f"}}]}`,
		`{"role":"model","parts":[{"text":"a","thought":true},{"text":"b"}]}`,
		`{"role":"model","parts":[]}`,
		`{"parts":[{"text":"a"}]}`,
	}
	r := rand.New(rand.NewPCG(17, 18))
	const lead = emptyUserTurn
	for range 6000 {
		turns := make([]string, 1+r.IntN(6))
		for i := range turns {
			turns[i] = kinds[r.IntN(len(kinds))]
		}
		vertex, stream, translated := r.IntN(2) == 0, r.IntN(2) == 0, r.IntN(2) == 0
		body := []byte(`{"contents":[` + strings.Join(turns, ",") + `],"generationConfig":{"seed":9007199254740993},"note":"<a&b>"}`)
		out := fixTurns(body, vertex, stream, translated)
		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf(format+"\nvertex=%v stream=%v translated=%v\nin:  %s\nout: %s", append(args, vertex, stream, translated, body, out)...)
		}
		for _, keep := range []string{`"seed":9007199254740993`, `"note":"<a&b>"`} {
			if !bytes.Contains(out, []byte(keep)) {
				fail("the body lost %s", keep)
			}
		}
		got := compactTurns(t, out)

		wantLead := mustRole(t, turns[0]) == "model"
		rest := got
		hasLead := len(rest) > 0 && rest[0] == lead && (wantLead || turns[0] == lead)
		if hasLead != wantLead {
			fail("a leading empty user turn is %v, want %v", hasLead, wantLead)
		}
		if hasLead {
			rest = rest[1:]
		}
		k := len(rest)
		hasTrail := false
		if k > 0 && rest[k-1] == lead {
			rest, hasTrail, k = rest[:k-1], true, k-1
		}
		if k > len(turns) || !slices.Equal(rest, compactAll(t, turns[:k])) {
			fail("the turns kept are not a prefix of the turns sent")
		}
		if !vertex && k != len(turns) {
			fail("%d turns were dropped off a request that is not for Vertex AI", len(turns)-k)
		}
		for _, dropped := range turns[k:] {
			if !trailingThoughts(t, dropped, translated) {
				fail("dropped the turn %s, which is not made of thoughts", dropped)
			}
		}
		if k > 1 && trailingThoughts(t, turns[k-1], translated) && vertex {
			fail("kept the trailing thought turn %s", turns[k-1])
		}
		if k == 0 && !hasLead {
			fail("every turn was dropped and none was added")
		}
		wantTrail := k > 0 && unansweredModelTurn(t, turns[k-1])
		if hasTrail != wantTrail {
			fail("a closing empty user turn is %v, want %v", hasTrail, wantTrail)
		}
		if again := fixTurns(out, vertex, stream, translated); !bytes.Equal(again, out) {
			fail("fixing the fixed request changed it again:\n%s", again)
		}
		if !hasLead && !hasTrail && k == len(turns) && !bytes.Equal(out, body) {
			fail("a request that needed nothing was rewritten")
		}
	}
}

func mustRole(t *testing.T, raw string) string {
	t.Helper()
	role, _ := decodeTurn(t, raw)
	return role
}

func compactAll(t *testing.T, raws []string) []string {
	t.Helper()
	out := make([]string, len(raws))
	for i, raw := range raws {
		var buf bytes.Buffer
		if err := json.Compact(&buf, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		out[i] = buf.String()
	}
	return out
}
