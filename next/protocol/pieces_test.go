package protocol

import (
	"encoding/base64"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/stdotwork/pluxy/next/internal/secretshapes"
)

func TestRemovePieces(t *testing.T) {
	const key = "sk-test-Qx7Rv2Lm9Tz4Wp8Ys3Nk6"
	for in, want := range map[string]string{
		"invalid x-api-key: " + key[:24] + "...":               "invalid x-api-key: [redacted]",
		"Incorrect API key provided: " + key[:12] + "*****Nk6": "Incorrect API key provided: [redacted]*****Nk6",
		`key Qx7\u0052v2 given`:                                "key [redacted] given",
		"key Qx7%252Fv2 given":                                 "key Qx7%252Fv2 given",
		"key Qx7R%76 given":                                    "key [redacted] given",
		"rate limited, try again in 7 seconds":                 "rate limited, try again in 7 seconds",
		"Qx7 and Rv2 and Lm9":                                  "Qx7 and Rv2 and Lm9",
	} {
		if got := RemovePieces(in, key); got != want {
			t.Errorf("RemovePieces(%q) = %q, want %q", in, got, want)
		}
	}
	if got := RemovePieces("key Qx7Rv2Lm"); got != "key Qx7Rv2Lm" {
		t.Errorf("without secrets: %q", got)
	}
	if got := RemovePieces("key abc given", "abc"); got != "key abc given" {
		t.Errorf("a secret under 4 characters: %q", got)
	}
}

var vendorKeys = &CredentialShape{KeyPrefixes: []string{
	"sk-ant-admin01-", "sk-ant-api03-", "sk-ant-oat01-", "sk-ant-ort01-", "sk-svcacct-",
	"sk-admin-", "sk-proj-", "sk-kimi-", "sk-or-v1-", "sk-ant-", "xai-", "gsk_", "sk-",
}}

func TestRemovePiecesKeepsDeclaredPrefix(t *testing.T) {
	const key = "sk-proj-Qx7Rv2Lm9Tz4Wp8Ys3Nk"
	in := "project not found for key " + key[:20] + "..."
	if got, want := vendorKeys.RemovePieces(in, key), "project not found for key [redacted]"; got != want {
		t.Errorf("RemovePieces(%q) = %q, want %q", in, got, want)
	}
	if got := vendorKeys.RemovePieces("the kimi-k2 model is busy", "sk-kimi-Ab3Cd5Ef7Gh9Ij1Kl3"); got != "the kimi-k2 model is busy" {
		t.Errorf("a word of the prefix went: %q", got)
	}
}

func TestRemovePiecesKeepsNoUndeclaredPrefix(t *testing.T) {
	const key = "sk-proj-Qx7Rv2Lm9Tz4Wp8Ys3Nk"
	in := "project not found"
	for name, shape := range map[string]*CredentialShape{
		"no shape":         nil,
		"other prefix":     {KeyPrefixes: []string{"xai-"}},
		"invalid prefixes": {KeyPrefixes: []string{"", "sk-proj-" + strings.Repeat("x", 25), "sk-proj!", "sk proj-"}},
	} {
		if got, want := shape.RemovePieces(in, key), "[redacted] not found"; got != want {
			t.Errorf("%s: RemovePieces(%q) = %q, want %q", name, in, got, want)
		}
	}
	if got, want := RemovePieces(in, key), "[redacted] not found"; got != want {
		t.Errorf("package RemovePieces(%q) = %q, want %q", in, got, want)
	}
}

func TestRemovePiecesKeyFileLines(t *testing.T) {
	const (
		line1 = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQInvaA7Zs3Lp9Qd"
		line2 = "v2Wp8Ys3Nk6Qd4Rf1Gh5Ij7Kl2Mn0Op3Qr6St9Uv8Wx1Yz4Ab5Cd7Ef0Gh2Ij5K"
		line3 = "0Zt3Xc6Vb9Nm2Qw5Er8Ty1Ui4Op7As0Df3Gh6Jk9LzXc5VbQSign5Nm1Qw4Er7Ty"
	)
	key := "-----BEGIN PRIVATE KEY-----\n" + line1 + "\n" + line2 + "\n" + line3 + "\n-----END PRIVATE KEY-----\n"
	p := AccountSecretsWith(Account{}, []string{key})
	if in := "invalid_grant (Invalid JWT Signature.)"; RemovePieces(in, p...) != in {
		t.Errorf("RemovePieces(%q) = %q, want the words kept", in, RemovePieces(in, p...))
	}
	for _, line := range []string{line1, line2, line3} {
		if got := RemovePieces(line, p...); got != Redacted {
			t.Errorf("RemovePieces(%q) = %q, want %q", line, got, Redacted)
		}
	}
	whole := "private_key: " + key
	want := "private_key: [redacted] PRIVATE [redacted]\n" + strings.Repeat(Redacted+"\n", 3) + "[redacted] PRIVATE [redacted]\n"
	if got := RemovePieces(whole, p...); got != want {
		t.Errorf("RemovePieces(%q) = %q, want %q", whole, got, want)
	}
	if half := "cut " + line2[:32]; RemovePieces(half, p...) != "cut "+Redacted {
		t.Errorf("RemovePieces(%q) = %q, want the half line removed", half, RemovePieces(half, p...))
	}
}

func TestRemovePiecesShortSecretKeepsPrefixPieces(t *testing.T) {
	const key = "sk-proj-Qx7Rv2Lm9Tz4"
	if got, want := vendorKeys.RemovePieces("project not found", key), "[redacted] not found"; got != want {
		t.Errorf("RemovePieces = %q, want %q", got, want)
	}
}

func TestPublicKeyPrefixIsTheLongestDeclared(t *testing.T) {
	const rest = "Qx7Rv2Lm9Tz4Wp8Ys3Nk"
	for in, want := range map[string]int{
		"sk-" + rest:               3,
		"sk-proj-" + rest:          8,
		"sk-svcacct-" + rest:       11,
		"sk-admin-" + rest:         9,
		"sk-ant-api03-" + rest:     13,
		"sk-ant-admin01-" + rest:   15,
		"sk-ant-oat01-" + rest:     13,
		"sk-ant-ort01-" + rest:     13,
		"sk-ant-" + rest:           7,
		"sk-kimi-" + rest:          8,
		"sk-or-v1-" + rest:         9,
		"xai-" + rest:              4,
		"gsk_" + rest:              4,
		"sk-test-" + rest:          3,
		"github_pat_" + rest:       0,
		"Sk-" + rest:               0,
		rest:                       0,
		"sk-proj-Qx7Rv2Lm9Tz4Wp8":  0,
		"sk-proj-Qx7Rv2Lm9Tz4Wp8Y": 8,
	} {
		if got := publicKeyPrefix(in, vendorKeys.keyPrefixes()); got != want {
			t.Errorf("publicKeyPrefix(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestRemovePiecesNoPrefixGuess(t *testing.T) {
	for _, c := range []struct{ secret, in, want string }{
		{"a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d", "unknown id a1b2c3d4 given", "unknown id [redacted] given"},
		{"my-team-token-Qx7Rv2Lm9Tz4Wp8Ys3", "bad team-token", "bad [redacted]"},
		{"sk-proj-abc1-Qx7Rv2Lm9Tz4Wp8Ys3", "key abc1 refused", "key [redacted] refused"},
	} {
		if got := RemovePieces(c.in, c.secret); got != c.want {
			t.Errorf("RemovePieces(%q, %q) = %q, want %q", c.in, c.secret, got, c.want)
		}
	}
}

func TestRemovePiecesKeepsRedacted(t *testing.T) {
	const key = "sk-Zredacted9Qx7Rv2Lm9Tz4"
	in := "bad key " + Redacted + " and " + key[:12]
	if got, want := RemovePieces(in, key), "bad key [redacted] and [redacted]"; got != want {
		t.Errorf("RemovePieces(%q) = %q, want %q", in, got, want)
	}
}

func TestRemovePiecesLiteralEscape(t *testing.T) {
	const key = "Zq%41Wx9Lm"
	if got, want := RemovePieces("bad key Zq%41W", key), "bad key [redacted]"; got != want {
		t.Errorf("RemovePieces = %q, want %q", got, want)
	}
}

func TestAccountSecretsSettingsURLs(t *testing.T) {
	settings := []byte(`{"token_url":"https://auth.example.com/oauth/token","auth_base_url":"https://u7Qx2Lm9Rv:p4Zw8Kt3Jn@gw.example.com/v1?sig=Sg5Tb2Nq8Vc1Xz&model=m"}`)
	got := AccountSecrets(Account{Settings: settings})
	slices.Sort(got)
	want := []string{"Sg5Tb2Nq8Vc1Xz", "p4Zw8Kt3Jn", "u7Qx2Lm9Rv"}
	if !slices.Equal(got, want) {
		t.Errorf("AccountSecrets = %q, want %q", got, want)
	}
	in := "POST https://auth.example.com/oauth/token failed: token expired"
	if out := RemovePieces(in, got...); out != in {
		t.Errorf("RemovePieces(%q) = %q", in, out)
	}
	with := AccountSecretsWith(Account{}, []string{"https://u7Qx2Lm9Rv:p4Zw8Kt3Jn@gw.example.com/v1", "Plain0Secret9Value"})
	slices.Sort(with)
	if want := []string{"Plain0Secret9Value", "p4Zw8Kt3Jn", "u7Qx2Lm9Rv"}; !slices.Equal(with, want) {
		t.Errorf("AccountSecretsWith = %q, want %q", with, want)
	}
}

func TestReplaceRuns(t *testing.T) {
	var seen [][2]string
	got := ReplaceRuns(`a %2541b \ud83d\ude00 c\/d end`, func(run, decoded string) bool {
		seen = append(seen, [2]string{run, decoded})
		return decoded == "c/d"
	})
	if got != `a %2541b \ud83d\ude00 [redacted] end` {
		t.Errorf("ReplaceRuns = %q", got)
	}
	want := [][2]string{{"a", "a"}, {"%2541b", "Ab"}, {`\ud83d\ude00`, "😀"}, {`c\/d`, "c/d"}, {"end", "end"}}
	if len(seen) != len(want) {
		t.Fatalf("runs %q, want %q", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Errorf("run %d = %q, want %q", i, seen[i], want[i])
		}
	}
}

func TestRemovePiecesOnlyPEMCountsByLines(t *testing.T) {
	for _, secret := range []string{"tok-abcdefghijklmnopqrstuvwxyz\n", "first-line-secret\nsecond-line-secret"} {
		if got := RemovePieces("key tok-a... refused", secret); strings.HasPrefix(secret, "tok-") && got != "key [redacted] refused" {
			t.Errorf("RemovePieces with %q = %q, want the 5-byte cut removed", secret, got)
		}
		if got := RemovePieces("key seco... refused", secret); !strings.HasPrefix(secret, "tok-") && got != "key [redacted] refused" {
			t.Errorf("RemovePieces with %q = %q, want the 4-byte cut removed", secret, got)
		}
	}
}

func TestRemovePiecesLongRuleIsForOneToken(t *testing.T) {
	account := func(name, value string) []string {
		return AccountSecrets(Account{Headers: map[string]string{name: value}})
	}
	longText := base64.StdEncoding.EncodeToString([]byte("a-long-service-account-name:p7Qw2Er5"))
	for _, c := range []struct {
		name    string
		secrets []string
		in      string
	}{
		{"another scheme", account("Authorization", "Token Ab3Cd5Ef7Gh9Ij1Kl3Mn5Op7Qr"), "invalid key: Ab3C given"},
		{"JSON in a header", account("Authorization", `{"api_key":"Ab3Cd5Ef","user":"svc"}`), "refused Ab3C given"},
		{"a pasted header line", []string{"Authorization: Token Ab3Cd5Ef7Gh9Ij1Kl3Mn5Op7Qr"}, "refused Ab3C given"},
		{"Basic's base64", account("Authorization", "Basic c2VydmljZS1hY2NvdW50LTE6cDdRdzJFcjU="), "invalid credential cDdR given"},
		{"URL-safe base64", []string{"c2VydmljZS1hY2NvdW50LTE6cDdRdzJFcjU-"}, "refused c2Vy given"},
		{"Basic with a Latin-1 password", []string{"c2VydmljZS1hY2NvdW50LTE66enp6enp6ek="}, "refused c2Vy given"},
		{"base64 of longer text", []string{longText}, "invalid credential " + longText[len(longText)-8:len(longText)-4] + " given"},
	} {
		if got, want := RemovePieces(c.in, c.secrets...), strings.Replace(c.in, strings.Fields(c.in)[len(strings.Fields(c.in))-2], Redacted, 1); got != want {
			t.Errorf("%s (secrets %q): RemovePieces(%q) = %q, want %q", c.name, c.secrets, c.in, got, want)
		}
	}
	const key = "Qx7Rv2Lm9Tz4Kp8Wn3Hc6Yd1Bf5Gs0Ja\n"
	if got := RemovePieces("key Qx7Rv2L given", key); got != "key Qx7Rv2L given" {
		t.Errorf("a 7-byte cut of a long token with a newline = %q, want it kept", got)
	}
	if got := RemovePieces("key Qx7Rv2Lm given", key); got != "key [redacted] given" {
		t.Errorf("an 8-byte cut of a long token with a newline = %q, want it removed", got)
	}
}

func TestRemovePiecesPEMAcrossLines(t *testing.T) {
	const (
		line1 = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQInvaA7Zs3Lp9Qd"
		line2 = "v2Wp8Ys3Nk6Qd4Rf1Gh5Ij7Kl2Mn0Op3Qr6St9Uv8Wx1Yz4Ab5Cd7Ef0Gh2Ij5K"
	)
	key := "-----BEGIN PRIVATE KEY-----\n" + line1 + "\n" + line2 + "\n-----END PRIVATE KEY-----\n"
	if in := "cut " + line1[len(line1)-5:] + line2[:5]; RemovePieces(in, key) != "cut "+Redacted {
		t.Errorf("RemovePieces(%q) = %q, want the fragment across the line break removed", in, RemovePieces(in, key))
	}
}

func TestRemovePiecesLongSecretCountsAtEightBytes(t *testing.T) {
	const long = "Qx7Rv2Lm9Tz4Wp8Ys3Nk6Df1Gh5Jc0Bv"
	if len(long) != 32 {
		t.Fatalf("test key is %d bytes", len(long))
	}
	short := long[:31]
	for _, c := range []struct {
		name, secret, in, want string
	}{
		{"7 bytes stay", long, "key Qx7Rv2L given", "key Qx7Rv2L given"},
		{"4 bytes stay", long, "key Qx7R given", "key Qx7R given"},
		{"8 bytes go", long, "key Qx7Rv2Lm given", "key [redacted] given"},
		{"8 bytes go, mid-key", long, "key Lm9Tz4Wp given", "key [redacted] given"},
		{"8 bytes with unicode escapes", long, `key Qx7Rv2Lm given`, "key [redacted] given"},
		{"7 bytes with unicode escapes stay", long, `key Qx7Rv2L given`, `key Qx7Rv2L given`},
		{"8 bytes with percent escapes", long, "key Qx7Rv2L%6d given", "key [redacted] given"},
		{"7 bytes with percent escapes stay", long, "key Qx7Rv2%4c given", "key Qx7Rv2%4c given"},
		{"31 bytes: 4 bytes go", short, "key Qx7R given", "key [redacted] given"},
		{"31 bytes and a newline: 4 bytes go", short + "\n", "key Qx7R given", "key [redacted] given"},
		{"31 bytes and a newline: 3 bytes stay", short + "\n", "key Qx7 given", "key Qx7 given"},
		{"32 bytes and a newline: 7 bytes stay", long + "\n", "key Qx7Rv2L given", "key Qx7Rv2L given"},
		{"32 bytes and a newline: 8 bytes go", long + "\r\n", "key Qx7Rv2Lm given", "key [redacted] given"},
		{"31 bytes and spaces around: 4 bytes go", "  " + short + "  ", "key Qx7R given", "key [redacted] given"},
	} {
		if got := RemovePieces(c.in, c.secret); got != c.want {
			t.Errorf("%s: RemovePieces(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestRemovePiecesLongKeyKeepsOrdinaryWords(t *testing.T) {
	const long = "sk-live-test-Qx7Rv2Lm9Tz4Wp8Ys3Nk6Df1"
	in := "test request failed: invalid x-api-key"
	if got := RemovePieces(in, long); got != in {
		t.Errorf("RemovePieces(%q) = %q, want it kept", in, got)
	}
	if got, want := RemovePieces("test request failed", "my-test-key-12"), "[redacted] request failed"; got != want {
		t.Errorf("short key: RemovePieces(%q) = %q, want %q", "test request failed", got, want)
	}
}

func TestRemovePiecesPartOfLongValueCountsByItsOwnLength(t *testing.T) {
	const part = "Qx7Rv2Lm9Tz4"
	const longPart = "Ab3Cd5Ef7Gh9Ij1Kl3Mn5Op7Qr9St1Uv3Wx"
	a := Account{Headers: map[string]string{"Cookie": "sid=" + part + "; auth=" + longPart}}
	if v := a.Headers["Cookie"]; len(v) <= 32 {
		t.Fatalf("value is %d bytes, want over 32", len(v))
	}
	secrets := AccountSecrets(a)
	if !slices.Contains(secrets, part) || !slices.Contains(secrets, longPart) {
		t.Fatalf("AccountSecrets = %q, want both parts", secrets)
	}
	for in, want := range map[string]string{
		"key Qx7R given":     "key [redacted] given",
		"key Ab3Cd5E given":  "key Ab3Cd5E given",
		"key Ab3Cd5Ef given": "key [redacted] given",
	} {
		if got := RemovePieces(in, secrets...); got != want {
			t.Errorf("RemovePieces(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRemovePiecesLongKeyWithPrefix(t *testing.T) {
	const key = "sk-proj-Qx7Rv2Lm9Tz4Wp8Ys3Nk6Df1Gh5Jc0Bv"
	for in, want := range map[string]string{
		"project not found":             "project not found",
		"key sk-proj- given":            "key sk-proj- given",
		"key sk-proj-Q given":           "key [redacted] given",
		"key roj-Qx7R given":            "key [redacted] given",
		"key -proj-Q given":             "key -proj-Q given",
		"key k-proj-Q given":            "key [redacted] given",
		"key proj-Qx7 given":            "key [redacted] given",
		"key Qx7Rv2L given":             "key Qx7Rv2L given",
		"key Qx7Rv2Lm given":            "key [redacted] given",
		"key sk-proj-Qx7Rv2Lm9Tz given": "key [redacted] given",
	} {
		if got := vendorKeys.RemovePieces(in, key); got != want {
			t.Errorf("RemovePieces(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAccountSecretsShortPartsCountWhole(t *testing.T) {
	const value = "aGVsbG8=d29ybGQ"
	for name, got := range map[string][]string{
		"header":   AccountSecrets(Account{Headers: map[string]string{"X-Api-Key": value}}),
		"proxy":    AccountSecrets(Account{ProxyURL: "http://user:" + value + "@proxy.example:8080"}),
		"settings": AccountSecrets(Account{Settings: []byte(`{"api_key":"` + value + `"}`)}),
		"with":     AccountSecretsWith(Account{}, []string{value}),
	} {
		if !slices.Equal(got, []string{value}) {
			t.Errorf("%s: AccountSecrets = %q, want [%q]", name, got, value)
		}
		if out := RemovePieces("key "+value+" refused", got...); out != "key "+Redacted+" refused" {
			t.Errorf("%s: RemovePieces = %q, want the whole value removed", name, out)
		}
	}
}

func TestAccountSecretsLongPartAndShortValueUnchanged(t *testing.T) {
	got := AccountSecrets(Account{Headers: map[string]string{"Authorization": "Bearer gw-token-12345"}})
	if !slices.Equal(got, []string{"gw-token-12345"}) {
		t.Errorf("AccountSecrets = %q, want only the token", got)
	}
	if out := RemovePieces("refuses Bearer here", got...); out != "refuses Bearer here" {
		t.Errorf("RemovePieces = %q, want Bearer kept", out)
	}
	if got := AccountSecrets(Account{Headers: map[string]string{"X-Api-Key": "abc=def"}}); len(got) != 0 {
		t.Errorf("AccountSecrets of a 7-byte value = %q, want nothing", got)
	}
}

func TestAccountSecretsCredentialPairCountsWhole(t *testing.T) {
	for _, tc := range []struct {
		name, key, value, cut string
	}{
		{"long", "QUJDREVGR0hJSktMTU5PUFI=U1RVVldYWVphYmNk", "U1RVVldYWVphYmNk", "QUJDREVGR0hJSktMTU5PUFI"},
		{"short", "aGVsbG8=d29ybGQxMjM0", "d29ybGQxMjM0", "aGVs"},
	} {
		for field, c := range map[string]Credential{
			"api_key":       {APIKey: tc.key},
			"access_token":  {AccessToken: tc.key},
			"refresh_token": {RefreshToken: tc.key},
		} {
			got := AccountSecrets(Account{Credential: &c})
			if len(got) != 2 || !slices.Contains(got, tc.key) || !slices.Contains(got, tc.value) {
				t.Errorf("%s %s: AccountSecrets = %q, want the whole key and its value", tc.name, field, got)
			}
			if out := RemovePieces("key "+tc.cut+" refused", got...); out != "key "+Redacted+" refused" {
				t.Errorf("%s %s: RemovePieces = %q, want the cut removed", tc.name, field, out)
			}
		}
	}
}

func TestAccountSecretsCredentialPairBehindPrefix(t *testing.T) {
	const pair = "aGVsbG8=d29ybGQxMjM0"
	for _, key := range []string{"Bearer " + pair, "dca:" + pair, "devin-session-token$" + pair} {
		got := AccountSecrets(Account{Credential: &Credential{APIKey: key}})
		if len(got) != 2 || !slices.Contains(got, pair) || !slices.Contains(got, "d29ybGQxMjM0") {
			t.Errorf("AccountSecrets(%q) = %q, want the pair and its value", key, got)
		}
		if out := RemovePieces("key aGVs refused", got...); out != "key "+Redacted+" refused" {
			t.Errorf("RemovePieces for %q = %q, want the cut removed", key, out)
		}
		const words = "upstream session expired, Bearer refused"
		if out := RemovePieces(words, got...); out != words {
			t.Errorf("RemovePieces for %q = %q, want the public words kept", key, out)
		}
	}
	basic := base64.StdEncoding.EncodeToString([]byte("gw-user:name=0123456789abcdef"))
	got := AccountSecrets(Account{Credential: &Credential{APIKey: "Basic " + basic}})
	if !slices.Contains(got, "name=0123456789abcdef") || !slices.Contains(got, "0123456789abcdef") {
		t.Errorf("Basic: AccountSecrets = %q, want the pair and its value", got)
	}
	if out := RemovePieces("bad name=012 refused", got...); out != "bad "+Redacted+" refused" {
		t.Errorf("Basic: RemovePieces = %q, want the cut removed", out)
	}
}

func TestAccountSecretsLongCredentialPairCountsAtEight(t *testing.T) {
	got := AccountSecrets(Account{Credential: &Credential{APIKey: "QUJDREVGR0hJSktMTU5PUFI=U1RVVldYWVphYmNk"}})
	if out := RemovePieces("bad QUJDREV refused", got...); out != "bad QUJDREV refused" {
		t.Errorf("a 7-byte cut of the name = %q, want it kept", out)
	}
	if out := RemovePieces("bad QUJDREVG refused", got...); out != "bad "+Redacted+" refused" {
		t.Errorf("an 8-byte cut of the name = %q, want it removed", out)
	}
}

func TestAccountSecretsCredentialPairUnchanged(t *testing.T) {
	got := AccountSecrets(Account{Credential: &Credential{APIKey: "a=value-one; b=value-two"}})
	if !slices.Equal(got, []string{"value-one", "value-two"}) {
		t.Errorf("cookie list: AccountSecrets = %q, want its values only", got)
	}
	for _, tok := range []string{"abcdefghijklmnop=", "abcdefghijklmnop=="} {
		if got := AccountSecrets(Account{Credential: &Credential{APIKey: tok}}); !slices.Equal(got, []string{tok}) {
			t.Errorf("AccountSecrets(%q) = %q, want it whole once", tok, got)
		}
	}
	got = AccountSecrets(Account{Credential: &Credential{APIKey: "Bearer a=value-one; b=value-two"}})
	if !slices.Equal(got, []string{"value-one", "value-two"}) {
		t.Errorf("cookie list behind a scheme: AccountSecrets = %q, want its values only", got)
	}
	for _, name := range []string{"Cookie", "cookie", "COOKIE"} {
		got = AccountSecrets(Account{Headers: map[string]string{name: "aaaaaaaa=bbbbbbbb"}})
		if !slices.Equal(got, []string{"bbbbbbbb"}) {
			t.Errorf("%s header: AccountSecrets = %q, want its value only", name, got)
		}
	}
	for name, a := range map[string]Account{
		"header":   {Headers: map[string]string{"X-Api-Key": "aaaaaaaa=bbbbbbbb"}},
		"settings": {Settings: []byte(`{"api_key":"aaaaaaaa=bbbbbbbb"}`)},
	} {
		got = AccountSecrets(a)
		slices.Sort(got)
		if !slices.Equal(got, []string{"aaaaaaaa=bbbbbbbb", "bbbbbbbb"}) {
			t.Errorf("%s: AccountSecrets = %q, want the pair and its value", name, got)
		}
	}
}

func TestSecretNameUnicodeFolding(t *testing.T) {
	for _, name := range []string{
		"pa\u017f\u017fword",
		"pa\u017fsword",
		"pas\u017fword",
		"\u017fecret",
		"client_\u017fecret",
		"X-Se\u017f\u017fion-Id",
		"pa\u017f\u017fphra\u017fe",
		"\u017fignature",
		"\u212aey",
		"X-Api-\u212aey",
		"to\u212aen",
		"Coo\u212aie",
		"PA\u017f\u017fWORD",
	} {
		if !SecretName(name) {
			t.Errorf("SecretName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{
		"model", "content-type", "user-agent", "accept", "request-id", "temperature", "stream",
		"ba\u017fe_url", "\u212aelvin",
	} {
		if SecretName(name) {
			t.Errorf("SecretName(%q) = true, want false", name)
		}
	}
	for _, name := range []string{
		"\u017fig",
		"\u017fas",
		"sa\u017f",
		"\u017fa\u017f",
		"pa\u017f\u017f",
		"pa\u017f\u017fwd",
		"pa\u017f\u017fcode",
		"client_a\u017f\u017fertion",
		"client-a\u017f\u017fertion",
		"client.a\u017f\u017fertion",
		"credential\u017f",
		"pa\u017f\u017fword",
		"\u212aey",
	} {
		if !SecretQueryName(name) {
			t.Errorf("SecretQueryName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{
		"model", "page", "limit", "format", "alt", "ba\u017fe", "\u212a", "a\u017f\u017fertion",
	} {
		if SecretQueryName(name) {
			t.Errorf("SecretQueryName(%q) = true, want false", name)
		}
	}

	settings := []byte("{\"pa\u017f\u017fword\":\"fake-folded-pw-1\",\"api_\u212aey\":\"fake-folded-key-1\",\"base_url\":\"https://gw.example/v1?pa\u017f\u017f=fake-folded-q-1&\u017fig=fake-folded-sig-1&model=gpt-fake\"}")
	got := AccountSecrets(Account{Settings: settings})
	for _, want := range []string{"fake-folded-pw-1", "fake-folded-key-1", "fake-folded-q-1", "fake-folded-sig-1"} {
		if !slices.Contains(got, want) {
			t.Errorf("AccountSecrets = %q, missing %q", got, want)
		}
	}
	if slices.Contains(got, "gpt-fake") {
		t.Errorf("AccountSecrets = %q, unexpectedly includes non-secret query value", got)
	}
}

func TestSecretNamesStaySecretUnderFolding(t *testing.T) {
	secretParts := []string{
		"auth", "key", "token", "secret", "cookie", "session", "password", "passphrase", "signature",
	}
	queryNames := []string{
		"sig", "sas", "code", "codeverifier", "pwd", "pass", "passwd", "passcode", "jwt",
		"clientassertion", "credential", "credentials",
	}
	byLower := map[byte][]rune{}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		low := strings.ToLower(string(r))
		if len(low) == 1 && low[0] >= 'a' && low[0] <= 'z' {
			byLower[low[0]] = append(byLower[low[0]], r)
		}
	}
	for _, part := range secretParts {
		for _, variant := range []string{part, strings.ToUpper(part), "X-" + part + "-Id", "my_" + part + "_1"} {
			if !SecretName(variant) {
				t.Errorf("SecretName(%q) = false, want true", variant)
			}
			if !SecretQueryName(variant) {
				t.Errorf("SecretQueryName(%q) = false, want true", variant)
			}
		}
		for i := 0; i < len(part); i++ {
			for _, r := range byLower[part[i]] {
				variant := part[:i] + string(r) + part[i+1:]
				if !SecretName(variant) {
					t.Errorf("SecretName(%q) (U+%04X) = false, want true", variant, r)
				}
			}
		}
	}
	for _, name := range queryNames {
		for _, variant := range []string{name, strings.ToUpper(name), strings.ToUpper(name[:1]) + name[1:]} {
			if !SecretQueryName(variant) {
				t.Errorf("SecretQueryName(%q) = false, want true", variant)
			}
		}
		for i := 0; i < len(name); i++ {
			for _, r := range byLower[name[i]] {
				variant := name[:i] + string(r) + name[i+1:]
				if !SecretQueryName(variant) {
					t.Errorf("SecretQueryName(%q) (U+%04X) = false, want true", variant, r)
				}
			}
		}
	}
	for _, sep := range []string{"code_verifier", "code-verifier", "code.verifier", "code verifier", "client_assertion", "client-assertion"} {
		if !SecretQueryName(sep) {
			t.Errorf("SecretQueryName(%q) = false, want true", sep)
		}
	}
}

func TestRemovePiecesNeverLeaks(t *testing.T) {
	short := func(r *rand.Rand) string { return secretshapes.RandomRun(r, 8+r.IntN(longSecret-8)) }
	long := func(r *rand.Rand) string { return secretshapes.RandomRun(r, longSecret+r.IntN(64)) }
	for _, c := range []struct {
		name string
		l    secretshapes.Leaks
	}{
		{"short", secretshapes.Leaks{Seed: 3, Secrets: 3, Secret: short, Piece: minPiece, Edges: true, Glued: true}},
		{"long", secretshapes.Leaks{Seed: 4, Secrets: 3, Secret: long, Piece: longPiece, Edges: true, Glued: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			secretshapes.NeverLeaks(t, c.l, func(c secretshapes.LeakCase) []string {
				return []string{RemovePieces(c.Text, c.Secrets...)}
			})
		})
	}
}
