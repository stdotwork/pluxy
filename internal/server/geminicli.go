package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/route"
)

// Gemini CLI asks for the newer model of each pair when it is set to an older one, and has no setting that stops it.
var geminiCLIAsksInsteadOf = map[string][]string{
	"gemini-3.1-pro-preview-customtools": {"gemini-3.1-pro-preview", "gemini-3-pro-preview"},
	"gemini-3.8-flash":                   {"gemini-3.5-flash", "gemini-3-flash", "gemini-3-flash-preview"},
	"gemini-3.5-flash-lite":              {"gemini-3.1-flash-lite"},
}

func withServedGeminiCLIModel(r *http.Request, g *Generation) {
	model, method := splitAction(r.PathValue("action"))
	older := geminiCLIAsksInsteadOf[model]
	if older == nil || g.Router == nil || !strings.HasPrefix(r.Header.Get("User-Agent"), "GeminiCLI") {
		return
	}
	served := g.Router.ServedModelsWithoutRenewal(r.Context())
	serves := func(id string) bool {
		return slices.ContainsFunc(served, func(m route.ServedModel) bool { return m.ID == id })
	}
	if serves(model) {
		return
	}
	if i := slices.IndexFunc(older, serves); i >= 0 {
		r.SetPathValue("action", older[i]+":"+method)
	}
}
