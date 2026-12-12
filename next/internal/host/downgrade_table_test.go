package host

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

type downgrader struct {
	name     string
	gate     int
	apply    func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error)
	refuse   func(minor int, req llm.Request, lost []llm.Loss) *llm.Error
	carries  func(llm.Request) bool
	with     llm.Request
	without  llm.Request
	invalid  *llm.Request
	lossless bool
}

const downgradeID = "ext-under-test"

func snapshot(t *testing.T, req llm.Request) string {
	t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func downgraders() []downgrader {
	plain := llm.Request{Model: "m", Items: []llm.Item{
		{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}},
		{Type: llm.ItemTypeToolCall, CallID: "c0", Name: "f", Arguments: "{}"},
		{Type: llm.ItemTypeToolResult, CallID: "c0", Output: "ok"},
	}, Tools: []llm.Tool{{Name: "f"}, {Type: llm.ToolNative, Name: "other"}}}
	with := func(edit func(*llm.Request)) llm.Request {
		req := plain
		req.Items = slices.Clone(plain.Items)
		req.Tools = slices.Clone(plain.Tools)
		edit(&req)
		return req
	}
	chatOrigin := &llm.Origin{Format: llm.FormatOpenAIChat, Raw: json.RawMessage(`{"model":"m","messages":[],"n":3}`)}
	candidate := func(req *llm.Request) { req.Options.CandidateCount = 3 }
	topKModalities := func(req *llm.Request) {
		k := 40
		req.Options.TopK, req.Options.ResponseModalities = &k, []string{"text", "image"}
	}
	geminiOrigin := &llm.Origin{Format: llm.FormatGeminiGenerate, Raw: json.RawMessage(`{"generationConfig":{"topP":0.5}}`)}
	return []downgrader{
		{
			name: "tool result parts", gate: toolResultPartsMinor,
			apply: func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error) {
				out, lost := downgradeToolResults(minor, downgradeID, req)
				return out, lost, nil
			},
			refuse: func(minor int, req llm.Request, lost []llm.Loss) *llm.Error {
				return refuseDowngrade(downgradeID, minor, req, lost)
			},
			carries: func(req llm.Request) bool {
				return slices.ContainsFunc(req.Items, func(it llm.Item) bool {
					return it.Type == llm.ItemTypeToolResult && (len(it.Content) > 0 || it.IsError)
				})
			},
			with: with(func(req *llm.Request) {
				req.Items = append(req.Items, llm.Item{Type: llm.ItemTypeToolResult, CallID: "c1", Output: "Saved.", IsError: true,
					Content: []llm.Part{{Type: llm.PartText, Text: "Saved."}, {Type: llm.PartImage, URL: "data:image/png;base64,AAAA"}}})
			}),
			without: plain,
		},
		{
			name: "service tier and verbosity", gate: serviceTierMinor,
			apply: func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error) {
				out, lost := downgradeServiceTier(minor, downgradeID, req)
				return out, lost, nil
			},
			refuse: func(minor int, req llm.Request, lost []llm.Loss) *llm.Error {
				return refuseServiceTier(downgradeID, minor, req, lost)
			},
			carries: func(req llm.Request) bool { return req.Options.ServiceTier != "" || req.Options.Verbosity != "" },
			with:    with(func(req *llm.Request) { req.Options.ServiceTier, req.Options.Verbosity = "flex", "low" }),
			without: plain,
		},
		{
			name: "candidate count without a body to carry it", gate: CandidatesMinor,
			apply: func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error) {
				out, lost := downgradeCandidateCount(minor, downgradeID, req)
				return out, lost, nil
			},
			refuse: func(minor int, req llm.Request, lost []llm.Loss) *llm.Error {
				return refuseCandidateCount(downgradeID, minor, req, lost)
			},
			carries: func(req llm.Request) bool { return req.Options.CandidateCount != 0 },
			with:    with(candidate),
			without: plain,
		},
		{
			name: "candidate count carried by the same-format body", gate: CandidatesMinor,
			apply: func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error) {
				out, lost := downgradeCandidateCount(minor, downgradeID, req)
				return out, lost, nil
			},
			carries:  func(req llm.Request) bool { return req.Options.CandidateCount != 0 },
			with:     with(func(req *llm.Request) { candidate(req); req.Origin = chatOrigin }),
			without:  plain,
			lossless: true,
		},
		{
			name: "top-k and response modalities without a body to carry them", gate: TopKModalitiesMinor,
			apply: func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error) {
				out, lost := downgradeTopKModalities(minor, downgradeID, req)
				return out, lost, nil
			},
			refuse: func(minor int, req llm.Request, lost []llm.Loss) *llm.Error {
				return refuseTopKModalities(downgradeID, minor, req, lost)
			},
			carries: func(req llm.Request) bool {
				return req.Options.TopK != nil || len(req.Options.ResponseModalities) > 0
			},
			with:    with(topKModalities),
			without: plain,
		},
		{
			name: "top-k and response modalities carried by the same-format body", gate: TopKModalitiesMinor,
			apply: func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error) {
				out, lost := downgradeTopKModalities(minor, downgradeID, req)
				return out, lost, nil
			},
			carries: func(req llm.Request) bool {
				return req.Options.TopK != nil || len(req.Options.ResponseModalities) > 0
			},
			with:     with(func(req *llm.Request) { topKModalities(req); req.Origin = geminiOrigin }),
			without:  plain,
			lossless: true,
		},
		{
			name: "allowed tools", gate: allowedToolsMinor,
			apply: func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error) {
				out, err := downgradeAllowedTools(minor, req)
				return out, nil, err
			},
			carries: func(req llm.Request) bool {
				return req.Options.ToolChoice != nil && len(req.Options.ToolChoice.Allowed) > 0
			},
			with: with(func(req *llm.Request) {
				req.Tools = append(req.Tools, llm.Tool{Name: "g"}, llm.Tool{Name: "h"})
				req.Options.ToolChoice = &llm.ToolChoice{Mode: llm.ToolChoiceRequired, Allowed: []string{"f", "g"}}
			}),
			without: plain,
			invalid: func() *llm.Request {
				req := with(func(req *llm.Request) {
					req.Options.ToolChoice = &llm.ToolChoice{Mode: llm.ToolChoiceRequired, Allowed: []string{"missing", "other"}}
				})
				return &req
			}(),
		},
		{
			name: "web search tool", gate: webSearchMinor,
			apply: func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error) {
				return downgradeWebSearch(minor, req), nil, nil
			},
			carries: func(req llm.Request) bool {
				return slices.ContainsFunc(req.Tools, func(tool llm.Tool) bool { return tool.Type == llm.ToolWebSearch })
			},
			with: with(func(req *llm.Request) {
				req.Tools = append(req.Tools, llm.Tool{Type: llm.ToolWebSearch, Origin: &llm.Origin{Format: llm.FormatOpenAIResponses, Path: "tools[2]"}})
			}),
			without: plain,
		},
		{
			name: "code execution tool and choice", gate: codeExecutionMinor,
			apply: func(minor int, req llm.Request) (llm.Request, []llm.Loss, *llm.Error) {
				return downgradeCodeExecution(minor, req), nil, nil
			},
			carries: func(req llm.Request) bool {
				return slices.ContainsFunc(req.Tools, func(tool llm.Tool) bool { return tool.Type == llm.ToolCodeExecution }) ||
					req.Options.ToolChoice != nil && req.Options.ToolChoice.Mode == llm.ToolChoiceCodeExecution
			},
			with: with(func(req *llm.Request) {
				req.Tools = append(req.Tools, llm.Tool{Type: llm.ToolCodeExecution, Origin: &llm.Origin{Format: llm.FormatAnthropicMessages, Path: "tools[2]"}})
				req.Options.ToolChoice = &llm.ToolChoice{Mode: llm.ToolChoiceCodeExecution}
			}),
			without: plain,
		},
	}
}

func TestMinorGatedDowngradesChangeARequestOnlyBelowTheirMinor(t *testing.T) {
	for _, d := range downgraders() {
		t.Run(d.name, func(t *testing.T) {
			if !d.carries(d.with) || d.carries(d.without) {
				t.Fatalf("the fixtures do not separate a request with the feature from one without")
			}
			withBefore, withoutBefore := snapshot(t, d.with), snapshot(t, d.without)
			previousLosses := -1
			for minor := 0; minor <= d.gate+12; minor++ {
				out, lost, err := d.apply(minor, d.with)
				if err != nil {
					t.Fatalf("minor %d: %+v", minor, err)
				}
				if got := snapshot(t, d.with); got != withBefore {
					t.Fatalf("minor %d: the caller's request was changed in place:\n%s\nwas\n%s", minor, got, withBefore)
				}
				if minor >= d.gate {
					if !reflect.DeepEqual(out, d.with) || len(lost) != 0 {
						t.Fatalf("minor %d (gate %d): got losses %+v and a changed request, want it passed through", minor, d.gate, lost)
					}
				} else {
					if d.carries(out) {
						t.Fatalf("minor %d (gate %d): the feature is still in the request", minor, d.gate)
					}
					if out.Model != d.with.Model || out.DropPolicy != d.with.DropPolicy {
						t.Fatalf("minor %d: unrelated fields changed: %+v", minor, out)
					}
					if d.lossless && len(lost) != 0 {
						t.Fatalf("minor %d: %+v lost although the request body carries the feature", minor, lost)
					}
					for _, l := range lost {
						if l.Kind != llm.LossDropped || l.Path == "" ||
							!strings.Contains(l.Detail, downgradeID) || !strings.Contains(l.Detail, fmt.Sprintf("0.%d", minor)) || !strings.Contains(l.Detail, fmt.Sprintf("0.%d", d.gate)) {
							t.Fatalf("minor %d: loss %+v is not a dropped path naming the extension, its minor and the gate", minor, l)
						}
					}
					again, lostAgain, err := d.apply(minor, out)
					if err != nil || len(lostAgain) != 0 || !reflect.DeepEqual(again, out) {
						t.Fatalf("minor %d: downgrading twice changed the request again: %+v %+v %v", minor, again, lostAgain, err)
					}
				}
				if previousLosses >= 0 && len(lost) > previousLosses {
					t.Fatalf("minor %d: %d losses, more than the %d of the older minor before it", minor, len(lost), previousLosses)
				}
				previousLosses = len(lost)

				plainOut, plainLost, err := d.apply(minor, d.without)
				if err != nil || len(plainLost) != 0 || !reflect.DeepEqual(plainOut, d.without) {
					t.Fatalf("minor %d: a request without the feature was changed: %+v %+v %v", minor, plainOut, plainLost, err)
				}
				if got := snapshot(t, d.without); got != withoutBefore {
					t.Fatalf("minor %d: the featureless request was changed in place", minor)
				}

				if d.refuse == nil {
					continue
				}
				for _, policy := range []string{"", llm.DropReject, "warn"} {
					req := out
					req.DropPolicy = policy
					refusal := d.refuse(minor, req, lost)
					switch {
					case policy != llm.DropReject || len(lost) == 0:
						if refusal != nil {
							t.Fatalf("minor %d, policy %q, %d losses: refused: %+v", minor, policy, len(lost), refusal)
						}
					case refusal == nil || refusal.Code != llm.CodeUnsupported || !refusal.Retryable || len(refusal.Dropped) != len(lost):
						t.Fatalf("minor %d, policy reject, %d losses: refusal = %+v", minor, len(lost), refusal)
					case !strings.Contains(refusal.Message, downgradeID) || !strings.Contains(refusal.Message, fmt.Sprintf("0.%d", minor)):
						t.Fatalf("minor %d: refusal message %q does not name the extension and its minor", minor, refusal.Message)
					}
				}
			}
			if d.invalid == nil {
				return
			}
			for minor := 0; minor <= d.gate+2; minor++ {
				out, _, err := d.apply(minor, *d.invalid)
				if wantErr := minor < d.gate; (err != nil) != wantErr || !reflect.DeepEqual(out, *d.invalid) {
					t.Fatalf("minor %d (gate %d): error %+v, request changed %v; want an error exactly below the gate and the request back unchanged",
						minor, d.gate, err, !reflect.DeepEqual(out, *d.invalid))
				}
			}
		})
	}
}
