package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type sliceStream struct {
	evs []llm.Event
	i   int
}

func (s *sliceStream) Next() llm.Event {
	if s.i >= len(s.evs) {
		return llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
	}
	ev := s.evs[s.i]
	s.i++
	return ev
}

func (s *sliceStream) Close() {}

func replyLimitOf(t *testing.T, limit int) {
	t.Helper()
	t.Setenv("PLUXY_TEST_NOT_PARALLEL", "1")
	was := replyLimit
	replyLimit = limit
	t.Cleanup(func() { replyLimit = was })
}

func TestGeminiNonStreamedReplySizeLimit(t *testing.T) {
	replyLimitOf(t, 1<<20)
	const (
		path = "/v1beta/models/m1:generateContent"
		req  = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	)
	halfPlus := replyLimit/2 + 32<<10
	overLimit := replyLimit + 8<<10

	serveEvents := func(t *testing.T, evs []llm.Event) (int, []byte) {
		t.Helper()
		c := newRequestsCore(t)
		c.g.Config.Routing.NonstreamKeepaliveMS = new(int64)
		f := func(_ context.Context, _ llm.Request) route.Stream {
			return &sliceStream{evs: evs}
		}
		c.reply.Store(&f)
		resp, err := c.post(context.Background(), path, req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, body
	}

	t.Run("single response above half limit succeeds", func(t *testing.T) {
		raw := `{"responseId":"g","modelVersion":"m1","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` +
			strings.Repeat("a", halfPlus) + `"}]},"finishReason":"STOP"}]}`
		evs, err := geminigenerate.DecodeResponse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		status, body := serveEvents(t, evs)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want %d: %s", status, http.StatusOK, body)
		}
		if string(body) != raw {
			t.Errorf("body length = %d, want %d", len(body), len(raw))
		}
	})

	t.Run("streamed chunks above half limit succeed", func(t *testing.T) {
		part := strings.Repeat("b", halfPlus/2)
		d := geminigenerate.NewStreamDecoder()
		var evs []llm.Event
		for _, chunk := range []string{
			`{"responseId":"g","modelVersion":"m1","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` + part + `"}]}}]}`,
			`{"responseId":"g","modelVersion":"m1","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` + part + `"}]},"finishReason":"STOP"}]}`,
		} {
			e, err := d.Decode([]byte(chunk))
			if err != nil {
				t.Fatal(err)
			}
			evs = append(evs, e...)
		}
		end, err := d.Close()
		if err != nil {
			t.Fatal(err)
		}
		evs = append(evs, end...)
		status, body := serveEvents(t, evs)
		if status != http.StatusOK {
			t.Fatalf("status = %d, want %d: %s", status, http.StatusOK, body)
		}
		var got struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(got.Candidates) != 1 || len(got.Candidates[0].Content.Parts) != 1 || len(got.Candidates[0].Content.Parts[0].Text) != len(part)*2 {
			t.Errorf("decoded text length mismatch for streamed reply")
		}
	})

	t.Run("single response over limit is refused", func(t *testing.T) {
		raw := `{"responseId":"g","modelVersion":"m1","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` +
			strings.Repeat("a", overLimit) + `"}]},"finishReason":"STOP"}]}`
		evs, err := geminigenerate.DecodeResponse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		status, body := serveEvents(t, evs)
		if status != http.StatusBadGateway {
			t.Fatalf("status = %d, want %d: %s", status, http.StatusBadGateway, body)
		}
		if !strings.Contains(string(body), "larger than 1 MiB") {
			t.Errorf("error body = %s, want size limit message", body)
		}
	})

	t.Run("streamed chunks over limit are refused", func(t *testing.T) {
		part := strings.Repeat("b", replyLimit/2+8<<10)
		d := geminigenerate.NewStreamDecoder()
		var evs []llm.Event
		for _, chunk := range []string{
			`{"responseId":"g","modelVersion":"m1","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` + part + `"}]}}]}`,
			`{"responseId":"g","modelVersion":"m1","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` + part + `"}]},"finishReason":"STOP"}]}`,
		} {
			e, err := d.Decode([]byte(chunk))
			if err != nil {
				t.Fatal(err)
			}
			evs = append(evs, e...)
		}
		end, err := d.Close()
		if err != nil {
			t.Fatal(err)
		}
		evs = append(evs, end...)
		status, body := serveEvents(t, evs)
		if status != http.StatusBadGateway {
			t.Fatalf("status = %d, want %d: %s", status, http.StatusBadGateway, body)
		}
		if !strings.Contains(string(body), "larger than 1 MiB") {
			t.Errorf("error body = %s, want size limit message", body)
		}
	})
}

func TestNonStreamedReplySizeIsCountedOnceAfterEscaping(t *testing.T) {
	replyLimitOf(t, 1<<20)
	serve := func(t *testing.T, path, req string, evs []llm.Event) (int, []byte) {
		t.Helper()
		c := newRequestsCore(t)
		c.g.Config.Routing.NonstreamKeepaliveMS = new(int64)
		f := func(_ context.Context, _ llm.Request) route.Stream { return &sliceStream{evs: evs} }
		c.reply.Store(&f)
		resp, err := c.post(context.Background(), path, req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, body
	}

	t.Run("a native Messages reply above half the limit is sent", func(t *testing.T) {
		raw := `{"id":"m","type":"message","role":"assistant","model":"m1","content":[{"type":"text","text":"` +
			strings.Repeat("a", replyLimit/2+32<<10) + `"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`
		evs, err := anthropicmessages.DecodeResponse([]byte(raw), false)
		if err != nil {
			t.Fatal(err)
		}
		status, body := serve(t, "/v1/messages", `{"model":"m1","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`, evs)
		if status != http.StatusOK || string(body) != raw {
			t.Fatalf("status = %d, %d-byte body, want 200 and the %d-byte upstream reply: %.300s", status, len(body), len(raw), body)
		}
	})

	t.Run("a reply that escaping takes over the limit is refused", func(t *testing.T) {
		raw := `{"responseId":"g","modelVersion":"m1","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` +
			strings.Repeat("<", replyLimit/5) + `"}]},"finishReason":"STOP"}]}`
		evs, err := geminigenerate.DecodeResponse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		status, body := serve(t, "/v1/chat/completions", `{"model":"m1","messages":[{"role":"user","content":"hi"}]}`, evs)
		if status != http.StatusBadGateway || !strings.Contains(string(body), "larger than 1 MiB") {
			t.Fatalf("status = %d, %d-byte body, want 502 and the size limit message: %.300s", status, len(body), body)
		}
	})
}
