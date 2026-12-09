package protocol

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestRedactorEncodings(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-test/key+42"})
	for _, c := range []struct{ in, want string }{
		{"Rejected Bearer sk-test/key+42", "Rejected Bearer [redacted]"},
		{`{"message":"key sk-test\/key+42"}`, `{"message":"key [redacted]"}`},
		{"Post https://h/v1?key=sk-test%2Fkey%2B42&x=1", "Post https://h/v1?key=[redacted]&x=1"},
		{"GET /keys/sk-test%2Fkey+42", "GET /keys/[redacted]"},
		{"token c2stdGVzdC9rZXkrNDI= refused", "token [redacted] refused"},
		{"Basic dXNlcjpzay10ZXN0L2tleSs0Mg==", "Basic dXNlcjp[redacted]Mg=="},
		{"api_key kind is fine", "api_key kind is fine"},
	} {
		if got := r.String(c.in); got != c.want {
			t.Errorf("String(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRedactorEvent(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-secret-123"})
	ev := r.Event(llm.Event{Type: llm.EventError, Error: &llm.Error{
		Code:         llm.CodeAuth,
		Message:      "bad key sk-secret-123",
		ProviderCode: "sk-secret-123",
		Raw:          json.RawMessage(`{"error":{"message":"bad key sk-secret-123"}}`),
	}})
	e := ev.Error
	if e.Message != "bad key [redacted]" || e.ProviderCode != "[redacted]" || string(e.Raw) != `{"error":{"message":"bad key [redacted]"}}` {
		t.Errorf("error = %+v, raw %s", e, e.Raw)
	}
	if NewRedactor(nil).String("sk-secret-123") != "sk-secret-123" {
		t.Error("a call without a credential changed text")
	}
	ev = r.Event(llm.Event{Type: llm.EventError, Error: &llm.Error{Code: "code-sk-secret-123", Scope: "scope-sk-secret-123", Message: "m"}})
	if ev.Error.Code != Redacted || ev.Error.Scope != Redacted {
		t.Errorf("error code %q, scope %q", ev.Error.Code, ev.Error.Scope)
	}
	ev = r.Event(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Format: "fmt-sk-secret-123"}})
	if ev.Response.Format != Redacted {
		t.Errorf("response format %q", ev.Response.Format)
	}
	ev = r.Event(llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: "why-sk-secret-123"}})
	if ev.Finish.Reason != Redacted {
		t.Errorf("finish reason %q", ev.Finish.Reason)
	}
	ev = r.Event(llm.Event{Type: llm.EventItemEnd, Opaque: &llm.Opaque{Format: "fmt-sk-secret-123", Data: "d"}})
	if ev.Opaque.Format != Redacted {
		t.Errorf("opaque format %q", ev.Opaque.Format)
	}
	short := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "o"})
	if ev := short.Event(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Format: llm.FormatOpenAIResponsesCompact}}); ev.Response.Format != llm.FormatOpenAIResponsesCompact {
		t.Errorf("a defined response format became %q", ev.Response.Format)
	}
	if ev := short.Event(llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}); ev.Finish.Reason != llm.FinishStop {
		t.Errorf("a defined finish reason became %q", ev.Finish.Reason)
	}
	if ev := short.Event(llm.Event{Type: llm.EventItemEnd, Opaque: &llm.Opaque{Format: llm.FormatOpenAIResponses, Data: "d"}}); ev.Opaque.Format != llm.FormatOpenAIResponses {
		t.Errorf("a defined opaque format became %q", ev.Opaque.Format)
	}
	for _, key := range []string{"a", "it", "e"} {
		short := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: key})
		for _, code := range []string{llm.CodeRateLimit, llm.CodeAuth, llm.CodeQuota, llm.CodeUnavailable} {
			e := short.Event(llm.Event{Type: llm.EventError, Error: &llm.Error{Code: code, Scope: llm.ScopeCredential, Message: "m"}}).Error
			if e.Code != code || e.Scope != llm.ScopeCredential {
				t.Errorf("credential %q: code %q became %q, scope %q", key, code, e.Code, e.Scope)
			}
		}
	}
	ev = r.Event(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Translation: &llm.Translation{
		From: "from-sk-secret-123", To: "to-sk-secret-123",
		Losses: []llm.Loss{{Kind: "kind-sk-secret-123", Path: "messages[0].sk-secret-123", Detail: "dropped sk-secret-123"}}}}})
	tr := ev.Response.Translation
	if tr.From != "from-[redacted]" || tr.To != "to-[redacted]" || len(tr.Losses) != 1 ||
		tr.Losses[0] != (llm.Loss{Kind: "kind-[redacted]", Path: "messages[0].[redacted]", Detail: "dropped [redacted]"}) {
		t.Errorf("translation = %+v", tr)
	}
}

func TestRedactorOpaque(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialOAuth, AccessToken: "oauth-access-secret"})
	in := &llm.Opaque{Format: llm.FormatAnthropicMessages, Data: "Esig-oauth-access-secret"}
	ev := r.Event(llm.Event{Type: llm.EventItemEnd, Opaque: in})
	if ev.Opaque == nil || ev.Opaque.Data != "Esig-[redacted]" || ev.Opaque.Format != llm.FormatAnthropicMessages {
		t.Errorf("opaque = %+v, want the access token redacted", ev.Opaque)
	}
	if in.Data != "Esig-oauth-access-secret" {
		t.Error("redaction changed the caller's event")
	}
}

func TestRedactorRawDecodesEscapes(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-test/key+42"})
	for _, c := range []struct{ in, want string }{
		{`{"message":"Rejected \u0073k-test/key+42"}`, `{"message":"Rejected [redacted]"}`},
		{`{"message":"Rejected sk-test\/key\u002B42","code":"x"}`, `{"message":"Rejected [redacted]","code":"x"}`},
		{`{"message":"Rejected sk-test\/key\u002b42"}`, `{"message":"Rejected [redacted]"}`},
		{`{"m":"\u0073\u006B\u002d\u0074\u0065\u0073\u0074\u002F\u006b\u0065\u0079\u002B\u0034\u0032"}`, `{"m":"[redacted]"}`},
		{`{"\u0073k-test/key+42":1}`, `{"[redacted]":1}`},
		{`["a \"quoted\" \u0073k-test/key+42",2]`, `["a \"quoted\" [redacted]",2]`},
		{`"Rejected \u0073k-test/key+42"`, `"Rejected [redacted]"`},
		{`{"error":{"message":"{\"key\":\"\\u0073k-test/key+42\"}"}}`, `{"error":{"message":"{\"key\":\"[redacted]\"}"}}`},
		{`{"a":"caf\u00e9 <b>","b":[1, 2],"c":"\u0073k-test/key+42"}`, `{"a":"caf\u00e9 <b>","b":[1, 2],"c":"[redacted]"}`},
		{`{"system_fingerprint":"\"\\u0073k-test/key+42\""}`, `{"system_fingerprint":"\"[redacted]\""}`},
		{`{"m":"x \\u0073\\u006B-test\\/key+42"}`, `{"m":"x [redacted]"}`},
		{`{"m":"upstream said: {\"key\":\"\\u0073k-test/key+42\"}"}`, `{"m":"upstream said: {\"key\":\"[redacted]\"}"}`},
		{`{"m":"token c2stdGVzdC9rZXkrNDI\u003d refused"}`, `{"m":"token [redacted] refused"}`},
		{`{"m":"key=sk-test%2Fkey%2B42"}`, `{"m":"key=[redacted]"}`},
	} {
		ev := r.Event(llm.Event{Type: llm.EventNative, Raw: json.RawMessage(c.in)})
		if got := string(ev.Raw); got != c.want {
			t.Errorf("raw %s\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestRedactorRawNumericCredential(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "12345678"})
	for _, c := range []struct{ in, want string }{
		{`{"n":12345678}`, `{"n":0}`},
		{`{"n":12345678,"s":"\u0061"}`, `{"n":0,"s":"\u0061"}`},
		{`[1,-12345678.5e3,"a"]`, `[1,0,"a"]`},
		{`{"n":1234567}`, `{"n":1234567}`},
	} {
		ev := r.Event(llm.Event{Type: llm.EventNative, Raw: json.RawMessage(c.in)})
		if got := string(ev.Raw); got != c.want {
			t.Errorf("raw %s\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestRedactorErrorTextDecodesEscapes(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-test/key+42"})
	ev := r.Event(llm.Event{Type: llm.EventError, Error: &llm.Error{
		Message:      `Rejected {"key":"\u0073k-test/key+42"}`,
		ProviderCode: `"\u0073k-test/key+42"`,
	}})
	if ev.Error.Message != `Rejected {"key":"[redacted]"}` || ev.Error.ProviderCode != `"[redacted]"` {
		t.Errorf("message %q, provider code %q", ev.Error.Message, ev.Error.ProviderCode)
	}
}

func TestRedactorKeepsWhatIsNotTheCredential(t *testing.T) {
	raw := func(key, in string) string {
		r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: key})
		return string(r.Event(llm.Event{Type: llm.EventNative, Raw: json.RawMessage(in)}).Raw)
	}
	for _, c := range []struct{ name, key, in, want string }{
		{"other escapes", "sk-test/key+42",
			`{"m":"failed opening C:\\temp and key \\u0073k-test/key+42"}`,
			`{"m":"failed opening C:\\temp and key [redacted]"}`},
		{"number stays a number", "4242",
			`{"usage":{"input_tokens":4242,"output_tokens":7}}`,
			`{"usage":{"input_tokens":0,"output_tokens":7}}`},
		{"number in quoted JSON", "12345678", `{"m":"{\"n\":12345678}"}`, `{"m":"{\"n\":0}"}`},
		{"surrogate pair", "pa😀ss", `{"m":"upstream: pa\\ud83d\\ude00ss"}`, `{"m":"upstream: [redacted]"}`},
	} {
		if got := raw(c.key, c.in); got != c.want {
			t.Errorf("%s: raw %s\n got %s\nwant %s", c.name, c.in, got, c.want)
		}
	}
	var typed struct {
		Usage struct{ InputTokens, OutputTokens int } `json:"usage"`
	}
	if err := json.Unmarshal([]byte(raw("4242", `{"usage":{"input_tokens":4242,"output_tokens":7}}`)), &typed); err != nil {
		t.Errorf("redacted usage no longer reads as typed usage: %v", err)
	}
}

func TestRedactorPercentEncodings(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-test/key+42"})
	for _, c := range []struct{ in, want string }{
		{"key=sk-test%2fkey%2b42", "key=[redacted]"},
		{"key=sk-test%252Fkey%252B42", "key=[redacted]"},
		{"key=sk-test%252fkey%252b42&next=%2Fhome", "key=[redacted]&next=%2Fhome"},
	} {
		if got := r.String(c.in); got != c.want {
			t.Errorf("String(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRedactorLeavesOtherDataAlone(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-test/key+42"})
	for _, in := range []string{
		`{"a":"C:\\temp\t\u00e9 \ud83d\ude00 \/ %2F%2b","n":[42,-1.5e3],"s":"sk-test/key+4"}`,
		`{"m":"{\"key\":\"\\u0073k-test/key+41\"}"}`,
		`"sk-test%2Fkey%2B43"`,
	} {
		ev := r.Event(llm.Event{Type: llm.EventNative, Raw: json.RawMessage(in)})
		if string(ev.Raw) != in {
			t.Errorf("raw %s\n got %s", in, ev.Raw)
		}
		if got := r.String(in); got != in {
			t.Errorf("String(%s) = %s", in, got)
		}
	}
}

func TestRedactorLargeReplyWithoutCredentialIsCheap(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-test/key+42"})
	for name, body := range map[string][]byte{
		"plain":   largeBody(`{"type":"text","text":"Hello there, a long reply.","n":12345}`),
		"escapes": largeBody(`{"type":"text","text":"line\none \"quoted\" caf\u00e9\ttab","n":-1.5e3}`),
	} {
		var got json.RawMessage
		if n := allocated(func() { got = r.raw(body) }); n > uint64(len(body))/16 {
			t.Errorf("%s: redacting a %d-byte body allocated %d bytes", name, len(body), n)
		}
		if string(got) != string(body) {
			t.Fatalf("%s: body changed", name)
		}
		text := string(body)
		if n := allocated(func() { _ = r.String(text) }); n > uint64(len(body))/16 {
			t.Errorf("%s: redacting %d bytes of text allocated %d bytes", name, len(body), n)
		}
	}
}

func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func largeBody(item string) []byte {
	var b bytes.Buffer
	b.WriteByte('[')
	for b.Len() < 4<<20 {
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		b.WriteString(item)
	}
	b.WriteByte(']')
	return b.Bytes()
}

func BenchmarkRedactorLargeReply(b *testing.B) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-test/key+42"})
	for _, c := range []struct{ name, item string }{
		{"plain", `{"type":"text","text":"Hello there, a long reply.","n":12345}`},
		{"escapes", `{"type":"text","text":"line\none \"quoted\" caf\u00e9\ttab","n":-1.5e3}`},
		{"backslashes", `{"type":"text","text":"printf(\"%d\\n\", x); // C:\\temp"}`},
	} {
		body := largeBody(c.item)
		b.Run("raw/"+c.name, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			for range b.N {
				_ = r.raw(body)
			}
		})
		text := string(body)
		b.Run("string/"+c.name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			for range b.N {
				_ = r.String(text)
			}
		})
	}
}

func TestRedactorReviewRound2(t *testing.T) {
	raw := func(key, in string) string {
		r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: key})
		return string(r.Event(llm.Event{Type: llm.EventNative, Raw: json.RawMessage(in)}).Raw)
	}
	for _, c := range []struct{ name, key, in, want string }{
		{"json escape, then a percent sign in the key", "sk-%41tail", `{"m":"upstream: \\u0073k-%41tail"}`, `{"m":"upstream: [redacted]"}`},
		{"percent, then a surrogate pair", "pa😀ss", `{"m":"upstream: pa\\ud83d%5Cude00ss"}`, `{"m":"upstream: [redacted]"}`},
		{"other escapes in a changed string", "sk-test/key+42", `{"m":"caf\u00e9 \/home key \u0073k-test/key+42 \t done"}`, `{"m":"caf\u00e9 \/home key [redacted] \t done"}`},
		{"number in JSON after text", "12345678", `{"m":"upstream: {\"n\":12345678,\"m\":[12345678]}"}`, `{"m":"upstream: {\"n\":0,\"m\":[0]}"}`},
		{"invalid UTF-8", "pa�ss", "{\"m\":\"key pa\xffss\"}", `{"m":"key [redacted]"}`},
	} {
		if got := raw(c.key, c.in); got != c.want {
			t.Errorf("%s: raw %s\n got %s\nwant %s", c.name, c.in, got, c.want)
		}
	}
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "12345678"})
	for in, want := range map[string]string{
		`upstream: {"n":12345678}`: `upstream: {"n":0}`,
		"key 12345678 refused":     "key [redacted] refused",
	} {
		if got := r.String(in); got != want {
			t.Errorf("String(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedactorMultilineSecret(t *testing.T) {
	key := "-----BEGIN PRIVATE KEY-----\nbm90LWEtcmVhbC1rZXktb25seS1wcm9iZQ==\n-----END PRIVATE KEY-----\n"
	data, _ := json.Marshal(map[string]string{"private_key": key})
	r := NewRedactor(&Credential{Kind: "service_account", Data: data})
	for in, want := range map[string]string{
		"bm90LWEtcmVhbC1rZXktb25seS1wcm9iZQ==": "[redacted]",
		"key: " + key:                          "key: [redacted]",
		"short line\nok":                       "short line\nok",
	} {
		if got := r.String(in); got != want {
			t.Errorf("String(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedactorTrimmedSecret(t *testing.T) {
	const echoed = "upstream says bad key sk-test-abcdef123456 here"
	for stored, want := range map[string]string{
		"sk-test-abcdef123456\t":     "upstream says bad key [redacted] here",
		"\tsk-test-abcdef123456":     "upstream says bad key [redacted] here",
		"sk-test-abcdef123456\r\n":   "upstream says bad key [redacted] here",
		"\t sk-test-abcdef123456 \t": "upstream says bad key [redacted] here",
	} {
		r := NewRedactor(&Credential{Kind: "api_key", APIKey: stored})
		if got := r.String(echoed); got != want {
			t.Errorf("secret stored as %q: String(%q) = %q, want %q", stored, echoed, got, want)
		}
	}
}

func TestRedactorTrimmedSecretBelowMinimumIsKept(t *testing.T) {
	r := NewRedactor(&Credential{Kind: "api_key", APIKey: "  abc    "})
	const in = "the abc model"
	if got := r.String(in); got != in {
		t.Errorf("String(%q) = %q, want it unchanged", in, got)
	}
}

func TestRedactorReplyIdentifiers(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-secret-123"})
	start := r.Event(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "chatcmpl-sk-secret-123", Model: "sk-secret-123"}})
	if start.Response.ID != "chatcmpl-[redacted]" || start.Response.Model != "[redacted]" {
		t.Errorf("response = %+v", start.Response)
	}
	item := r.Event(llm.Event{Type: llm.EventItemStart, Item: &llm.ItemStart{Kind: llm.ItemToolCall, CallID: "call_sk-secret-123", Name: "sk-secret-123"}})
	if item.Item.CallID != "call_[redacted]" || item.Item.Name != "sk-secret-123" {
		t.Errorf("item = %+v", item.Item)
	}
	fin := r.Event(llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishOther, RawReason: "sk-secret-123"}})
	if fin.Finish.RawReason != "[redacted]" || fin.Finish.Reason != llm.FinishOther {
		t.Errorf("finish = %+v", fin.Finish)
	}
	delta := r.Event(llm.Event{Type: llm.EventTextDelta, Delta: "sk-secret-123"})
	if delta.Delta != "sk-secret-123" {
		t.Errorf("delta = %q, want generated text left alone", delta.Delta)
	}
}

func TestRedactorLongerSecretBeforeNumber(t *testing.T) {
	comma := NewRedactor(
		&Credential{Kind: CredentialAPIKey, APIKey: "31415926"},
		&Credential{Kind: CredentialAPIKey, APIKey: "31415926,xyzw"},
	)
	numbers := NewRedactor(
		&Credential{Kind: CredentialAPIKey, APIKey: "31415926"},
		&Credential{Kind: CredentialAPIKey, APIKey: "31415926,1234"},
	)
	quoted := NewRedactor(
		&Credential{Kind: CredentialAPIKey, APIKey: `1234,"xyzw"`},
		&Credential{Kind: CredentialAPIKey, APIKey: "99999999"},
	)
	for _, c := range []struct {
		r        *Redactor
		in, want string
	}{
		{quoted, `data: {"a":1234,"xyzw":1}`, `data: {"a":[redacted]:1}`},
		{comma, `{"a":31415926,xyzw}`, `{"a":0,[redacted]}`},
		{comma, `{"a":31415926,"b":1}`, `{"a":0,"b":1}`},
		{comma, `x {"a":31415926, "b":1`, `x {"a":0, "b":1`},
		{comma, `[131415926,xyzw]`, `[0,[redacted]]`},
		{comma, `[1,31415926,1]`, `[1,0,1]`},
	} {
		r := c.r
		got := r.String(c.in)
		if got != c.want {
			t.Errorf("String(%q) = %q, want %q", c.in, got, c.want)
		}
		for i := 0; i <= len(c.in); i++ {
			if body := redactPieces(t, r, []string{c.in[:i], c.in[i:]}); body != got {
				t.Errorf("%q cut at %d: body %q, String %q", c.in, i, body, got)
			}
		}
	}
	for in, want := range map[string]string{`x [31415926,1234,5]`: `x [0,0,5]`, `x [31415926,12345]`: `x [0,0]`} {
		if got := numbers.String(in); got != want {
			t.Errorf("String(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedactorShortSecretOnlyAsItself(t *testing.T) {
	for _, c := range []struct{ key, in, want string }{
		{"k", "the request broke, key k is wrong", "the request broke, key [redacted] is wrong"},
		{"o", "o: broken pipe, do not retry", "[redacted]: broken pipe, do not retry"},
		{"test", "testing failed for job xaitest-video-5 with test", "testing failed for job xaitest-video-5 with [redacted]"},
		{"hunter2", "proxy said hunter2.", "proxy said [redacted]."},
		{"hunter2", "proxy said hunter2s", "proxy said [redacted]s"},
		{"Ab3", `{"m":"bad key Ab3"}`, `{"m":"bad key [redacted]"}`},
		{"k", `brkke and k`, `brkke and [redacted]`},
		{"hunter", `{"m":"pass:\nhunter"} hunters`, `{"m":"pass:\n[redacted]"} hunters`},
		{"hunter", `pass %2Ahunter, \thunter, \u0041hunter, ahunter`, `pass %2A[redacted], \t[redacted], \u0041[redacted], ahunter`},
		{"hunter2", `{"error":"\u0041hunter2 is wrong"}`, `{"error":"\u0041[redacted] is wrong"}`},
		{"k", `{"a":"\u004Bk is bad","b":"broke"}`, `{"a":"\u004B[redacted] is bad","b":"broke"}`},
		{"k", `{"m":"\u0041%6B is bad"}`, `{"m":"\u0041[redacted] is bad"}`},
		{"test", `t%65sttest is bad, testing`, `[redacted][redacted] is bad, testing`},
		{"k", `{"error":"model \"kimi\" not found, no file named \"book\""}`, `{"error":"model \"kimi\" not found, no file named \"book\""}`},
		{"k", `{"m":"use the kit\nthen stop"}`, `{"m":"use the kit\nthen stop"}`},
		{"k", `{"m":"\u006Bit\nis bad"}`, `{"m":"[redacted]it\nis bad"}`},
		{"hunter2", `%41foohunter2 and %4Bfoohunter2`, `%41foo[redacted] and %4Bfoo[redacted]`},
	} {
		r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: c.key})
		got := r.String(c.in)
		if got != c.want {
			t.Errorf("key %q: String(%q) = %q, want %q", c.key, c.in, got, c.want)
		}
		whole := redactPieces(t, r, []string{c.in})
		for i := 0; i <= len(c.in); i++ {
			for j := i; j <= len(c.in); j++ {
				body := redactPieces(t, r, []string{c.in[:i], c.in[i:j], c.in[j:]})
				if body != whole {
					t.Errorf("key %q: %q cut at %d and %d: body %q, unsplit %q", c.key, c.in, i, j, body, whole)
				}
				if f := showsMore(r, body, got); f != "" {
					t.Errorf("key %q: %q cut at %d and %d: body %q shows %q more often than String %q", c.key, c.in, i, j, body, f, got)
				}
			}
		}
	}
}

func TestRedactorShortSecretNextToASpelledSecret(t *testing.T) {
	for _, c := range []struct {
		keys     []string
		in, want string
	}{
		{[]string{"e", "kk"}, `y %6Bke and broke`, `y [redacted][redacted] and broke`},
		{[]string{"Xy3", "31415926,xyzw"}, `314%315926,xyzwXy3 and xXy3`, `[redacted][redacted] and xXy3`},
		{[]string{"test", "a-b"}, `%61-btest`, `[redacted][redacted]`},
		{[]string{"k"}, `{"m":"\u0025fook"}`, `{"m":"\u0025foo[redacted]"}`},
	} {
		var cs []*Credential
		for _, k := range c.keys {
			cs = append(cs, &Credential{Kind: CredentialAPIKey, APIKey: k})
		}
		if got := NewRedactor(cs...).String(c.in); got != c.want {
			t.Errorf("keys %q: String(%q) = %q, want %q", c.keys, c.in, got, c.want)
		}
	}
}

func TestRedactorShortSecretInAWordTheTextNearbySettles(t *testing.T) {
	long := strings.Repeat("x", 70)
	for _, c := range []struct{ key, in, want string }{
		{"k", `{"object":"list","model":"fake-gpt","usage":{"prompt_tokens":5}}`, `{"object":"list","model":"fake-gpt","usage":{"prompt_tokens":5}}`},
		{"k", "data: {\"t\":\"the kit\"}\n\ndata: {\"t\":\"broke\"}\n\n", "data: {\"t\":\"the kit\"}\n\ndata: {\"t\":\"broke\"}\n\n"},
		{"k", "a kick and a knack", "a kick and a knack"},
		{"k", "y" + long + "kit", "y" + long + "[redacted]it"},
		{"k", "kit" + long, "[redacted]it" + long},
		{"k", "x%41yfakegpt", "x%41yfa[redacted]egpt"},
		{"k", `x\qfake`, `x\qfa[redacted]e`},
		{"k", `x\ fake`, `x\ fa[redacted]e`},
		{"k", "aw fake draw", "[redacted] fake draw"},
		{"e", "[1ee,2]", "[0,2]"},
		{"e1", "xe1-12345678,", "x[redacted]-12345678,"},
		{"e1", "xe1 12345678,", "xe1 12345678,"},
		{"tok", "token", "token"},
	} {
		r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: c.key})
		if got := r.String(c.in); got != c.want {
			t.Errorf("key %q: String(%q) = %q, want %q", c.key, c.in, got, c.want)
		}
		for i := 0; i <= len(c.in); i++ {
			for j := i; j <= len(c.in); j++ {
				if body := redactPieces(t, r, []string{c.in[:i], c.in[i:j], c.in[j:]}); body != c.want {
					t.Fatalf("key %q: %q cut at %d and %d: body %q, want %q", c.key, c.in, i, j, body, c.want)
				}
			}
		}
	}
}

func TestRedactorShortSecretWithAnotherSecretNearby(t *testing.T) {
	for _, c := range []struct {
		keys     []string
		in, want string
	}{
		{[]string{"e1", "12345678"}, "xe1 -12345678,", "xe1 -[redacted],"},
		{[]string{"e1", "12345678"}, "xe1-12345678,", "x[redacted]-[redacted],"},
		{[]string{"k", "[k]"}, "kit kat", "kit kat"},
		{[]string{"k", "x[y"}, "akb kit", "akb kit"},
		{[]string{"ok", "k"}, "book", "bo[redacted]"},
	} {
		var cs []*Credential
		for _, k := range c.keys {
			cs = append(cs, &Credential{Kind: CredentialAPIKey, APIKey: k})
		}
		r := NewRedactor(cs...)
		got := r.String(c.in)
		if got != c.want {
			t.Errorf("keys %q: String(%q) = %q, want %q", c.keys, c.in, got, c.want)
		}
		for i := 0; i <= len(c.in); i++ {
			if body := redactPieces(t, r, []string{c.in[:i], c.in[i:]}); body != got {
				t.Errorf("keys %q: %q cut at %d: body %q, String %q", c.keys, c.in, i, body, got)
			}
		}
	}
}

func TestBodyRedactorWordNextToInvalidUTF8(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "ab"})
	for _, in := range []string{
		`{"a":"\\x` + "\xff" + strings.Repeat("x", 63) + `ab"}`,
		`{"a":"\\ ` + "\xff" + strings.Repeat("x", 63) + `ab"}`,
		"z \xff" + strings.Repeat("x", 3) + "ab z",
	} {
		str := r.String(in)
		for i := 0; i <= len(in); i++ {
			if body := redactPieces(t, r, []string{in[:i], in[i:]}); showsMore(r, body, str) != "" || strings.Count(body, Redacted) < strings.Count(str, Redacted) {
				t.Fatalf("%q cut at %d: body %q shows more than String %q", in, i, body, str)
			}
		}
	}
}

func TestBodyRedactorHoldsAPieceThatEndsInAWord(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "k"})
	b := r.Body()
	if got := b.Write("the f"); got != "the f" {
		t.Fatalf("Write(%q) = %q, want it passed on", "the f", got)
	}
	if got := b.Write("ak"); got != "" {
		t.Fatalf("Write(%q) = %q, want it held until the word ends", "ak", got)
	}
	if got := b.Write("e"); got != "" {
		t.Fatalf("Write(%q) = %q, want it held until the word ends", "e", got)
	}
	if got := b.Write(" model"); got != "ake model" {
		t.Fatalf("Write(%q) = %q, want %q", " model", got, "ake model")
	}
	if got := b.Write(" tak"); got != "" {
		t.Fatalf("Write(%q) = %q, want it held until the word ends", " tak", got)
	}
	if got := b.Flush(); got != " tak" {
		t.Fatalf("Flush() = %q, want %q", got, " tak")
	}
	big := strings.Repeat("a ", maxChunk/2+1) + "k"
	b = r.Body()
	if got := b.Write(big); got != strings.Repeat("a ", maxChunk/2+1)+Redacted {
		t.Fatalf("Write of %d bytes ending in a word: got %d bytes ending %q, want it passed on with the form removed", len(big), len(got), got[max(0, len(got)-20):])
	}
}

func showsMore(r *Redactor, body, str string) string {
	b, s := shownForms(r, body), shownForms(r, str)
	for f, n := range b {
		if n > s[f] {
			return f
		}
	}
	return ""
}

func shownForms(r *Redactor, s string) map[string]int {
	s = strings.ReplaceAll(s, Redacted, "\x00")
	n := map[string]int{}
	layers := []string{s}
	for _, kind := range []int{allEscapes, jsonEscapes, percentEscapes} {
		if d, _, changed := unescapeLayer(s, nil, false, kind); changed {
			layers = append(layers, d)
		}
	}
	for _, d := range layers {
		for _, f := range r.forms {
			n[f] += strings.Count(d, f)
		}
	}
	return n
}

func TestBodyRedactorShortSecretsNeverShowMoreThanString(t *testing.T) {
	t.Parallel()
	keys := []string{"k", "e", "kk", "Ab3", "test", "hunter2", "abc def", "7", "31415926,xyzw", "abcd1234efgh", "zzzzzzzz"}
	toks := []string{"k", "a", "e", "x", "E", "Ab3", "test", "1", "-", ":", ",", "[", "]", "{", "}", `"`, " ", "\n",
		`\n`, `\t`, `\\`, `%6B`, `%6b`, `%0A`, `%20`, `\u004B`, `\u0065`, "é", "\xff", "_", "data: "}
	rng := rand.New(rand.NewPCG(3, 11))
	for range 400 {
		var ks []*Credential
		for range 1 + rng.IntN(3) {
			ks = append(ks, &Credential{Kind: CredentialAPIKey, APIKey: keys[rng.IntN(len(keys))]})
		}
		r := NewRedactor(ks...)
		var b strings.Builder
		for range 1 + rng.IntN(12) {
			if rng.IntN(4) == 0 {
				b.WriteString(ks[rng.IntN(len(ks))].APIKey)
			} else {
				b.WriteString(toks[rng.IntN(len(toks))])
			}
		}
		whole := b.String()
		str := r.String(whole)
		for i := 0; i <= len(whole); i++ {
			j := i + rng.IntN(len(whole)-i+1)
			got := redactPieces(t, r, []string{whole[:i], whole[i:j], whole[j:]})
			if f := showsMore(r, got, str); f != "" {
				t.Fatalf("%q cut at %d and %d shows %q more often than String: %q, String %q", whole, i, j, f, got, str)
			}
		}
	}
}

func TestRedactorSecretAcrossAJSONQuote(t *testing.T) {
	for _, c := range []struct {
		keys     []string
		in, want string
	}{
		{[]string{`secretkey"`}, `{"a":"xx secretkey"}`, `{"a":"xx [redacted]"}`},
		{[]string{`secretkey"`}, `{"a":"x\nsecretkey","b":1}`, `{"a":"x\n[redacted]","b":1}`},
		{[]string{`secretkey"`}, `{"a":"xésecretkey"}`, `{"a":"xé[redacted]"}`},
		{[]string{`"abcdefgh`}, `{"a":"abcdefghij"}`, `{"a":"[redacted]ij"}`},
		{[]string{`ab","cd`}, `{"x":"ab","cd":1}`, `{"x":"[redacted]","[redacted]":1}`},
		{[]string{`k"`}, `{"a":"at k"}`, `{"a":"at [redacted]"}`},
		{[]string{`k"`}, `{"a":"at %6B"}`, `{"a":"at [redacted]"}`},
		{[]string{`k"`}, `{"a":"atk"}`, `{"a":"atk"}`},
		{[]string{"kk", `k"`}, `"okkk"`, `"o[redacted][redacted]"`},
		{[]string{`secretkey"`}, `{"a":"{\"b\":\"xx secret\\u006Bey\"}"}`, `{"a":"{\"b\":\"xx [redacted]\"}"}`},
		{[]string{`secretkey"`}, `{"a":"{\"b\":\"xx secret%6Bey\"}"}`, `{"a":"{\"b\":\"xx [redacted]\"}"}`},
		{[]string{`secretkey"`}, `{"a":"{\"b\":\"{\\\"c\\\":\\\"xx secret%6Bey\\\"}\"}"}`, `{"a":"{\"b\":\"{\\\"c\\\":\\\"xx [redacted]\\\"}\"}"}`},
		{[]string{`k"`}, `{"a":"{\"b\":\"atk\"}"}`, `{"a":"{\"b\":\"atk\"}"}`},
		{[]string{`ok"`}, `{"a":"{\"b\":\"look\"}"}`, `{"a":"{\"b\":\"look\"}"}`},
	} {
		var cs []*Credential
		for _, k := range c.keys {
			cs = append(cs, &Credential{Kind: CredentialAPIKey, APIKey: k})
		}
		r := NewRedactor(cs...)
		if got := r.String(c.in); got != c.want {
			t.Errorf("keys %q: String(%q) = %q, want %q", c.keys, c.in, got, c.want)
		}
		if got := r.Raw(json.RawMessage(c.in)); string(got) != c.want || !json.Valid(got) {
			t.Errorf("keys %q: Raw(%s) = %s, want %s", c.keys, c.in, got, c.want)
		}
		for i := 0; i <= len(c.in); i++ {
			if body := redactPieces(t, r, []string{c.in[:i], c.in[i:]}); showsMore(r, body, c.want) != "" {
				t.Errorf("keys %q: %q cut at %d: body %q shows more than %q", c.keys, c.in, i, body, c.want)
			}
		}
	}
}

func TestRedactorKeepsDeeplyNestedJSONValid(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "nabcdefgh"})
	in := `{"c":"x\nabcdefgh"}`
	for depth := 1; depth <= 4; depth++ {
		inner, _ := json.Marshal(in)
		in = `{"c":` + string(inner) + `}`
		got := r.String(in)
		if raw := r.Raw(json.RawMessage(in)); string(raw) != got {
			t.Errorf("depth %d: Raw %s, String %s", depth, raw, got)
		}
		for i := 0; i <= len(in); i++ {
			if body := redactPieces(t, r, []string{in[:i], in[i:]}); showsMore(r, body, got) != "" {
				t.Errorf("depth %d: cut at %d: body %q shows more than %q", depth, i, body, got)
			}
		}
		for level := 0; level <= depth; level++ {
			var v struct{ C string }
			if err := json.Unmarshal([]byte(got), &v); err != nil {
				t.Fatalf("depth %d: level %d of %s is not JSON: %v", depth, level, got, err)
			}
			got = v.C
		}
		if got != "x"+Redacted {
			t.Errorf("depth %d: innermost value %q, want %q", depth, got, "x"+Redacted)
		}
	}
}

func TestRedactorKeyWithInvalidUTF8(t *testing.T) {
	key := "abcdRcMI\xffxyz"
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: key})
	for _, c := range []struct{ in, want string }{
		{key, Redacted},
		{"x abcdRcMI%FFxyz", "x " + Redacted},
		{"x abcdRcMI%ffxyz", "x " + Redacted},
		{`{"a":"abcdRcMI%FFxyz"}`, `{"a":"[redacted]"}`},
		{"abcdRcMI\ufffdxyz", Redacted},
		{"x " + base64.StdEncoding.EncodeToString([]byte(key)), "x " + Redacted},
	} {
		if got := r.String(c.in); got != c.want {
			t.Errorf("String(%q) = %q, want %q", c.in, got, c.want)
		}
		for i := 0; i <= len(c.in); i++ {
			if body := redactPieces(t, r, []string{c.in[:i], c.in[i:]}); body != c.want {
				t.Errorf("%q cut at %d: body %q, want %q", c.in, i, body, c.want)
			}
		}
	}
}

func TestRedactorDataStringWithInvalidUTF8(t *testing.T) {
	r := NewRedactor(&Credential{Kind: "service_account", Data: json.RawMessage("{\"t\":\"abcdRcMI\xffxyz\"}")})
	in, want := "x abcdRcMI\xffxyz and abcdRcMI%FFxyz", "x "+Redacted+" and "+Redacted
	if got := r.String(in); got != want {
		t.Errorf("String(%q) = %q, want %q", in, got, want)
	}
	for i := 0; i <= len(in); i++ {
		if body := redactPieces(t, r, []string{in[:i], in[i:]}); body != want {
			t.Errorf("cut at %d: body %q, want %q", i, body, want)
		}
	}
}

func TestBodyRedactorReachesEscapeChainsAsDeepAsString(t *testing.T) {
	t.Parallel()
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "k"})
	for n := 1; n <= maxDepth+3; n++ {
		for _, chain := range []string{
			`\` + strings.Repeat("u005C", n-1) + "u006B",
			strings.Repeat(`\`, 1<<(n-1)) + "u006B",
		} {
			for _, wrap := range []string{"%s", `{"":"%s"}`, `{"":"\"%s\""}`} {
				whole := strings.Replace(wrap, "%s", chain, 1)
				str := r.String(whole)
				if n <= maxDepth && strings.Contains(str, chain) {
					t.Errorf("String(%.40q...) = %.40q..., spelled through %d layers", whole, str, n)
				}
				for i := 0; i <= len(whole); i++ {
					if body := redactPieces(t, r, []string{whole[:i], whole[i:]}); deepShown(r, body) > deepShown(r, str) {
						t.Fatalf("%.40q... cut at %d: body %.60q... shows more than String %.60q...", whole, i, body, str)
					}
				}
			}
		}
	}
}

func deepShown(r *Redactor, s string) int {
	s = strings.ReplaceAll(s, Redacted, "\x00")
	most := 0
	seen := map[string]bool{s: true}
	for layer := []string{s}; len(layer) > 0; {
		var next []string
		for _, d := range layer {
			n := 0
			for _, f := range r.forms {
				n += strings.Count(d, f)
			}
			most = max(most, n)
			for _, kind := range []int{allEscapes, jsonEscapes, percentEscapes} {
				if e, _, changed := unescapeLayer(d, nil, false, kind); changed && !seen[e] {
					seen[e] = true
					next = append(next, e)
				}
			}
		}
		layer = next
	}
	return most
}
