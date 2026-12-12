package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

var (
	vertexSignature    = base64.StdEncoding.EncodeToString(append([]byte{0x01, 0x8f, 0x3d, 0x6b, 0x5f}, make([]byte, 40)...))
	geminiAPISignature = base64.StdEncoding.EncodeToString(append([]byte{0x12, 0x2a, 0x0a, 0x28, 0x01, 0x8f, 0x3d, 0x6b, 0x5f}, make([]byte, 40)...))
)

const bypass = "skip_thought_signature_validator"

func modelTurn(parts string) string {
	return `{"contents":[{"role":"user","parts":[{"text":"hi"}]},{"role":"model","parts":[` + parts + `]},{"role":"user","parts":[{"text":"go on"}]}]}`
}

func TestFixSignatures(t *testing.T) {
	call := func(sig string) string {
		return `{"functionCall":{"name":"f","args":{}},"thoughtSignature":"` + sig + `"}`
	}
	text := func(sig string) string { return `{"text":"hello","thoughtSignature":"` + sig + `"}` }
	for _, tc := range []struct {
		name  string
		host  signatureHost
		parts string
		want  string
	}{
		{"Vertex signature on a call sent to the Gemini API", hostGeminiAPI, call(vertexSignature), call(bypass)},
		{"Gemini API signature on a call sent to Vertex", hostVertex, call(geminiAPISignature), call(bypass)},
		{"Vertex signature on text sent to the Gemini API", hostGeminiAPI, text(vertexSignature), `{"text":"hello"}`},
		{"Gemini API signature on text sent to Vertex", hostVertex, text(geminiAPISignature), `{"text":"hello"}`},
		{"own signature on a call", hostVertex, call(vertexSignature), call(vertexSignature)},
		{"own signature on text", hostGeminiAPI, text(geminiAPISignature), text(geminiAPISignature)},
		{"bypass on a call", hostGeminiAPI, call(bypass), call(bypass)},
		{"signature of an unknown shape", hostVertex, call("c2lnbmVk"), call("c2lnbmVk")},
		{"signature that is not base64", hostGeminiAPI, call("CiQsig-A"), call("CiQsig-A")},
		{"signature with no padding", hostGeminiAPI, call(vertexSignature[:len(vertexSignature)-1]), call(bypass)},
		{"signature-only part", hostGeminiAPI, `{"text":"","thoughtSignature":"` + vertexSignature + `"},` + `{"text":"hello"}`, `{"text":"hello"}`},
		{"snake case spelling", hostGeminiAPI, `{"function_call":{"name":"f","args":{}},"thought_signature":"` + vertexSignature + `"}`, `{"function_call":{"name":"f","args":{}},"thoughtSignature":"` + bypass + `"}`},
		{"server tool part", hostVertex, `{"toolCall":{"toolType":"GOOGLE_SEARCH_WEB","id":"a"},"thoughtSignature":"` + geminiAPISignature + `"}`, `{"toolCall":{"toolType":"GOOGLE_SEARCH_WEB","id":"a"},"thoughtSignature":"` + geminiAPISignature + `"}`},
		{"call without a signature", hostGeminiAPI, `{"functionCall":{"name":"f","args":{}}}`, `{"functionCall":{"name":"f","args":{}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := fixSignatures([]byte(modelTurn(tc.parts)), tc.host)
			if !jsonEqual(t, got, modelTurn(tc.want)) {
				t.Errorf("got %s\nwant %s", got, modelTurn(tc.want))
			}
		})
	}
}

func TestFixSignaturesDropsATurnLeftEmpty(t *testing.T) {
	body := modelTurn(`{"text":"","thoughtSignature":"` + vertexSignature + `"}`)
	want := `{"contents":[{"role":"user","parts":[{"text":"hi"}]},{"role":"user","parts":[{"text":"go on"}]}]}`
	if got := fixSignatures([]byte(body), hostGeminiAPI); !jsonEqual(t, got, want) {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func TestFixSignaturesLeavesUserTurnsAndOtherBodies(t *testing.T) {
	user := `{"contents":[{"role":"user","parts":[{"text":"hi","thoughtSignature":"` + vertexSignature + `"}]}]}`
	for _, body := range []string{user, `{"contents":[]}`, `{"model":"x"}`, `not json`} {
		if got := fixSignatures([]byte(body), hostGeminiAPI); string(got) != body {
			t.Errorf("fixSignatures(%s) = %s, want it unchanged", body, got)
		}
	}
}

func TestFixSystemInstruction(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"empty part", `{"systemInstruction":{"parts":[{},{"text":"be brief"}]},"contents":[]}`, `{"systemInstruction":{"parts":[{"text":"be brief"}]},"contents":[]}`},
		{"snake case", `{"system_instruction":{"parts":[{"text":"a"},{}]},"contents":[]}`, `{"system_instruction":{"parts":[{"text":"a"}]},"contents":[]}`},
		{"only empty parts", `{"systemInstruction":{"role":"user","parts":[{}]},"contents":[]}`, `{"contents":[]}`},
		{"empty text is kept", `{"systemInstruction":{"parts":[{"text":""}]},"contents":[]}`, `{"systemInstruction":{"parts":[{"text":""}]},"contents":[]}`},
		{"none", `{"contents":[]}`, `{"contents":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fixSystemInstruction([]byte(tc.in)); !jsonEqual(t, got, tc.want) {
				t.Errorf("got %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestMixedPoolSignaturesCrossHosts(t *testing.T) {
	const turn = `{"role":"model","parts":[{"functionCall":{"id":"c1","name":"f","args":{}},"thoughtSignature":"%s"}]}`
	for _, tc := range []struct {
		name, kind, minted, want string
	}{
		{"Vertex to the Gemini API", kindGemini, vertexSignature, bypass},
		{"Gemini API to Vertex", kindVertexKey, geminiAPISignature, bypass},
		{"Vertex to Vertex", kindVertexKey, vertexSignature, vertexSignature},
		{"Gemini API to the Gemini API", kindGemini, geminiAPISignature, geminiAPISignature},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := geminitest.New(t)
			body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]},` + fmt.Sprintf(turn, tc.minted) + `,` +
				`{"role":"user","parts":[{"functionResponse":{"id":"c1","name":"f","response":{"ok":true}}}]}]}`
			call := sdk.Call{
				Account: protocol.Account{ID: "p", Settings: settingsFor(srv, tc.kind),
					Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}},
				Request: llm.Request{Model: "gemini-x", Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(body)}},
			}
			if err := generateTo(context.Background(), call, &recorder{}); err != nil {
				t.Fatal(err)
			}
			reqs := srv.Requests()
			if len(reqs) != 1 {
				t.Fatalf("requests %+v, want one", reqs)
			}
			var sent struct {
				Contents []struct {
					Parts []struct {
						ThoughtSignature string `json:"thoughtSignature"`
					} `json:"parts"`
				} `json:"contents"`
			}
			if err := json.Unmarshal(reqs[0].Body, &sent); err != nil || len(sent.Contents) < 2 || len(sent.Contents[1].Parts) != 1 {
				t.Fatalf("upstream got %s (%v)", reqs[0].Body, err)
			}
			if got := sent.Contents[1].Parts[0].ThoughtSignature; got != tc.want {
				t.Errorf("upstream got signature %q, want %q", got, tc.want)
			}
		})
	}
}
