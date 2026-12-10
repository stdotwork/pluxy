package protocol

import (
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestRedactCandidateEventKeepsItsKindAndFinishReason(t *testing.T) {
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "sk-secret-cand-token-9876543210"})
	got := r.Event(llm.Event{
		Type: llm.EventCandidate,
		Candidate: &llm.CandidateEvent{
			Index:  1,
			Kind:   llm.CandidateToolCallStart,
			Finish: &llm.Finish{Reason: llm.FinishStop},
		},
	})
	if got.Candidate == nil {
		t.Fatal("redacted Candidate is nil")
	}
	if got.Candidate.Finish.Reason != llm.FinishStop {
		t.Errorf("Finish.Reason = %q, want %q", got.Candidate.Finish.Reason, llm.FinishStop)
	}
	if got.Candidate.Kind != llm.CandidateToolCallStart {
		t.Errorf("Candidate.Kind = %q, want %q", got.Candidate.Kind, llm.CandidateToolCallStart)
	}
}
