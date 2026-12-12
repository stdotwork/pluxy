package host

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

const TopKModalitiesMinor = 69

func downgradeTopKModalities(minor int, id string, req llm.Request) (llm.Request, []llm.Loss) {
	topK, modalities := req.Options.TopK, req.Options.ResponseModalities
	if minor >= TopKModalitiesMinor || (topK == nil && len(modalities) == 0) {
		return req, nil
	}
	topKPath, modalitiesPath := llm.TopKPath(req), llm.ResponseModalitiesPath(req)
	req.Options.TopK, req.Options.ResponseModalities = nil, nil
	if origin, ok := originWithTopKModalities(req.Origin, topK, modalities); ok {
		req.Origin = origin
		return req, nil
	}
	detail := fmt.Sprintf("extension %s implements protocol 0.%d, which has no top-k or response modalities (0.%d adds them)", id, minor, TopKModalitiesMinor)
	var lost []llm.Loss
	if topK != nil {
		lost = append(lost, llm.Loss{Kind: llm.LossDropped, Path: topKPath, Detail: detail})
	}
	if len(modalities) > 0 {
		lost = append(lost, llm.Loss{Kind: llm.LossDropped, Path: modalitiesPath, Detail: detail})
	}
	return req, lost
}

func originWithTopKModalities(o *llm.Origin, topK *int, modalities []string) (*llm.Origin, bool) {
	if o == nil || o.Format != llm.FormatGeminiGenerate {
		return nil, false
	}
	top := map[string]json.RawMessage{}
	if len(o.Raw) > 0 && json.Unmarshal(o.Raw, &top) != nil {
		return nil, false
	}
	gen := map[string]json.RawMessage{}
	if raw, ok := top["generationConfig"]; ok && json.Unmarshal(raw, &gen) != nil {
		return nil, false
	}
	if topK != nil {
		raw, err := json.Marshal(*topK)
		if err != nil {
			return nil, false
		}
		gen["topK"] = raw
	}
	if len(modalities) > 0 {
		upper := make([]string, len(modalities))
		for i, m := range modalities {
			upper[i] = strings.ToUpper(m)
		}
		raw, err := json.Marshal(upper)
		if err != nil {
			return nil, false
		}
		gen["responseModalities"] = raw
	}
	raw, err := json.Marshal(gen)
	if err != nil {
		return nil, false
	}
	top["generationConfig"] = raw
	raw, err = json.Marshal(top)
	if err != nil {
		return nil, false
	}
	out := *o
	out.Raw = raw
	return &out, true
}

func refuseTopKModalities(id string, minor int, req llm.Request, lost []llm.Loss) *llm.Error {
	if req.DropPolicy != llm.DropReject || len(lost) == 0 {
		return nil
	}
	paths := make([]string, 0, len(lost))
	for _, l := range lost {
		paths = append(paths, l.Path)
	}
	return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Dropped: paths,
		Message: fmt.Sprintf("extension %s implements protocol 0.%d, which cannot carry top-k or response modalities (0.%d adds them): %s",
			id, minor, TopKModalitiesMinor, strings.Join(paths, ", "))}
}
