package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/internal/polltest"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestFindProjectOnboards(t *testing.T) {
	srv := agtest.New(t)
	srv.NoProject, srv.OnboardPolls = true, 1
	access, _ := srv.Grant()
	set, _ := readSettings(srv.Settings())
	polltest.Run(t, &authClient, 2*time.Second, func(t *testing.T) {
		p, err := findProject(context.Background(), set, access)
		if err != nil || p != agtest.Project {
			t.Fatalf("project %q, err %v; want %q", p, err, agtest.Project)
		}
		var onboard struct {
			TierID string `json:"tier_id"`
		}
		var polls int
		for _, r := range srv.Requests() {
			if r.Path == "/v1internal:onboardUser" {
				polls++
				_ = json.Unmarshal(r.Body, &onboard)
			}
		}
		if polls != 2 || onboard.TierID != "standard-tier" {
			t.Errorf("onboardUser polled %d times with tier %q, want 2 polls on the default tier standard-tier", polls, onboard.TierID)
		}
	})
}

func TestRefreshKeepsLogin(t *testing.T) {
	srv := agtest.New(t)
	access, rt := srv.Grant()
	data, _ := json.Marshal(credentialData{ProjectID: "kept-project"})
	c, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: srv.Settings(),
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: rt, Data: data}}})
	if err != nil {
		t.Fatal(err)
	}
	got := readData(c)
	if c.AccessToken == access || c.RefreshToken != rt || got.ProjectID != "kept-project" {
		t.Errorf("renewed credential %+v with data %+v; want a new access token, the old refresh token and the project kept", c, got)
	}
	if c.RefreshAt == 0 || c.ExpiresAt-c.RefreshAt != int64(refreshLead.Seconds()) {
		t.Errorf("refresh_at %d, expires_at %d; want renewal %v before expiry", c.RefreshAt, c.ExpiresAt, refreshLead)
	}
}

func TestRefreshUsesTheAppsClient(t *testing.T) {
	srv := agtest.New(t)
	access, rt := srv.Grant()
	data, _ := json.Marshal(map[string]string{"project_id": agtest.Project})
	c, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: srv.Settings(),
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: rt, Data: data}}})
	if err != nil {
		t.Fatalf("renewal: %v", err)
	}
	if c.AccessToken == access || c.RefreshToken != rt {
		t.Errorf("renewed credential %+v, want a new access token and the old refresh token", c)
	}
	forms := srv.TokenForms()
	if len(forms) != 1 || forms[0].Get("grant_type") != "refresh_token" ||
		forms[0].Get("client_id") != clientID || forms[0].Get("client_secret") != clientSecret {
		t.Errorf("the token endpoint saw %v, want one refresh_token request with the app's client ID and secret", forms)
	}
}

func TestRefreshDropsTheTypedSecret(t *testing.T) {
	srv := agtest.New(t)
	access, rt := srv.Grant()
	c, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: srv.Settings(),
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: rt,
			Data: json.RawMessage(`{"project_id":"kept","client_secret":"typed-by-the-user"}`)}}})
	if err != nil {
		t.Fatalf("renewal: %v", err)
	}
	if forms := srv.TokenForms(); len(forms) != 1 || forms[0].Get("client_secret") != clientSecret {
		t.Errorf("the token endpoint saw %v, want the built-in client secret", forms)
	}
	if got := readData(c); got.ProjectID != "kept" || strings.Contains(string(c.Data), "client_secret") {
		t.Errorf("renewed data %s, want the project kept and no client_secret", c.Data)
	}
}

func TestLoginAsksOnlyForAnOptionalCallbackPort(t *testing.T) {
	for _, m := range loginMethods {
		if len(m.Inputs) != 1 || m.Inputs[0].Name != "callback_port" || !m.Inputs[0].Optional {
			t.Errorf("login method %q asks for %v", m.Method, m.Inputs)
		}
	}
}

func TestRateLimitOrQuota(t *testing.T) {
	for _, c := range []struct {
		name, body string
		code       string
		waitMS     int64
		scope      string
	}{
		{"quota exhausted", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"You have exhausted your capacity.","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"QUOTA_EXHAUSTED","metadata":{"quotaResetDelay":"1h2m3s"}}]}}`, llm.CodeQuota, 3723000, llm.ScopeModel},
		{"short rate limit", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Rate limited.","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"2.5s"}]}}`, llm.CodeRateLimit, 2500, llm.ScopeModel},
		{"long rate limit", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Rate limited.","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"600s"}]}}`, llm.CodeQuota, 600000, llm.ScopeModel},
		{"wait in the message", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Please retry after 42s."}}`, llm.CodeRateLimit, 42000, llm.ScopeModel},
		{"no reason", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Resource has been exhausted (e.g. check quota)."}}`, llm.CodeRateLimit, 0, llm.ScopeModel},
		{"no reason, text names a per-day limit", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Daily limit reached for this model."}}`, llm.CodeQuota, 0, llm.ScopeModel},
		{"reason RATE_LIMIT_EXCEEDED beats the text", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Daily limit reached for this model.","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"2.5s"}]}}`, llm.CodeRateLimit, 2500, llm.ScopeModel},
		{"credits used up", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Insufficient credits.","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"INSUFFICIENT_G1_CREDITS_BALANCE"}]}}`, llm.CodeQuota, 0, llm.ScopeCredential},
	} {
		e := sdk.StatusError(http.StatusTooManyRequests, http.Header{}, []byte(c.body), statusOptions("m"))
		if e.Code != c.code || e.RetryAfterMS != c.waitMS || !e.Retryable || e.Scope != c.scope {
			t.Errorf("%s: %s after %dms (retryable %v, scope %s), want %s after %dms on the %s", c.name, e.Code, e.RetryAfterMS, e.Retryable, e.Scope, c.code, c.waitMS, c.scope)
		}
	}
}

func TestPaymentRequiredIsTheAccounts(t *testing.T) {
	body := `{"error":{"code":402,"message":"Payment required","status":"FAILED_PRECONDITION"}}`
	e := sdk.StatusError(http.StatusPaymentRequired, http.Header{}, []byte(body), statusOptions("m"))
	if e.Code != llm.CodePermission || e.Scope != llm.ScopeCredential || !e.Retryable {
		t.Errorf("402 = %+v, want a retryable permission error on the credential", e)
	}
}

func TestCleanTools(t *testing.T) {
	in := `[{"functionDeclarations":[{"name":"f","parametersJsonSchema":{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,
		"properties":{"pattern":{"type":"string","pattern":"^a"},"where":{"$ref":"#/$defs/place"},"mode":{"const":"fast"},"note":{"type":["string","null"],"description":"Optional note"}},
		"required":["where"],"$defs":{"place":{"type":"object","properties":{"city":{"type":"string","minLength":1}}}}}}]}]`
	want := `[{"functionDeclarations":[{"name":"f","parameters":{"description":"No extra properties allowed","properties":{"mode":{"description":"Allowed: fast"},
		"note":{"description":"Optional note ((nullable))","nullable":true,"type":"string"},"pattern":{"description":"pattern: ^a","type":"string"},
		"where":{"properties":{"city":{"description":"minLength: 1","type":"string"}},"type":"object"}},"required":["where"],"type":"object"}}]}]`
	var got, exp any
	cleaned, _ := cleanTools(json.RawMessage(in), false, false)
	_ = json.Unmarshal(cleaned, &got)
	_ = json.Unmarshal([]byte(want), &exp)
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(exp)
	if string(g) != string(w) {
		t.Errorf("cleaned tools\n %s\nwant\n %s", g, w)
	}
}

func TestAllOfMerged(t *testing.T) {
	for _, c := range []struct {
		name, schema                   string
		other, group, claude, response string
	}{
		{"two branches", `{"type":"object","allOf":[{"properties":{"a":{"type":"string"}},"required":["a"]},{"properties":{"b":{"type":"integer"}}}]}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"integer"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"integer"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"integer"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"integer"}},"required":["a"],"type":"object"}`},
		{"parent plus branch", `{"type":"object","properties":{"a":{"type":"string"}},"required":["a"],"allOf":[{"properties":{"b":{"type":"string"}},"required":["b"]}]}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a","b"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a","b"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a","b"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a","b"],"type":"object"}`},
		{"ref wrapper", `{"type":"object","properties":{"m":{"allOf":[{"$ref":"#/$defs/M"}],"description":"the m"}},"required":["m"],"$defs":{"M":{"type":"object","properties":{"x":{"type":"string","minLength":1}},"required":["x"]}}}`,
			`{"properties":{"m":{"description":"the m","properties":{"x":{"description":"minLength: 1","type":"string"}},"required":["x"],"type":"object"}},"required":["m"],"type":"object"}`,
			`{"properties":{"m":{"description":"the m","properties":{"x":{"description":"minLength: 1","type":"string"}},"required":["x"],"type":"object"}},"required":["m"],"type":"object"}`,
			`{"properties":{"m":{"description":"the m","properties":{"x":{"description":"minLength: 1","type":"string"}},"required":["x"],"type":"object"}},"required":["m"],"type":"object"}`,
			`{"properties":{"m":{"description":"the m","properties":{"x":{"description":"minLength: 1","type":"string"}},"required":["x"],"type":"object"}},"required":["m"],"type":"object"}`},
		{"nested", `{"allOf":[{"allOf":[{"properties":{"a":{"type":"string"}},"required":["a"]}]},{"type":"object"}]}`,
			`{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`},
		{"same property", `{"type":"object","properties":{"a":{"type":"string"}},"allOf":[{"properties":{"a":{"description":"from branch","enum":["x","y"]}},"required":["a"]}]}`,
			`{"properties":{"a":{"description":"from branch (Allowed: x, y)","type":"string"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"description":"from branch (Allowed: x, y)","type":"string"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"description":"from branch (Allowed: x, y)","type":"string"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"description":"from branch (Allowed: x, y)","enum":["x","y"],"type":"string"}},"required":["a"],"type":"object"}`},
		{"constraint parent desc", `{"type":"object","properties":{"s":{"description":"P","allOf":[{"type":"string","minLength":3}]}},"required":["s"]}`,
			`{"properties":{"s":{"description":"P","type":"string"}},"required":["s"],"type":"object"}`,
			`{"properties":{"s":{"description":"P","type":"string"}},"required":["s"],"type":"object"}`,
			`{"properties":{"s":{"description":"P","type":"string"}},"required":["s"],"type":"object"}`,
			`{"properties":{"s":{"description":"P","type":"string"}},"required":["s"],"type":"object"}`},
		{"items", `{"type":"object","properties":{"rows":{"type":"array","items":{"allOf":[{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}]}}},"required":["rows"]}`,
			`{"properties":{"rows":{"items":{"properties":{"id":{"type":"integer"}},"required":["id"],"type":"object"},"type":"array"}},"required":["rows"],"type":"object"}`,
			`{"properties":{"rows":{"items":{"properties":{"id":{"type":"integer"}},"required":["id"],"type":"object"},"type":"array"}},"required":["rows"],"type":"object"}`,
			`{"properties":{"rows":{"items":{"properties":{"id":{"type":"integer"}},"required":["id"],"type":"object"},"type":"array"}},"required":["rows"],"type":"object"}`,
			`{"properties":{"rows":{"items":{"properties":{"id":{"type":"integer"}},"required":["id"],"type":"object"},"type":"array"}},"required":["rows"],"type":"object"}`},
		{"union in branch", `{"type":"object","properties":{"v":{"allOf":[{"anyOf":[{"type":"string"},{"type":"integer"}]}],"description":"V"}},"required":["v"]}`,
			`{"properties":{"v":{"anyOf":[{"type":"string"},{"type":"integer"}],"description":"V"}},"required":["v"],"type":"object"}`,
			`{"properties":{"v":{"anyOf":[{"type":"string"},{"type":"integer"}],"description":"V"}},"required":["v"],"type":"object"}`,
			`{"properties":{"v":{"description":"V (Accepts: string | integer)","type":"string"}},"required":["v"],"type":"object"}`,
			`{"properties":{"v":{"anyOf":[{"type":"string"},{"type":"integer"}],"description":"V"}},"required":["v"],"type":"object"}`},
		{"union objects in branch", `{"type":"object","properties":{"v":{"allOf":[{"anyOf":[{"type":"object","properties":{"p":{"type":"string"}},"required":["p"]},{"type":"string"}]}]}},"required":["v"]}`,
			`{"properties":{"v":{"anyOf":[{"properties":{"p":{"type":"string"}},"required":["p"],"type":"object"},{"type":"string"}]}},"required":["v"],"type":"object"}`,
			`{"properties":{"v":{"anyOf":[{"properties":{"p":{"type":"string"}},"required":["p"],"type":"object"},{"type":"string"}]}},"required":["v"],"type":"object"}`,
			`{"properties":{"v":{"description":"Accepts: object | string","properties":{"p":{"type":"string"}},"required":["p"],"type":"object"}},"required":["v"],"type":"object"}`,
			`{"properties":{"v":{"anyOf":[{"properties":{"p":{"type":"string"}},"required":["p"],"type":"object"},{"type":"string"}]}},"required":["v"],"type":"object"}`},
		{"type list in branch", `{"type":"object","properties":{"n":{"description":"N","allOf":[{"type":["string","null"]}]}},"required":["n"]}`,
			`{"properties":{"n":{"description":"N ((nullable))","nullable":true,"type":"string"}},"required":["n"],"type":"object"}`,
			`{"properties":{"n":{"description":"N ((nullable))","nullable":true,"type":"string"}},"required":["n"],"type":"object"}`,
			`{"properties":{"n":{"description":"N ((nullable))","nullable":true,"type":"string"}},"required":["n"],"type":"object"}`,
			`{"properties":{"n":{"description":"N ((nullable))","nullable":true,"type":"string"}},"required":["n"],"type":"object"}`},
		{"if then", `{"type":"object","properties":{"k":{"type":"string"}},"required":["k"],"allOf":[{"if":{"properties":{"k":{"const":"a"}}},"then":{"required":["k"]}}]}`,
			`{"properties":{"k":{"type":"string"}},"required":["k"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"}},"required":["k"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"}},"required":["k"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"}},"required":["k"],"type":"object"}`},
		{"nothing required", `{"type":"object","allOf":[{"properties":{"a":{"type":"string"}}},{"properties":{"b":{"type":"string"}}}]}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"a":{"type":"string"},"b":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"a":{"type":"string"},"b":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"type":"object"}`},
		{"untyped", `{"allOf":[{"type":"object","properties":{"a":{"type":"string"}}}]}`,
			`{"properties":{"a":{"type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"a":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"a":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"}},"type":"object"}`},
		{"branch underscore", `{"type":"object","allOf":[{"properties":{"_":{"type":"string"}}}]}`,
			`{"properties":{"_":{"type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"string"}},"type":"object"}`},
		{"required dup", `{"type":"object","properties":{"a":{"type":"string"}},"required":["a"],"allOf":[{"required":["a","b"],"properties":{"b":{"type":"string"}}}]}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a","b"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a","b"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a","b"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["a","b"],"type":"object"}`},
		{"title ap", `{"type":"object","allOf":[{"title":"T","additionalProperties":false,"properties":{"a":{"type":"string"}},"required":["a"]}]}`,
			`{"description":"No extra properties allowed","properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"description":"No extra properties allowed","properties":{"a":{"type":"string"}},"required":["a"],"title":"T","type":"object"}`,
			`{"description":"No extra properties allowed","properties":{"a":{"type":"string"}},"required":["a"],"title":"T","type":"object"}`,
			`{"additionalProperties":false,"properties":{"a":{"type":"string"}},"required":["a"],"title":"T","type":"object"}`},
		{"descs", `{"type":"object","description":"P","allOf":[{"description":"B","properties":{"a":{"type":"string"}},"required":["a"]}]}`,
			`{"description":"P","properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"description":"P","properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"description":"P","properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"description":"P","properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`},
		{"property named allOf", `{"type":"object","properties":{"allOf":{"type":"string"}},"required":["allOf"]}`,
			`{"properties":{"allOf":{"type":"string"}},"required":["allOf"],"type":"object"}`,
			`{"properties":{"allOf":{"type":"string"}},"required":["allOf"],"type":"object"}`,
			`{"properties":{"allOf":{"type":"string"}},"required":["allOf"],"type":"object"}`,
			`{"properties":{"allOf":{"type":"string"}},"required":["allOf"],"type":"object"}`},
		{"enum in branch", `{"type":"object","properties":{"c":{"allOf":[{"type":"string","enum":["r","g"]}]}},"required":["c"]}`,
			`{"properties":{"c":{"description":"Allowed: r, g","type":"string"}},"required":["c"],"type":"object"}`,
			`{"properties":{"c":{"description":"Allowed: r, g","type":"string"}},"required":["c"],"type":"object"}`,
			`{"properties":{"c":{"description":"Allowed: r, g","type":"string"}},"required":["c"],"type":"object"}`,
			`{"properties":{"c":{"description":"Allowed: r, g","enum":["r","g"],"type":"string"}},"required":["c"],"type":"object"}`},
		{"non object item", `{"type":"object","allOf":[true,{"properties":{"a":{"type":"string"}},"required":["a"]}]}`,
			`{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"}},"required":["a"],"type":"object"}`},
		{"non-string required entries", `{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b"],"allOf":[{"required":[{},{},"a",[],[],"b","a"]}]}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b","a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b","a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b","a"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b","a"],"type":"object"}`},
		{"required only branch", `{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"}},"allOf":[{"required":["b"]}]}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b"],"type":"object"}`,
			`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"required":["b"],"type":"object"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, m := range []struct {
				name          string
				claude, group bool
				want          string
			}{{"other models", false, false, c.other}, {"Gemini 3 Pro", false, true, c.group}, {"Claude", true, true, c.claude}} {
				out, _ := cleanTools(json.RawMessage(declaration(c.schema)), m.claude, m.group)
				var tools []struct {
					Decls []struct {
						Parameters json.RawMessage `json:"parameters"`
					} `json:"functionDeclarations"`
				}
				if err := json.Unmarshal(out, &tools); err != nil || len(tools) != 1 || len(tools[0].Decls) != 1 {
					t.Fatalf("%s: cleaned tools %s (%v)", m.name, out, err)
				}
				if got := string(tools[0].Decls[0].Parameters); !sameJSON(t, got, m.want) {
					t.Errorf("%s: parameters\n %s\nwant\n %s", m.name, got, m.want)
				}
			}
			gen := map[string]json.RawMessage{"responseSchema": json.RawMessage(c.schema)}
			cleanResponseSchema(gen)
			if got := string(gen["responseSchema"]); !sameJSON(t, got, c.response) {
				t.Errorf("response schema\n %s\nwant\n %s", got, c.response)
			}
		})
	}
}

func TestTitleKept(t *testing.T) {
	for _, c := range []struct{ name, schema, response string }{
		{"root, properties and a property named title", `{"properties":{"a":{"title":"A","type":"string"},"title":{"title":"Kind","type":"string"}},"required":["a"],"title":"Resp","type":"object"}`,
			`{"properties":{"a":{"title":"A","type":"string"},"title":{"title":"Kind","type":"string"}},"required":["a"],"title":"Resp","type":"object"}`},
		{"array, items and a union of two", `{"properties":{"rows":{"items":{"properties":{"id":{"title":"Id","type":"integer"}},"title":"Row","type":"object"},"title":"Rows","type":"array"},"u":{"anyOf":[{"title":"S","type":"string"},{"title":"I","type":"integer"}],"title":"U"}},"title":"R","type":"object"}`,
			`{"properties":{"rows":{"items":{"properties":{"id":{"title":"Id","type":"integer"}},"title":"Row","type":"object"},"title":"Rows","type":"array"},"u":{"anyOf":[{"title":"S","type":"string"},{"title":"I","type":"integer"}],"title":"U"}},"title":"R","type":"object"}`},
		{"$ref target", `{"$defs":{"M":{"properties":{"x":{"type":"string"}},"title":"M","type":"object"}},"properties":{"m":{"$ref":"#/$defs/M"}},"type":"object"}`,
			`{"properties":{"m":{"properties":{"x":{"type":"string"}},"title":"M","type":"object"}},"type":"object"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			gen := map[string]json.RawMessage{"responseSchema": json.RawMessage(c.schema)}
			cleanResponseSchema(gen)
			if got := string(gen["responseSchema"]); !sameJSON(t, got, c.response) {
				t.Errorf("response schema\n %s\nwant\n %s", got, c.response)
			}
		})
	}
	in := `[{"functionDeclarations":[{"name":"f","parameters":{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]},` +
		`"response":{"type":"object","title":"Resp","properties":{"a":{"type":"string","title":"A"}},"required":["a"]}}]}]`
	for _, m := range []struct {
		name          string
		claude, group bool
		want          string
	}{
		{"other models", false, false, `{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]}`},
		{"Gemini 3 Pro", false, true, `{"type":"object","title":"Resp","properties":{"a":{"type":"string","title":"A"}},"required":["a"]}`},
		{"Claude", true, true, `{"type":"object","title":"Resp","properties":{"a":{"type":"string","title":"A"}},"required":["a"]}`},
	} {
		out, _ := cleanTools(json.RawMessage(in), m.claude, m.group)
		var tools []struct {
			Decls []struct {
				Response json.RawMessage `json:"response"`
			} `json:"functionDeclarations"`
		}
		if err := json.Unmarshal(out, &tools); err != nil || len(tools) != 1 || len(tools[0].Decls) != 1 {
			t.Fatalf("%s: cleaned tools %s (%v)", m.name, out, err)
		}
		if got := string(tools[0].Decls[0].Response); !sameJSON(t, got, m.want) {
			t.Errorf("%s: function response schema\n %s\nwant\n %s", m.name, got, m.want)
		}
	}
}

func TestConditionalsMerged(t *testing.T) {
	for _, c := range []struct {
		name, schema                   string
		other, group, claude, response string
	}{
		{"if then else", `{"else":{"properties":{"y":{"type":"integer"}},"required":["y"]},"if":{"properties":{"k":{"const":"a"}}},"properties":{"k":{"type":"string"}},"required":["k"],"then":{"properties":{"x":{"type":"string"}},"required":["x"]},"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"type":"string"},"y":{"type":"integer"}},"required":["k"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"type":"string"},"y":{"type":"integer"}},"required":["k"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"type":"string"},"y":{"type":"integer"}},"required":["k"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"type":"string"},"y":{"type":"integer"}},"required":["k"],"type":"object"}`},
		{"then only", `{"if":{"properties":{"k":{"const":"a"}}},"properties":{"k":{"type":"string"}},"then":{"properties":{"x":{"description":"X","type":"string"}}},"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"description":"X","type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"description":"X","type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"description":"X","type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"description":"X","type":"string"}},"type":"object"}`},
		{"else only", `{"else":{"properties":{"y":{"type":"integer"}}},"if":{"properties":{"k":{"const":"a"}}},"properties":{"k":{"type":"string"}},"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"y":{"type":"integer"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"y":{"type":"integer"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"y":{"type":"integer"}},"required":["_"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"y":{"type":"integer"}},"type":"object"}`},
		{"parent wins", `{"if":{"properties":{"k":{"const":"a"}}},"properties":{"k":{"description":"parent","type":"string"}},"then":{"properties":{"k":{"description":"then","type":"integer"}}},"type":"object"}`,
			`{"properties":{"k":{"description":"parent","type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"description":"parent","type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"description":"parent","type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"k":{"description":"parent","type":"string"}},"type":"object"}`},
		{"then beats else", `{"else":{"properties":{"x":{"type":"integer"}}},"if":{"properties":{"k":{"const":"a"}}},"then":{"properties":{"x":{"type":"string"}}},"type":"object"}`,
			`{"properties":{"x":{"type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"x":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"x":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"x":{"type":"string"}},"type":"object"}`},
		{"required only then", `{"if":{"properties":{"k":{"const":"a"}}},"properties":{"k":{"type":"string"},"x":{"type":"string"}},"then":{"required":["x"]},"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"type":"string"}},"type":"object"}`},
		{"nested in property", `{"properties":{"o":{"if":{"properties":{"k":{"const":"a"}}},"properties":{"k":{"type":"string"}},"then":{"properties":{"x":{"type":"string"}}},"type":"object"}},"type":"object"}`,
			`{"properties":{"o":{"properties":{"k":{"type":"string"},"x":{"type":"string"}},"type":"object"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"o":{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"type":"string"}},"required":["_"],"type":"object"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"o":{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"type":"string"}},"required":["_"],"type":"object"}},"required":["_"],"type":"object"}`,
			`{"properties":{"o":{"properties":{"k":{"type":"string"},"x":{"type":"string"}},"type":"object"}},"type":"object"}`},
		{"then inside then", `{"if":{"properties":{"a":{"const":1}}},"then":{"if":{"properties":{"x":{"const":"q"}}},"properties":{"x":{"type":"string"}},"then":{"properties":{"z":{"type":"string"}}}},"type":"object"}`,
			`{"properties":{"x":{"type":"string"},"z":{"type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"x":{"type":"string"},"z":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"x":{"type":"string"},"z":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"x":{"type":"string"},"z":{"type":"string"}},"type":"object"}`},
		{"in allOf branch", `{"allOf":[{"if":{"properties":{"k":{"const":"a"}}},"then":{"properties":{"x":{"type":"string"}}}}],"properties":{"k":{"type":"string"}},"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"x":{"type":"string"}},"type":"object"}`},
		{"property named then", `{"properties":{"else":{"type":"string"},"then":{"type":"string"}},"required":["then"],"type":"object"}`,
			`{"properties":{"else":{"type":"string"},"then":{"type":"string"}},"required":["then"],"type":"object"}`,
			`{"properties":{"else":{"type":"string"},"then":{"type":"string"}},"required":["then"],"type":"object"}`,
			`{"properties":{"else":{"type":"string"},"then":{"type":"string"}},"required":["then"],"type":"object"}`,
			`{"properties":{"else":{"type":"string"},"then":{"type":"string"}},"required":["then"],"type":"object"}`},
		{"untyped", `{"if":{"properties":{"k":{"const":"a"}}},"then":{"properties":{"x":{"type":"string"}}}}`,
			`{"properties":{"x":{"type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"x":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"x":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"x":{"type":"string"}},"type":"object"}`},
		{"then with ref and enum", `{"$defs":{"M":{"properties":{"q":{"type":"string"}},"type":"object"}},"if":{"properties":{"k":{"const":"a"}}},"properties":{"k":{"type":"string"}},"then":{"properties":{"c":{"enum":["r","g"],"type":"string"},"m":{"$ref":"#/$defs/M"}}},"type":"object"}`,
			`{"properties":{"c":{"description":"Allowed: r, g","type":"string"},"k":{"type":"string"},"m":{"properties":{"q":{"type":"string"}},"type":"object"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"c":{"description":"Allowed: r, g","type":"string"},"k":{"type":"string"},"m":{"properties":{"_":{"type":"boolean"},"q":{"type":"string"}},"required":["_"],"type":"object"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"c":{"description":"Allowed: r, g","type":"string"},"k":{"type":"string"},"m":{"properties":{"_":{"type":"boolean"},"q":{"type":"string"}},"required":["_"],"type":"object"}},"required":["_"],"type":"object"}`,
			`{"properties":{"c":{"description":"Allowed: r, g","enum":["r","g"],"type":"string"},"k":{"type":"string"},"m":{"properties":{"q":{"type":"string"}},"type":"object"}},"type":"object"}`},
		{"then with type list and union", `{"if":{"properties":{"k":{"const":"a"}}},"properties":{"k":{"type":"string"}},"then":{"properties":{"n":{"type":["string","null"]},"u":{"anyOf":[{"type":"string"},{"type":"integer"}]}}},"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"n":{"description":"(nullable)","nullable":true,"type":"string"},"u":{"anyOf":[{"type":"string"},{"type":"integer"}]}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"n":{"description":"(nullable)","nullable":true,"type":"string"},"u":{"anyOf":[{"type":"string"},{"type":"integer"}]}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"n":{"description":"(nullable)","nullable":true,"type":"string"},"u":{"description":"Accepts: string | integer","type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"},"n":{"description":"(nullable)","nullable":true,"type":"string"},"u":{"anyOf":[{"type":"string"},{"type":"integer"}]}},"type":"object"}`},
		{"then in items", `{"properties":{"rows":{"items":{"if":{"properties":{"k":{"const":"a"}}},"properties":{"k":{"type":"string"}},"then":{"properties":{"x":{"type":"string"}}},"type":"object"},"type":"array"}},"type":"object"}`,
			`{"properties":{"rows":{"items":{"properties":{"k":{"type":"string"},"x":{"type":"string"}},"type":"object"},"type":"array"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"rows":{"items":{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"type":"string"}},"required":["_"],"type":"object"},"type":"array"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"rows":{"items":{"properties":{"_":{"type":"boolean"},"k":{"type":"string"},"x":{"type":"string"}},"required":["_"],"type":"object"},"type":"array"}},"required":["_"],"type":"object"}`,
			`{"properties":{"rows":{"items":{"properties":{"k":{"type":"string"},"x":{"type":"string"}},"type":"object"},"type":"array"}},"type":"object"}`},
		{"then empty props", `{"if":{"properties":{"k":{"const":"a"}}},"then":{"properties":{}},"type":"object"}`,
			`{"type":"object"}`,
			`{"properties":{"reason":{"description":"Brief explanation of why you are calling this tool","type":"string"}},"required":["reason"],"type":"object"}`,
			`{"properties":{"reason":{"description":"Brief explanation of why you are calling this tool","type":"string"}},"required":["reason"],"type":"object"}`,
			`{"type":"object"}`},
		{"then non-object schema", `{"if":true,"properties":{"k":{"type":"string"}},"then":{"type":"object"},"type":"object"}`,
			`{"properties":{"k":{"type":"string"}},"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"_":{"type":"boolean"},"k":{"type":"string"}},"required":["_"],"type":"object"}`,
			`{"properties":{"k":{"type":"string"}},"type":"object"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, m := range []struct {
				name          string
				claude, group bool
				want          string
			}{{"other models", false, false, c.other}, {"Gemini 3 Pro", false, true, c.group}, {"Claude", true, true, c.claude}} {
				out, _ := cleanTools(json.RawMessage(declaration(c.schema)), m.claude, m.group)
				var tools []struct {
					Decls []struct {
						Parameters json.RawMessage `json:"parameters"`
					} `json:"functionDeclarations"`
				}
				if err := json.Unmarshal(out, &tools); err != nil || len(tools) != 1 || len(tools[0].Decls) != 1 {
					t.Fatalf("%s: cleaned tools %s (%v)", m.name, out, err)
				}
				if got := string(tools[0].Decls[0].Parameters); !sameJSON(t, got, m.want) {
					t.Errorf("%s: parameters\n %s\nwant\n %s", m.name, got, m.want)
				}
			}
			gen := map[string]json.RawMessage{"responseSchema": json.RawMessage(c.schema)}
			cleanResponseSchema(gen)
			if got := string(gen["responseSchema"]); !sameJSON(t, got, c.response) {
				t.Errorf("response schema\n %s\nwant\n %s", got, c.response)
			}
		})
	}
}

func TestAllOfNotAList(t *testing.T) {
	schema := `{"type":"object","properties":{"a":{"type":"string"}},"required":["a"],"allOf":{"properties":{"b":{"type":"string"}}}}`
	want := `{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]}`
	gen := map[string]json.RawMessage{"responseSchema": json.RawMessage(schema)}
	cleanResponseSchema(gen)
	if got := string(gen["responseSchema"]); !sameJSON(t, got, want) {
		t.Errorf("schema\n %s\nwant\n %s", got, want)
	}
}

func TestErrorsHideNewTokens(t *testing.T) {
	var seen string
	echo := func(path string) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != path {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			seen = tok
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": 400, "status": "INVALID_ARGUMENT",
				"message": "bad request for token " + tok + " with secret " + clientSecret}})
			return true
		}
	}
	check := func(name string, err error, secrets ...string) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		for _, s := range secrets {
			if strings.Contains(err.Error(), s) {
				t.Errorf("%s: error %q holds a secret", name, err)
			}
		}
		if !strings.Contains(err.Error(), "INVALID_ARGUMENT") {
			t.Errorf("%s: error %q lost Google's status", name, err)
		}
	}
	for _, path := range []string{"/oauth2/v2/userinfo", "/v1internal:loadCodeAssist"} {
		srv := agtest.New(t)
		srv.Answer = echo(path)
		access, rt := srv.Grant()
		set, _ := readSettings(srv.Settings())
		_, err := finishLogin(context.Background(), set, &tokenResponse{AccessToken: access, RefreshToken: rt, ExpiresIn: 3600})
		check("login "+path, err, access, rt, clientSecret)
	}
	srv := agtest.New(t)
	srv.Answer = echo("/v1internal:loadCodeAssist")
	access, rt := srv.Grant()
	data, _ := json.Marshal(credentialData{})
	_, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: srv.Settings(),
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: rt, Data: data}}})
	if seen == "" || seen == access {
		t.Fatalf("renewal sent token %q to loadCodeAssist, want a new one", seen)
	}
	check("renewal", err, seen, clientSecret)
}

func streamReply(t *testing.T, body string) ([]llm.Event, error) {
	t.Helper()
	srv := agtest.New(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, body)
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "stream", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	req := llm.Request{Model: "gemini-2.5-pro", Stream: true,
		Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)}}
	var c collect
	err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c)
	return c.events, err
}

func TestStreamErrorAfterOutput(t *testing.T) {
	text := `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"Hel"}]}}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":5}}}` + "\n\n"
	limit := `data: {"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Rate limited.","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"2.5s"}]}}` + "\n\n"
	for _, c := range []struct {
		name, body string
		retryable  bool
	}{{"first", limit, true}, {"after output", text + limit, false}} {
		_, err := streamReply(t, c.body)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeRateLimit || e.Retryable != c.retryable || e.Scope != llm.ScopeModel || e.RetryAfterMS != 2500 {
			t.Errorf("%s: err %+v, want a 2.5 s rate limit on the model with retryable %v", c.name, err, c.retryable)
		}
	}
}

func TestStreamIgnoresDone(t *testing.T) {
	body := `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}}]}}` + "\n\n" +
		"data: [DONE]\n\n" +
		`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"!"}]},"finishReason":"STOP"}]}}` + "\n\n"
	events, err := streamReply(t, body)
	if err != nil {
		t.Fatalf("stream with [DONE]: %v", err)
	}
	var text string
	for _, ev := range events {
		if ev.Type == llm.EventTextDelta {
			text += ev.Delta
		}
	}
	if text != "ok!" {
		t.Errorf("text %q, want %q", text, "ok!")
	}
}

func TestUpstreamErrorBounds(t *testing.T) {
	for _, c := range []struct {
		name, body string
		status     int
		code       string
		scope      string
	}{
		{"suspended account", `{"error":{"code":403,"message":"Your account has been suspended.","status":"PERMISSION_DENIED"}}`, http.StatusForbidden, llm.CodeAccountClosed, llm.ScopeCredential},
		{"disabled organization", `{"error":{"code":400,"message":"This organization has been disabled.","status":"INVALID_ARGUMENT"}}`, http.StatusBadRequest, llm.CodeAccountClosed, llm.ScopeCredential},
		{"disabled account", `{"error":{"code":401,"message":"Account has been disabled.","status":"UNAUTHENTICATED"}}`, http.StatusUnauthorized, llm.CodeAccountClosed, llm.ScopeCredential},
		{"other 403", `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`, http.StatusForbidden, llm.CodePermission, llm.ScopeCredential},
	} {
		if e := sdk.StatusError(c.status, nil, []byte(c.body), statusOptions("m")); e.Code != c.code || e.Scope != c.scope {
			t.Errorf("%s: %s on the %s, want %s on the %s", c.name, e.Code, e.Scope, c.code, c.scope)
		}
	}

	long := `{"error":{"code":500,"message":"` + strings.Repeat("x", 5000) + `","status":"INTERNAL"}}`
	if e := sdk.StatusError(http.StatusInternalServerError, nil, []byte(long), statusOptions("m")); len(e.Message) > sdk.MaxUpstreamText+8 {
		t.Errorf("a 5000-byte upstream message kept %d bytes, want at most about %d", len(e.Message), sdk.MaxUpstreamText)
	}

	most := sdk.MaxRetryAfter.Milliseconds()
	h := http.Header{"Retry-After": {"9223372036854776"}}
	body := `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Rate limited."}}`
	if e := sdk.StatusError(http.StatusTooManyRequests, h, []byte(body), statusOptions("m")); e.RetryAfterMS != most {
		t.Errorf("Retry-After of 2^63 ms gave a wait of %d ms, want the most a wait can be, %d", e.RetryAfterMS, most)
	}
	body = `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Quota.","details":[{"reason":"QUOTA_EXHAUSTED","metadata":{"quotaResetDelay":"100000h"}}]}}`
	if e := sdk.StatusError(http.StatusTooManyRequests, nil, []byte(body), statusOptions("m")); e.RetryAfterMS != most || e.Code != llm.CodeQuota {
		t.Errorf("a reset 100000 hours away gave %s after %d ms, want quota after %d ms", e.Code, e.RetryAfterMS, most)
	}
}

func TestSessionIDIsTheFirstUserText(t *testing.T) {
	textFirst := json.RawMessage(`[{"role":"user","parts":[{"text":"stable prompt"}]}]`)
	imageFirst := json.RawMessage(`[{"role":"user","parts":[{"inlineData":{"mimeType":"image/png","data":"AAAA"}},{"text":"stable prompt"}]},{"role":"model","parts":[{"text":"ok"}]}]`)
	a, b := sessionID(imageFirst), sessionID(imageFirst)
	if a != b || a != sessionID(textFirst) {
		t.Errorf("session IDs %s, %s and %s, want the same ID from the same first user text", a, b, sessionID(textFirst))
	}
}
