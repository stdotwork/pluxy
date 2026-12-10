package protocol_test

import (
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestRedactorEventKeepsAKnownMediaKind(t *testing.T) {
	r := protocol.NewRedactor(&protocol.Credential{Kind: "api_key", APIKey: "sk-super-secret-token-1234567890"})
	known := r.Event(llm.Event{
		Type:  llm.EventMedia,
		Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: "AAAA"},
	})
	if known.Media.Kind != llm.MediaImage {
		t.Errorf("known kind = %q, want %q", known.Media.Kind, llm.MediaImage)
	}
}
