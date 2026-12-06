package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func firstError(t *testing.T, s *host.Stream) *llm.Error {
	t.Helper()
	defer s.Close()
	for {
		ev := s.Next()
		switch ev.Type {
		case llm.EventError:
			return ev.Error
		case llm.EventFinish:
			return nil
		}
	}
}

func (f restFixture) generate(t *testing.T, acct protocol.Account, body string) *llm.Error {
	t.Helper()
	req, err := geminigenerate.ParseRequest("gemini-2.5-flash", false, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return firstError(t, f.ext.Generate(context.Background(), acct, req))
}

func (f restFixture) count(t *testing.T, acct protocol.Account, body string) *llm.Error {
	t.Helper()
	req, err := geminigenerate.ParseRequest("gemini-2.5-flash", false, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return firstError(t, f.ext.CountTokens(context.Background(), acct, req))
}

func notOnThisAccount(t *testing.T, what string, e *llm.Error, status int) {
	t.Helper()
	if e == nil || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable || e.Status != status {
		t.Errorf("%s: error %+v, want retryable credential-scoped unsupported with status %d", what, e, status)
	}
}

func TestGenerateNamingAnotherKeysResourceMovesOn(t *testing.T) {
	f := newRESTFixture(t, map[string]any{"interactions": true})
	made := f.call(t, f.a, "gemini-2.5-flash", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: "cachedContents",
		Body: json.RawMessage(`{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"a long document"}]}]}`)}, nil).ok(t)
	cache, _ := made["name"].(string)
	withCache := `{"cachedContent":"` + cache + `","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	if e := f.generate(t, f.a, withCache); e != nil {
		t.Fatalf("generate with the cache on the key that made it: %+v", e)
	}
	notOnThisAccount(t, "generate with another key's cache", f.generate(t, f.b, withCache), http.StatusForbidden)
	notOnThisAccount(t, "countTokens with another key's cache", f.count(t, f.b, withCache), http.StatusForbidden)

	file := uploadDirect(t, f.srv, f.a.Credential.APIKey)
	for _, uri := range []string{geminitest.FileURI + file, file} {
		withFile := `{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"text/plain","fileUri":"` + uri + `"}},{"text":"summarise"}]}]}`
		if e := f.generate(t, f.a, withFile); e != nil {
			t.Fatalf("generate with %s on the key that uploaded it: %+v", uri, e)
		}
		notOnThisAccount(t, "generate with another key's file "+uri, f.generate(t, f.b, withFile), http.StatusForbidden)
		notOnThisAccount(t, "countTokens with another key's file "+uri, f.count(t, f.b, withFile), http.StatusForbidden)
	}

	created := f.call(t, f.a, "", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: "interactions",
		Body: json.RawMessage(`{"model":"gemini-2.5-flash","input":"hi"}`)}, nil).ok(t)
	id, _ := created["id"].(string)
	next := func(acct protocol.Account) *llm.Error {
		req := llm.Request{Model: "gemini-2.5-flash", Native: &llm.Native{Format: llm.FormatGeminiInteractions,
			Body: json.RawMessage(`{"model":"gemini-2.5-flash","input":"and then?","previous_interaction_id":"` + id + `"}`)}}
		return firstError(t, f.ext.Endpoint(context.Background(), acct, req))
	}
	if e := next(f.a); e != nil {
		t.Fatalf("Interactions create after its previous interaction on the same key: %+v", e)
	}
	notOnThisAccount(t, "Interactions create after another key's interaction", next(f.b), http.StatusNotFound)
}

func TestGenerateRefusalsThatAreNotAResourceMiss(t *testing.T) {
	f := newRESTFixture(t, nil)
	made := f.call(t, f.a, "gemini-2.5-flash", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: "cachedContents",
		Body: json.RawMessage(`{"model":"models/gemini-2.5-flash","contents":[]}`)}, nil).ok(t)
	cache, _ := made["name"].(string)
	f.srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ geminitest.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`)
	}
	e := f.generate(t, f.a, `{"cachedContent":"`+cache+`","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	if e == nil || e.Code != llm.CodePermission || e.Scope != llm.ScopeCredential {
		t.Errorf("a permission error on a request that names a cache: %+v, want the account's permission error", e)
	}
	e = f.generate(t, f.a, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	if e == nil || e.Code != llm.CodePermission {
		t.Errorf("a permission error on a request that names no resource: %+v, want the account's permission error", e)
	}

	f.srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ geminitest.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":{"code":404,"message":"models/gemini-2.5-flash is not found for API version v1beta","status":"NOT_FOUND"}}`)
	}
	e = f.generate(t, f.a, `{"cachedContent":"`+cache+`","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	if e == nil || e.Code != llm.CodeNotFound || e.Scope != llm.ScopeModel {
		t.Errorf("a model 404 on a request that names a cache: %+v, want the model's 404", e)
	}

	for _, name := range []string{"files/not", "cachedContents/c", "files/2", "files/abc"} {
		f.srv.Hold(f.a.Credential.APIKey, name)
	}
	withFile := func(uri string) string {
		return `{"contents":[{"role":"user","parts":[{"fileData":{"mimeType":"text/plain","fileUri":"` + uri + `"}},{"text":"hi"}]}]}`
	}
	for _, c := range []struct {
		name, status, body, message string
		code                        string
	}{
		{"a file id that is a word of the error", "PERMISSION_DENIED", withFile("files/not"), "The caller does not have permission", llm.CodePermission},
		{"a cache id that is part of a word of the error", "PERMISSION_DENIED", `{"cachedContent":"cachedContents/c","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			"The caller does not have permission", llm.CodePermission},
		{"a file id inside the model's name", "NOT_FOUND", withFile("files/2"), "models/gemini-2.5-flash is not found for API version v1beta", llm.CodeNotFound},
		{"a file id that begins another file's id", "PERMISSION_DENIED", withFile("files/abc"),
			"You do not have permission to access the File abc-1 or it may not exist.", llm.CodePermission},
	} {
		status := http.StatusForbidden
		if c.status == "NOT_FOUND" {
			status = http.StatusNotFound
		}
		f.srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ geminitest.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"code":%d,"message":%q,"status":%q}}`, status, c.message, c.status)
		}
		if e := f.generate(t, f.a, c.body); e == nil || e.Code != c.code {
			t.Errorf("%s: %+v, want the account's %s error", c.name, e, c.code)
		}
	}
}

func uploadDirect(t *testing.T, srv *geminitest.Server, key string) string {
	t.Helper()
	body := "--b\r\nContent-Type: application/json\r\n\r\n{\"file\":{\"displayName\":\"notes\"}}\r\n--b\r\nContent-Type: text/plain\r\n\r\nsome notes\r\n--b--\r\n"
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/upload/v1beta/files", strings.NewReader(body))
	req.Header.Set("X-Goog-Api-Key", key)
	req.Header.Set("X-Goog-Upload-Protocol", "multipart")
	req.Header.Set("Content-Type", "multipart/related; boundary=b")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		File struct{ Name string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || !strings.HasPrefix(out.File.Name, "files/") {
		t.Fatalf("upload: status %d, %v, %+v", resp.StatusCode, err, out)
	}
	return out.File.Name
}
