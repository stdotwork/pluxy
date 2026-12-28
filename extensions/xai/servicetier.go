package main

import (
	"fmt"
	"net/http"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func fitServiceTier(m map[string]any, req llm.Request, tr *llm.Translation) {
	v, ok := m["service_tier"]
	if !ok {
		return
	}
	tier, _ := v.(string)
	switch canonical := llm.CanonicalServiceTier(tier); canonical {
	case llm.ServiceTierDefault, llm.ServiceTierPriority:
		m["service_tier"] = canonical
		return
	}
	delete(m, "service_tier")
	if v != nil {
		tr.Losses = llm.AddLoss(tr.Losses, llm.Loss{Kind: llm.LossDropped, Path: llm.ServiceTierPath(req), Detail: fmt.Sprintf("xAI lists no %q service tier", tier)})
	}
}

func droppedError(tr *llm.Translation) *llm.Error {
	return &llm.Error{Code: llm.CodeUnsupported, Status: http.StatusBadRequest, Scope: llm.ScopeCredential, Retryable: true, Dropped: tr.DroppedPaths(),
		Message: "Responses cannot carry parts of this request"}
}
