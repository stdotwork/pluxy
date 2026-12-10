package server

import (
	"net/http"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestVideoPollAsksOnlyExtensionsThatServeIt(t *testing.T) {
	u := newVideoUpstream(map[string]string{"xai": "team-a", "old": "team-b"})
	state := route.NewState()
	g := videoGeneration(t, u, state, videoAccount("xai", protocol.CredentialAPIKey),
		route.Account{ID: "old", Extension: "acme/old", Models: []route.ModelEntry{{Name: "grok-imagine-video"}}},
		route.Account{ID: "claude", Extension: "pluxy/claude", Models: []route.ModelEntry{{Name: "claude-x"}}},
		route.Account{ID: "codex", Extension: "pluxy/codex", Models: []route.ModelEntry{{Name: "gpt-x"}}})
	g.Info = func(extension string) protocol.Info {
		switch extension {
		case "pluxy/xai":
			return protocol.Info{EndpointFormats: []string{llm.FormatXAIVideosRetrieve}}
		case "pluxy/claude":
			return protocol.Info{EndpointFormats: []string{llm.FormatOpenAIResponsesCompact}}
		case "pluxy/codex":
			return protocol.Info{EndpointFormats: []string{llm.FormatOpenAIImagesGenerations}}
		}
		return protocol.Info{}
	}
	src := &swapSource{}
	src.g.Store(g)
	w := getVideo(NewHandler(src, nil), "nobody-has-it", nil)
	tried, _ := u.take()
	slices.Sort(tried)
	if w.Code != http.StatusNotFound || !slices.Equal(tried, []string{"old", "xai"}) {
		t.Fatalf("poll of an unknown job: got %d after asking %v, want only xai and the extension that declares nothing", w.Code, tried)
	}
}
