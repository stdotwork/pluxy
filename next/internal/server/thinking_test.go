package server

import (
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestEchoedRequestKeepsTheSuffixUnlessARouteRenamesTheReply(t *testing.T) {
	asked := llm.Request{Model: "pro", Options: llm.Options{ThinkingSuffix: "high"}}
	for _, c := range []struct {
		name       string
		req        llm.Request
		replyModel string
		want       string
	}{
		{"a suffixed request", asked, "", "pro(high)"},
		{"a request without a suffix", llm.Request{Model: "pro"}, "", "pro"},
		{"a route renames the reply", llm.Request{Model: "alias", Options: asked.Options}, "alias", "alias"},
		{"no model", llm.Request{Options: asked.Options}, "", ""},
	} {
		if got := echoedRequest(c.req, c.replyModel).Model; got != c.want {
			t.Errorf("%s: the reply names %q, want %q", c.name, got, c.want)
		}
	}
	if asked.Model != "pro" {
		t.Errorf("the request itself was renamed to %q", asked.Model)
	}
}
