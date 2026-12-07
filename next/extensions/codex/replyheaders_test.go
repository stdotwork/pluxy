package main

import (
	"io"
	"maps"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestCodexReplyHeadersReachCore(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	srv := codextest.New(t)
	srv.ReplyHeaders = http.Header{}
	for k, v := range map[string]string{
		"X-Codex-Primary-Used-Percent":           "42.5",
		"X-Codex-Primary-Window-Minutes":         "300",
		"X-Codex-Primary-Reset-At":               "1796376573",
		"X-Codex-Secondary-Used-Percent":         "17",
		"X-Codex-Secondary-Window-Minutes":       "10080",
		"X-Codex-Secondary-Reset-At":             "1796669373",
		"X-Codex-Bengalfox-Primary-Used-Percent": "64",
		"X-Codex-Bengalfox-Primary-Reset-At":     "sk-leaked-piece",
		"X-Codex-Credits-Has-Credits":            "false",
		"X-Codex-Credits-Unlimited":              "False",
		"X-Codex-Credits-Balance":                "sk-leaked-piece",
		"X-Codex-Rate-Limit-Reached-Type":        "rate_limit_reached",
		"X-Codex-Limit-Name":                     "GPT-6-Luna",
		"X-Codex-Bengalfox-Limit-Name":           "GPT-5.3-Codex-Spark",
		"X-Codex-Promo-Message":                  "Upgrade now",
		"X-Codex-Active-Limit":                   "codex",
		"X-Models-Etag":                          "W/\"etag-1\"",
	} {
		srv.ReplyHeaders.Set(k, v)
	}
	want := map[string]string{
		"x-codex-primary-used-percent":           "42.5",
		"x-codex-primary-window-minutes":         "300",
		"x-codex-primary-reset-at":               "1796376573",
		"x-codex-secondary-used-percent":         "17",
		"x-codex-secondary-window-minutes":       "10080",
		"x-codex-secondary-reset-at":             "1796669373",
		"x-codex-bengalfox-primary-used-percent": "64",
		"x-codex-credits-has-credits":            "false",
		"x-codex-credits-unlimited":              "False",
		"x-codex-rate-limit-reached-type":        "rate_limit_reached",
	}
	for _, stream := range []bool{false, true} {
		req := llm.Request{Model: "gpt-6.1-sol", Stream: stream, Items: []llm.Item{
			{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}},
		}}
		evs := collectEvents(ext.Generate(t.Context(), testAccount(srv, subscription(srv.IssueToken("text"), "")), req))
		if evs[0].Type != llm.EventResponseStart || !maps.Equal(evs[0].Response.Headers, want) {
			t.Errorf("stream=%v: first event %s carries %v, want %v", stream, evs[0].Type, evs[0].Response, want)
		}
		if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
			t.Errorf("stream=%v: reply ended with %+v", stream, last)
		}

		evs = collectEvents(ext.Generate(t.Context(), testAccount(srv, subscription(srv.IssueToken("rate_limited"), "")), req))
		last := evs[len(evs)-1]
		if last.Type != llm.EventError || last.Error.Code != llm.CodeRateLimit || !maps.Equal(last.Error.Headers, want) {
			t.Errorf("stream=%v: refusal %+v, want a rate limit carrying %v", stream, last.Error, want)
		}
	}
}

func collectEvents(s *host.Stream) []llm.Event {
	defer s.Close()
	var evs []llm.Event
	for {
		ev := s.Next()
		evs = append(evs, ev)
		if ev.Terminal() {
			return evs
		}
	}
}
