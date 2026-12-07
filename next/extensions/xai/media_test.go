package main

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type endpointResult struct {
	contentType string
	body        string
	usage       *llm.Usage
	err         *llm.Error
}

type mediaRig struct {
	t    *testing.T
	ext  *host.Extension
	srv  *xaitest.Server
	cred map[string]*protocol.Credential
}

func newMediaRig(t *testing.T) *mediaRig {
	t.Helper()
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	srv := xaitest.New(t)
	access, _ := srv.Grant()
	return &mediaRig{t: t, ext: ext, srv: srv, cred: map[string]*protocol.Credential{
		protocol.CredentialAPIKey: {Kind: protocol.CredentialAPIKey, APIKey: srv.Key()},
		protocol.CredentialOAuth:  {Kind: protocol.CredentialOAuth, AccessToken: access},
	}}
}

func (r *mediaRig) call(kind, format, model string, stream bool, body string) endpointResult {
	r.t.Helper()
	req := llm.Request{Model: model, Stream: stream, Native: &llm.Native{Format: format, Body: json.RawMessage(body)}}
	s := r.ext.Endpoint(r.t.Context(), protocol.Account{ID: "xai", Settings: r.srv.Settings(), Credential: r.cred[kind]}, req)
	defer s.Close()
	var out endpointResult
	for {
		ev := s.Next()
		switch ev.Type {
		case llm.EventError:
			out.err = ev.Error
			return out
		case llm.EventResponseStart:
			var reply llm.EndpointReply
			if err := json.Unmarshal(ev.Response.Raw, &reply); err != nil {
				r.t.Fatal(err)
			}
			out.contentType = reply.ContentType
		case llm.EventNative:
			var chunk string
			if err := json.Unmarshal(ev.Raw, &chunk); err != nil {
				r.t.Fatal(err)
			}
			out.body += chunk
		}
		if ev.Terminal() {
			out.usage = ev.Usage
			return out
		}
	}
}

func (r *mediaRig) lastRequest() xaitest.Request {
	r.t.Helper()
	reqs := r.srv.Requests()
	if len(reqs) == 0 {
		r.t.Fatal("the upstream got no request")
	}
	return reqs[len(reqs)-1]
}

func wantError(t *testing.T, res endpointResult, code, scope string, retryable bool) {
	t.Helper()
	if res.err == nil || res.err.Code != code || res.err.Scope != scope || res.err.Retryable != retryable {
		t.Fatalf("error = %+v, want %s/%s retryable=%v", res.err, code, scope, retryable)
	}
}
