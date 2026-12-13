package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestRemovedFieldsAreReportedAsDropped(t *testing.T) {
	body := `{"model":"gpt-test","input":[],"temperature":0.2,"top_p":null,"max_tokens":64,"previous_response_id":"resp_1","user":"u"}`
	for _, c := range []struct {
		name    string
		ws      bool
		dropped []string
	}{
		{"http", false, []string{"temperature", "user", "previous_response_id"}},
		{"websocket", true, []string{"temperature", "user"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			req := wsRequest(t, body)
			ur, err := buildRequest(req, "acct", settings{}, account{token: "sk-test", subscription: true}, c.ws)
			if err != nil {
				t.Fatal(err)
			}
			if d := ur.tr.DroppedPaths(); !slices.Equal(d, c.dropped) {
				t.Errorf("dropped %q, want %q", d, c.dropped)
			}
			req.DropPolicy = llm.DropReject
			_, err = buildRequest(req, "acct", settings{}, account{token: "sk-test", subscription: true}, c.ws)
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || !slices.Equal(e.Dropped, c.dropped) {
				t.Errorf("reject policy: %v, want unsupported naming %q", err, c.dropped)
			}
		})
	}
}
