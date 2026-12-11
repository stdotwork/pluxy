package main

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

func vertexKeyLogin(t *testing.T, srv *geminitest.Server, key string) error {
	t.Helper()
	set, err := readSettings(settingsFor(srv, kindVertexKey))
	if err != nil {
		t.Fatal(err)
	}
	grant, err := apiKeyLogin(context.Background(), sdk.LoginCall{Input: map[string]string{"api_key": key}}, set)
	if err == nil && (grant.Credential == nil || grant.Credential.APIKey != key) {
		t.Fatalf("grant = %+v, want the key", grant)
	}
	return err
}

func TestVertexExpressKeyIsCheckedAtSignIn(t *testing.T) {
	srv := geminitest.New(t)
	if err := vertexKeyLogin(t, srv, srv.IssueKey()); err != nil {
		t.Fatalf("a working key was refused: %v", err)
	}
	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Kind != "vertex-key" || reqs[0].Method != "countTokens" || reqs[0].Model != vertexKeyProbeModel {
		t.Fatalf("the fake got %+v, want one Vertex countTokens request", reqs)
	}
	err := vertexKeyLogin(t, srv, "AIza-not-a-vertex-key")
	sdktest.WantError(t, err, llm.CodeAuth, false)
	if e, _ := err.(*llm.Error); e == nil || e.Message != "Google refused the key" {
		t.Errorf("err = %v, want Google's refusal", err)
	}
}

func TestVertexExpressKeyAnswersThatShowTheKeyWorks(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusTooManyRequests} {
		srv := geminitest.New(t)
		srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ geminitest.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, `{"error":{"code":%d,"message":"Publisher Model %s is not available (%d)"}}`, status, vertexKeyProbeModel, status)
		}
		if err := vertexKeyLogin(t, srv, srv.IssueKey()); err != nil {
			t.Errorf("%d: %v, want the key accepted", status, err)
		}
	}
	for status, code := range map[int]string{http.StatusInternalServerError: llm.CodeUpstream, http.StatusNotFound: llm.CodeNotFound} {
		srv := geminitest.New(t)
		srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ geminitest.Request) {
			w.WriteHeader(status)
		}
		sdktest.WantError(t, vertexKeyLogin(t, srv, srv.IssueKey()), code, false)
	}
}
