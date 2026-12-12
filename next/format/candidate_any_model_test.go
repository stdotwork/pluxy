package format_test

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
)

func TestChatCandidateCountAnyModelSkipsTheOpenAINameGate(t *testing.T) {
	const model = "mistral-large-latest"
	for _, tc := range []struct {
		name     string
		opts     openaichat.EncodeOptions
		n        int
		wantN    int
		wantLoss bool
	}{
		{"gate on, model not an OpenAI one", openaichat.EncodeOptions{CandidateCount: true}, 3, 0, true},
		{"gate off", openaichat.EncodeOptions{CandidateCount: true, CandidateCountAnyModel: true}, 3, 3, false},
		{"gate off, 128", openaichat.EncodeOptions{CandidateCount: true, CandidateCountAnyModel: true}, 128, 128, false},
		{"gate off, above 128", openaichat.EncodeOptions{CandidateCount: true, CandidateCountAnyModel: true}, 129, 0, true},
		{"gate off, at the host's maximum", openaichat.EncodeOptions{CandidateCount: true, CandidateCountAnyModel: true, CandidateCountMax: 4}, 4, 4, false},
		{"gate off, above the host's maximum", openaichat.EncodeOptions{CandidateCount: true, CandidateCountAnyModel: true, CandidateCountMax: 4}, 5, 0, true},
		{"a maximum above 128 does not raise it", openaichat.EncodeOptions{CandidateCount: true, CandidateCountAnyModel: true, CandidateCountMax: 500}, 129, 0, true},
		{"option off sends nothing", openaichat.EncodeOptions{CandidateCountAnyModel: true}, 3, 0, true},
		{"a count of 1 needs nothing", openaichat.EncodeOptions{CandidateCount: true, CandidateCountAnyModel: true}, 1, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := geminigenerate.ParseRequest(model, false, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"candidateCount":`+strconv.Itoa(tc.n)+`}}`))
			if err != nil {
				t.Fatal(err)
			}
			body, losses, err := openaichat.EncodeRequestWith(roundTripReq(t, req), tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			var sent struct {
				N *int `json:"n"`
			}
			if err := json.Unmarshal(body, &sent); err != nil {
				t.Fatal(err)
			}
			if tc.wantN == 0 && sent.N != nil || tc.wantN != 0 && (sent.N == nil || *sent.N != tc.wantN) {
				t.Errorf("n = %v, want %d (body %s)", sent.N, tc.wantN, body)
			}
			if got := candHasLoss(losses, "generationConfig.candidateCount"); got != tc.wantLoss {
				t.Errorf("losses %+v, want a candidateCount loss: %v", losses, tc.wantLoss)
			}
		})
	}
}
