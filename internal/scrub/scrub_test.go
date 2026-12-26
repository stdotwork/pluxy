package scrub

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/secretshapes"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	jwt    = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0LXVzZXIifQ.c2lnbmF0dXJlLXZhbHVlLTAxMjM0NTY3"
	openai = "sk-proj-Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z"
	gemini = "AIzaSyD-made-up-key-0123456789abcdefgh"
	xai    = "xai-Q1w2E3r4T5y6U7i8O9p0AsDfGhJkLzXcVbNm"
)

func TestTextKeepsWords(t *testing.T) {
	for _, s := range []string{
		"OAuth token has expired. Please sign in again.",
		"OAuth token has expired, please refresh",
		"Incorrect API key provided",
		"API key not valid. Please pass a valid API key.",
		"invalid x-api-key",
		"Token has been expired or revoked.",
		"invalid_grant: Token has been expired or revoked.",
		"max_tokens is too large: 999999",
		"You exceeded your current quota, please check your plan and billing details.",
		`{"error":{"code":400,"message":"API key not valid.","status":"INVALID_ARGUMENT"}}`,
		`{"token_type":"Bearer","expires_in":3600}`,
		"Bearer token required",
		"Authentication failed for this key",
		"rate limit reached for gpt-4o-mini in organization org-abc on tokens per min (TPM): Limit 30000",
		"the monkey: banana",
		"credentials: missing_or_invalid_credentials_provided",
		"open /home/alice/.config/pluxy/auth.json: permission denied",
		"POST https://api.example.com/v1/chat/completions: 404 Not Found",
		"open /tmp/customer: TOPSECRET: denied",
		"password is required",
		`{"error":{"code":"invalid_api_key","type":"invalid_request_error"}}`,
		"token: expired",
		"Incorrect API key provided: password",
		"100% of 1000000 tokens used; 50%off",
		"error_code: invalid_grant",
	} {
		if got := Text(s); got != s {
			t.Errorf("Text(%q) = %q, want it unchanged", s, got)
		}
	}
}

func TestTextRemovesSecrets(t *testing.T) {
	for _, c := range []struct{ in, want, secret string }{
		{"Incorrect API key provided: " + openai + ". You can find your API key at https://platform.example/account/api-keys.",
			"Incorrect API key provided: [redacted]. You can find your API key at https://platform.example/account/api-keys.", openai},
		{"Incorrect API key provided: sk-qVL45******************D1Vi.", "Incorrect API key provided: [redacted].", "qVL45"},
		{"Incorrect API key provided: 3*****************5.", "Incorrect API key provided: [redacted].", "3****"},
		{"Request was sent with Authorization: Bearer " + jwt, "Request was sent with Authorization: Bearer [redacted]", jwt},
		{"authorization: ApiKey SUPERSECRET1", "authorization: ApiKey [redacted]", "SUPERSECRET1"},
		{"upstream said: Bearer abcdef+TOPSECRET==", "upstream said: Bearer [redacted]", "TOPSECRET"},
		{"the access token " + jwt + " is no longer valid", "the access token [redacted] is no longer valid", jwt},
		{"key " + gemini + " is blocked", "key [redacted] is blocked", gemini},
		{"Incorrect API key provided: " + xai, "Incorrect API key provided: [redacted]", xai},
		{"refresh failed for ya29.a0AfH6SMBmadeupvalue1234567890 and 1//0gMadeUpRefresh-Token_42", "refresh failed for [redacted] and [redacted]", "a0AfH6SM"},
		{"GET https://generativelanguage.example/v1beta/models?key=" + gemini + "&alt=sse failed",
			"GET https://generativelanguage.example/v1beta/models?key=[redacted]&alt=sse failed", gemini},
		{"proxy socks5://user:hunter2@127.0.0.1:1080 refused", "proxy socks5://[redacted]@127.0.0.1:1080 refused", "hunter2"},
		{`{"error":{"message":"bad request","api_key":"k-12345678abcdef"}}`, `{"error":{"message":"bad request","api_key":"[redacted]"}}`, "12345678"},
		{`password="correct horse battery staple"`, `password="[redacted]"`, "horse"},
		{"client_secret=abcdEFGH, retry", "client_secret=[redacted], retry", "abcdEFGH"},
		{"Cookie: session=abc123; other=xyz", "Cookie: [redacted]", "abc123"},
		{"token: 1a2b3c4d5e6f7g8h", "token: [redacted]", "1a2b3c4d"},
		{"ghp_abcdefghij0123456789ABCDEFGHIJ012345 leaked", "[redacted] leaked", "ghp_abc"},
		{"authorization: ApiKey first,SECONDSECRET", "authorization: ApiKey [redacted]", "SECONDSECRET"},
		{`Authorization: Digest username="Mufasa", nonce="NONCE", response="SIG"`, "Authorization: [redacted]", "NONCE"},
		{"authorization=Bearer SUPERSECRET", "authorization=Bearer [redacted]", "SUPERSECRET"},
		{`{"authorization":"Bearer SUPERSECRET1"}`, `{"authorization":"Bearer [redacted]"}`, "SUPERSECRET"},
		{"Set-Cookie: session=SETCOOKIESECRET", "Set-Cookie: [redacted]", "SETCOOKIESECRET"},
		{"proxyconnect tcp: socks5://alice:PASSSECRET@proxy.internal:1080", "proxyconnect tcp: socks5://[redacted]@proxy.internal:1080", "PASSSECRET"},
		{"request failed: https://example.com?sig=SUPERSECRET", "request failed: https://example.com?sig=[redacted]", "SUPERSECRET"},
		{"https://example.com?x-key=SUPERSECRET", "https://example.com?x-key=[redacted]", "SUPERSECRET"},
		{"'api_key'=SUPERSECRET", "'api_key'=[redacted]", "SUPERSECRET"},
		{"private_key=PRIVATEKEYSECRET", "private_key=[redacted]", "PRIVATEKEYSECRET"},
		{"AWS_SECRET_ACCESS_KEY=SUPERSECRET", "AWS_SECRET_ACCESS_KEY=[redacted]", "SUPERSECRET"},
		{"OPENAI_KEY=SUPERSECRET and more", "OPENAI_KEY=[redacted] and more", "SUPERSECRET"},
		{"Incorrect API key provided: SUPERSECRET1", "Incorrect API key provided: [redacted]", "SUPERSECRET"},
		{"password: [hunter2]", "password: [redacted]", "hunter2"},
		{`{"password":"[hunter2]"}`, `{"password":"[redacted]"}`, "hunter2"},
		{"api_key=[Ab3Cd5Ef7Gh9Ij]", "api_key=[redacted]", "Ab3Cd5"},
		{"https://x.test/cb#access_token=Ab3Cd5Ef7Gh9Ij1K&token_type=Bearer", "https://x.test/cb#access_token=[redacted]&token_type=Bearer", "Ab3Cd5"},
		{"session_id=Ab3Cd5Ef7Gh9Ij1K and session-id=Zx8Cd5Ef7Gh9Ij1K", "session_id=[redacted] and session-id=[redacted]", "Cd5Ef7"},
		{"token: 12345678", "token: [redacted]", "12345678"},
		{"password = correct horse battery staple", "password = [redacted]", "horse"},
		{`oops: password="abc\"SUPERSECRET"`, `oops: password="[redacted]"`, "SUPERSECRET"},
		{`{"error":"bad","client_secret":"Zx9-short"}`, `{"error":"bad","client_secret":"[redacted]"}`, "Zx9"},
		{"device_code: 4f5g6h", "device_code: [redacted]", "4f5g6h"},
		{"bad authorization_code=abc123 given", "bad authorization_code=[redacted] given", "abc123"},
		{`{"code_verifier":"short1"}`, `{"code_verifier":"[redacted]"}`, "short1"},
	} {
		got := Text(c.in)
		if got != c.want {
			t.Errorf("Text(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
		if strings.Contains(got, c.secret) {
			t.Errorf("Text(%q) = %q still holds %q", c.in, got, c.secret)
		}
	}
}

func TestTextIsStable(t *testing.T) {
	for _, s := range []string{
		"Authorization: Bearer " + jwt,
		"Incorrect API key provided: " + openai,
		"api_key=" + gemini,
	} {
		once := Text(s)
		if twice := Text(once); twice != once {
			t.Errorf("Text(Text(%q)) = %q, want %q", s, twice, once)
		}
	}
}

func TestTextRemovesOpaqueTokens(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"session Zz9Yy8Xx7Ww6Vv5Uu4Tt3Ss2Rr1Qq0Pp9Oo8 is closed", "session [redacted] is closed"},
		{"trace 20261202142639-6f735519cbf1ddd8 failed", "trace 20261202142639-6f735519cbf1ddd8 failed"},
		{"see https://platform.example/account/organization/api-keys-and-billing-settings", "see https://platform.example/account/organization/api-keys-and-billing-settings"},
		{"model claude-3-5-sonnet-20241022-extended-thinking-preview not found", "model claude-3-5-sonnet-20241022-extended-thinking-preview not found"},
		{"Model accounts/fireworks/models/Qwen2-VL-72B-Instruct-Preview not found", "Model accounts/fireworks/models/Qwen2-VL-72B-Instruct-Preview not found"},
		{"blob aGVsbG8gd29ybGQgdGhpcyBpcyBhIHRva2Vu/Zm9vYmFyYmF6MTIzNDU2Nzg5MA== attached", "blob [redacted] attached"},
	} {
		if got := Text(c.in); got != c.want {
			t.Errorf("Text(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestError(t *testing.T) {
	e := &llm.Error{Code: llm.CodeAuth, ProviderCode: "invalid_api_key", Message: "Incorrect API key provided: " + openai,
		Raw: json.RawMessage(`{"error":{"message":"Incorrect API key provided: ` + openai + `","code":"invalid_api_key","n":12345678901234567890,"url":"https://a.example/?x=1&y=2"}}`)}
	got := Error(e)
	if got == e {
		t.Fatal("Error changed e in place")
	}
	if strings.Contains(got.Message, openai) || strings.Contains(string(got.Raw), openai) {
		t.Fatalf("Error(e) = %+v still holds the key", got)
	}
	if got.ProviderCode != "invalid_api_key" || !strings.Contains(string(got.Raw), `"code":"invalid_api_key"`) ||
		!strings.Contains(string(got.Raw), `12345678901234567890`) || !strings.Contains(string(got.Raw), `?x=1&y=2`) {
		t.Fatalf("Error(e) = %+v, %s: lost what is not secret", got, got.Raw)
	}
	if !strings.Contains(e.Message, openai) {
		t.Fatal("Error changed e's message")
	}
	plain := json.RawMessage(`{"error":{"message":"OAuth token has expired"}}`)
	if out := JSON(plain); string(out) != string(plain) {
		t.Fatalf("JSON(%s) = %s, want it as it was", plain, out)
	}
	if out := JSON(json.RawMessage("not json Bearer " + jwt)); string(out) != "not json Bearer [redacted]" {
		t.Fatalf("JSON(text) = %s", out)
	}
	if Error(nil) != nil {
		t.Fatal("Error(nil) is not nil")
	}
}

func TestJSONHidesSecretFields(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"api_key":"k-12345678abcdef","code":"invalid_api_key"}`, `{"api_key":"[redacted]","code":"invalid_api_key"}`},
		{`{"error":{"password":"hunter","code":400}}`, `{"error":{"code":400,"password":"[redacted]"}}`},
		{`{"token_type":"Bearer","code":"oauth_code_9Ab3"}`, `{"code":"[redacted]","token_type":"Bearer"}`},
	} {
		if got := string(JSON(json.RawMessage(c.in))); got != c.want {
			t.Errorf("JSON(%s) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestTextKeepsAUserNameWithoutPassword(t *testing.T) {
	for _, s := range []string{"could not reach http://a@gw.test/v1", "could not reach http://a:@gw.test/v1"} {
		if got := Text(s); got != s {
			t.Errorf("Text(%q) = %q, want it unchanged", s, got)
		}
	}
}

func TestTextFindsEscapedKeys(t *testing.T) {
	key := "sk-proj-Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z"
	var pct, uni strings.Builder
	for i := 0; i < len(key); i++ {
		fmt.Fprintf(&pct, "%%%02X", key[i])
		fmt.Fprintf(&uni, "\\u%04x", key[i])
	}
	for _, in := range []string{"bad " + pct.String(), "bad " + uni.String()} {
		got := Text(in)
		if got != "bad [redacted]" {
			t.Errorf("Text(%q) = %q, want the decoded key removed", in, got)
		}
		if Text(got) != got {
			t.Errorf("Text is not stable on %q", got)
		}
	}
	raw := json.RawMessage(`{"message":"bad ` + pct.String() + `","code":"invalid_api_key"}`)
	if got := string(JSON(raw)); strings.Contains(got, "%73%6B") || !strings.Contains(got, `"code":"invalid_api_key"`) {
		t.Errorf("JSON(%s) = %s", raw, got)
	}
}

func TestErrorBoundsWhatItScans(t *testing.T) {
	big := strings.Repeat("word ", 3*maxText/5) + "Bearer Zz9Yy8Xx7Ww6Vv5Uu4Tt3Ss2Rr1Qq0Pp9Oo8"
	got := Error(&llm.Error{Message: big, Raw: json.RawMessage(`"` + big + `"`)})
	if len(got.Message) > maxText || strings.Contains(got.Message, "Zz9Yy8") || got.Raw != nil {
		t.Fatalf("Error kept %d bytes of message and %d of raw", len(got.Message), len(got.Raw))
	}
}

func TestTextOnCloseVariants(t *testing.T) {
	key := "sk-proj-Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z"
	var pct strings.Builder
	for i := 0; i < len(key); i++ {
		fmt.Fprintf(&pct, "%%%02X", key[i])
	}
	four := pct.String()
	for range 3 {
		four = strings.ReplaceAll(four, "%", "%25")
	}
	for _, c := range []struct{ in, want string }{
		{"api_key: [redacted]Ab3Cd5Ef7Gh9", "api_key: [redacted]"},
		{"Bearer [redacted]Ab3Cd5Ef", "Bearer [redacted]"},
		{"api_key: [Ab3 Cd5 Ef7 Gh9]", "api_key: [redacted]"},
		{"token: [expired]", "token: [expired]"},
		{"Bearer [rejected]", "Bearer [rejected]"},
		{"Incorrect API key provided: [password]", "Incorrect API key provided: [password]"},
		{"prefix %FF " + pct.String(), "prefix %FF [redacted]"},
		{"used 100%20complete " + pct.String(), "used 100%20complete [redacted]"},
		{`C:\u0066older\file ` + pct.String(), `C:\u0066older\file [redacted]`},
		{"first " + pct.String() + " second " + four, "first [redacted] second " + four},
		{"https://x.test/cb#session_id=Ab3Cd5Ef7Gh9Ij1K", "https://x.test/cb#session_id=[redacted]"},
		{"error;code=invalid_api_key and done;unicode=utf-8, see #code=invalid_api_key", "error;code=invalid_api_key and done;unicode=utf-8, see #code=invalid_api_key"},
		{"https://x.test/cb?code=4/0AX4XfWhAb3Cd5Ef7Gh9&state=xyz", "https://x.test/cb?code=[redacted]&state=xyz"},
		{"?token=Ab3Cd5Ef7Gh9Ij1K;public=visible", "?token=[redacted];public=visible"},
		{"token: 1234-5678-9012 and token: +1234567890", "token: [redacted] and token: [redacted]"},
	} {
		got := Text(c.in)
		if got != c.want {
			t.Errorf("Text(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
		if again := Text(got); again != got {
			t.Errorf("Text is not stable on %q: %q", got, again)
		}
	}
}

func TestErrorDoesNotCutInsideAToken(t *testing.T) {
	const tok = "Ab3Cd5Ef7Gh9Ij1Kl2Mn4Op6Qr8St0Uv2Wx4Yz6"
	for keep := 1; keep < len(tok); keep += 7 {
		msg := strings.Repeat(" ", maxText-keep) + tok + " tail"
		got := Error(&llm.Error{Message: msg, ProviderCode: msg})
		for _, s := range []string{got.Message, got.ProviderCode} {
			if strings.Contains(s, tok[:min(keep, 4)]) || len(s) > maxText {
				t.Fatalf("with %d bytes of the token before the cut, kept %q (%d bytes)", keep, strings.TrimSpace(s), len(s))
			}
		}
	}
}

func TestErrorCutsLongPlainTextWithoutHidingIt(t *testing.T) {
	got := Error(&llm.Error{Message: strings.Repeat("<", 3*maxText)})
	if !strings.HasPrefix(got.Message, "<<<") || len(got.Message) > maxText {
		t.Fatalf("message = %.20q… (%d bytes), want the start kept", got.Message, len(got.Message))
	}
}

func TestTextOnSecretNamesEndingInCodeAndOnPlainPhrases(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"?passcode=123456", "?passcode=[redacted]"},
		{"?passcode=hunter2", "?passcode=[redacted]"},
		{"?authcode=123456", "?authcode=[redacted]"},
		{"?auth_code=123456", "?auth_code=[redacted]"},
		{"?x-auth-code=123456", "?x-auth-code=[redacted]"},
		{"?secretcode=hunter2", "?secretcode=[redacted]"},
		{"https://x.test/cb#passcode=123456", "https://x.test/cb#passcode=[redacted]"},
		{"?error_code=invalid_api_key", "?error_code=invalid_api_key"},
		{"https://x.test/cb?code=access%20denied&state=xyz", "https://x.test/cb?code=access%20denied&state=xyz"},
		{"https://x.test/cb?error_code=access%20denied", "https://x.test/cb?error_code=access%20denied"},
		{"token: access%20denied", "token: access%20denied"},
		{"Incorrect API key provided: [try again later]", "Incorrect API key provided: [try again later]"},
		{"token: [try again later]", "token: [try again later]"},
		{"token: [[expired]]", "token: [[expired]]"},
		{"?session=active", "?session=active"},
		{"?token=Ab3Cd5Ef7Gh9;Ij1Kl2Mn4Op6Qr8St", "?token=[redacted]"},
		{"?key=sk-abcdefgh; retry later", "?key=[redacted]; retry later"},
		{"?key=Ab3Cd5Ef7Gh9;code=invalid_api_key;token=Ab3Cd5Ef", "?key=[redacted];code=invalid_api_key;token=[redacted]"},
		{"failed Bearer http://user:Sup3rSecret@example.com/v1 refused", "failed Bearer http://[redacted]@example.com/v1 refused"},
		{"the access token http://user:Sup3rSecret@example.com/v1 is closed", "the access token http://[redacted]@example.com/v1 is closed"},
		{"api_key=http://user:Sup3rSecret@example.com/v1 failed", "api_key=http://[redacted]@example.com/v1 failed"},
		{"bad %73%6B-pr,%6F%6A-Ab3dEf6hIj9k", "bad [redacted]"},
		{"invalid session token [redacted]… (truncated)", "invalid session token [redacted]… (truncated)"},
		{"api_key=[redacted]… (truncated)", "api_key=[redacted]… (truncated)"},
		{"password: [redacted]…", "password: [redacted]…"},
		{"password: [redacted]… (truncated)", "password: [redacted]… (truncated)"},
		{"password: [redacted]Ab3Cd5Ef7Gh9 more", "password: [redacted]"},
		{`bad sk-p"%72oj-Ab3dEf6hIj9k`, "bad [redacted]"},
	} {
		got := Text(c.in)
		if got != c.want {
			t.Errorf("Text(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
		if again := Text(got); again != got {
			t.Errorf("Text is not stable on %q: %q", got, again)
		}
	}
}

func TestErrorKeepsTheCharacterAtTheCut(t *testing.T) {
	for _, c := range []struct{ fill, head, gone string }{
		{" ", "http://user:Sup3rSecret@", "Sup3rSecret"},
		{"<", "http://user:Sup3rSecret@", "Sup3rSecret"},
		{" ", "Bearer " + strings.Repeat("a", 20) + "!", strings.Repeat("a", 20)},
		{"<", ",api_key=" + strings.Repeat("a", 20) + "!", strings.Repeat("a", 20)},
	} {
		msg := strings.Repeat(c.fill, maxText-len(c.head)) + c.head + strings.Repeat("b", 64)
		got := Error(&llm.Error{Message: msg, ProviderCode: msg})
		for _, s := range []string{got.Message, got.ProviderCode} {
			if strings.Contains(s, c.gone) || len(s) > maxText {
				t.Errorf("cut after %q kept %q (%d bytes)", c.head, s[max(0, len(s)-80):], len(s))
			}
		}
	}
	msg := strings.Repeat("é", maxText/2) + "x"
	if got := Error(&llm.Error{Message: msg}).Message; !utf8.ValidString(got) || len(got) > maxText+1 {
		t.Errorf("cut inside a character: valid %v, %d bytes", utf8.ValidString(got), len(got))
	}
}

func TestTextNeverLeaksASecretOfAKnownShape(t *testing.T) {
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 10, Rounds: 1000, Secrets: 3, Dress: secretshapes.Shaped, Excuse: secretshapes.KnownScrubLeak, Piece: 4}, func(c secretshapes.LeakCase) []string {
		return []string{Text(c.Text)}
	})
}

func TestErrorNeverLeaksASecretAtTheCut(t *testing.T) {
	var seen string
	var shift int
	excuse := func(_ string, at [2]int) bool {
		return at[0]+shift >= 0 && secretshapes.KnownScrubLeak(seen, [2]int{min(at[0]+shift, len(seen)), min(at[1]+shift, len(seen))})
	}
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 11, Rounds: 40, Secrets: 2, Dress: secretshapes.Shaped, Excuse: excuse, Piece: 4}, func(c secretshapes.LeakCase) []string {
		k := c.Rand.IntN(len(c.Dressed))
		from, at := c.Dressed[k][0], c.Spans[k]
		cut := at[0] + 1 + c.Rand.IntN(at[1]-at[0]-1)
		fill := []string{".", ".", ".", "<", "<", " "}[c.Rand.IntN(6)]
		msg := strings.Repeat(fill, maxText-(cut-from)-1) + "(" + c.Text[from:]
		seen, shift = capped(msg), maxText-cut
		var got string
		if c.Rand.IntN(2) == 0 {
			got = Error(&llm.Error{Message: msg}).Message
		} else {
			got = Error(&llm.Error{ProviderCode: msg}).ProviderCode
		}
		if len(got) > maxText {
			t.Fatalf("Error kept %d bytes, more than %d", len(got), maxText)
		}
		return []string{got}
	})
}

func TestTextKnownLeaks(t *testing.T) {
	for _, class := range secretshapes.ScrubLeaks {
		for _, ex := range class.Examples {
			i := strings.Index(ex.In, ex.Secret)
			if at := [2]int{i, i + len(ex.Secret)}; !class.Near(ex.In, at) || !secretshapes.KnownScrubLeak(ex.In, at) {
				t.Errorf("class %q does not excuse its own example %q", class.Name, ex.In)
			}
			if got := Text(ex.In); !strings.Contains(got, ex.Secret) {
				t.Errorf("Text(%q) = %q no longer shows %q: if no example of %q leaks any more, delete the class from secretshapes.ScrubLeaks so the never-leaks properties stop excusing leaks there", ex.In, got, ex.Secret, class.Name)
			}
		}
	}
}

func TestScrubLeakModelMatchesScrub(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "scrub.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == "once" {
			ast.Inspect(f.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && strings.HasPrefix(sel.Sel.Name, "ReplaceAll") {
						order = append(order, sel.X.(*ast.Ident).Name)
					}
				}
				return true
			})
		}
	}
	var model []string
	for _, p := range secretshapes.ScrubPasses {
		model = append(model, p.Name)
	}
	if !slices.Equal(order, model) {
		t.Fatalf("once runs %v, secretshapes.ScrubPasses models %v", order, model)
	}
	compiled := map[string]string{
		"userinfo": userinfo.String(), "queryValue": queryValue.String(), "cookieLine": cookieLine.String(),
		"authLine": authLine.String(), "passLine": passLine.String(), "labelled": labelled.String(),
		"scheme": scheme.String(), "tokenShape": tokenShape.String(), "opaque": opaque.String(),
	}
	for _, p := range secretshapes.ScrubPasses {
		if compiled[p.Name] != p.Pattern {
			t.Errorf("secretshapes models %s as %q, scrub has %q", p.Name, p.Pattern, compiled[p.Name])
		}
	}
	if nextParam.String() != secretshapes.ScrubNextParam {
		t.Errorf("secretshapes models nextParam as %q, scrub has %q", secretshapes.ScrubNextParam, nextParam.String())
	}
}

func TestAnthropicIDsAreNotSecrets(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"no batch msgbatch_01HkcTjaV5uDC8jWR4ZsDV8d", "File `file_011CNha8iCJcU1wXNR6q4V8w4V8w` not found."} {
		if got := Text(s); got != s {
			t.Errorf("Text(%q) = %q, want it unchanged", s, got)
		}
	}
	if s := "x_01HkcTjaV5uDC8jWR4ZsDV8dabcdefgh"; Text(s) == s {
		t.Errorf("Text(%q) left it as it is", s)
	}
}
