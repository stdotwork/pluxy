package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func sentTier(t *testing.T, body []byte) (string, bool) {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	raw, ok := m["service_tier"]
	var tier string
	if ok {
		_ = json.Unmarshal(raw, &tier)
	}
	return tier, ok
}

func TestServiceTierSentInXAIValues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		parse   func() (llm.Request, error)
		want    string
		dropped []string
	}{
		{"chat priority", func() (llm.Request, error) {
			return openaichat.ParseRequest([]byte(`{"model":"grok-test","service_tier":"priority","messages":[{"role":"user","content":"hi"}]}`))
		}, "priority", nil},
		{"chat fast", func() (llm.Request, error) {
			return openaichat.ParseRequest([]byte(`{"model":"grok-test","service_tier":"fast","messages":[{"role":"user","content":"hi"}]}`))
		}, "priority", nil},
		{"chat default", func() (llm.Request, error) {
			return openaichat.ParseRequest([]byte(`{"model":"grok-test","service_tier":"default","messages":[{"role":"user","content":"hi"}]}`))
		}, "default", nil},
		{"chat auto", func() (llm.Request, error) {
			return openaichat.ParseRequest([]byte(`{"model":"grok-test","service_tier":"auto","messages":[{"role":"user","content":"hi"}]}`))
		}, "", []string{"service_tier"}},
		{"chat flex", func() (llm.Request, error) {
			return openaichat.ParseRequest([]byte(`{"model":"grok-test","service_tier":"flex","messages":[{"role":"user","content":"hi"}]}`))
		}, "", []string{"service_tier"}},
		{"chat scale", func() (llm.Request, error) {
			return openaichat.ParseRequest([]byte(`{"model":"grok-test","service_tier":"scale","messages":[{"role":"user","content":"hi"}]}`))
		}, "", []string{"service_tier"}},
		{"messages speed fast", func() (llm.Request, error) {
			return anthropicmessages.ParseRequest([]byte(`{"model":"grok-test","max_tokens":9,"speed":"fast","messages":[{"role":"user","content":"hi"}]}`))
		}, "priority", nil},
		{"messages auto", func() (llm.Request, error) {
			return anthropicmessages.ParseRequest([]byte(`{"model":"grok-test","max_tokens":9,"service_tier":"auto","messages":[{"role":"user","content":"hi"}]}`))
		}, "", []string{"service_tier"}},
		{"gemini priority", func() (llm.Request, error) {
			return geminigenerate.ParseRequest("grok-test", false, []byte(`{"serviceTier":"priority","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
		}, "priority", nil},
		{"gemini flex", func() (llm.Request, error) {
			return geminigenerate.ParseRequest("grok-test", false, []byte(`{"serviceTier":"flex","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
		}, "", []string{"serviceTier"}},
		{"responses priority", func() (llm.Request, error) {
			return openairesponses.ParseRequest([]byte(`{"model":"grok-test","service_tier":"priority","input":"hi"}`))
		}, "priority", nil},
		{"responses fast", func() (llm.Request, error) {
			return openairesponses.ParseRequest([]byte(`{"model":"grok-test","service_tier":"fast","input":"hi"}`))
		}, "priority", nil},
		{"responses flex", func() (llm.Request, error) {
			return openairesponses.ParseRequest([]byte(`{"model":"grok-test","service_tier":"flex","input":"hi"}`))
		}, "", []string{"service_tier"}},
		{"responses ultrafast", func() (llm.Request, error) {
			return openairesponses.ParseRequest([]byte(`{"model":"grok-test","service_tier":"ultrafast","input":"hi"}`))
		}, "", []string{"service_tier"}},
		{"responses null", func() (llm.Request, error) {
			return openairesponses.ParseRequest([]byte(`{"model":"grok-test","service_tier":null,"input":"hi"}`))
		}, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := tc.parse()
			if err != nil {
				t.Fatal(err)
			}
			body, tr, err := buildBody(req)
			if err != nil {
				t.Fatal(err)
			}
			tier, present := sentTier(t, body)
			if tier != tc.want || present != (tc.want != "") {
				t.Errorf("service_tier = %q (present %v), want %q: %s", tier, present, tc.want, body)
			}
			if d := tr.DroppedPaths(); !slices.Equal(d, tc.dropped) {
				t.Errorf("dropped %q, want %q", d, tc.dropped)
			}
		})
	}
}

func TestVerbosityNotSent(t *testing.T) {
	req, err := openaichat.ParseRequest([]byte(`{"model":"grok-test","verbosity":"low","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, tr, err := buildBody(req)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["text"]; ok {
		t.Errorf("body has text: %s", body)
	}
	if d := tr.DroppedPaths(); !slices.Equal(d, []string{"verbosity"}) {
		t.Errorf("dropped %q, want verbosity", d)
	}
}

func TestServiceTierDroppedRejectsWhenAsked(t *testing.T) {
	req, err := openairesponses.ParseRequest([]byte(`{"model":"grok-test","service_tier":"flex","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.DropPolicy = llm.DropReject
	_, _, _, err = buildRequest(req, false)
	if e, ok := err.(*llm.Error); !ok || e.Code != llm.CodeUnsupported || !slices.Equal(e.Dropped, []string{"service_tier"}) {
		t.Errorf("err = %v, want unsupported naming service_tier", err)
	}
}
