package main

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var modelLog = sdk.NewModelListLog("xai", os.Stderr)

const (
	modelsTimeout = 10 * time.Second
	modelsMaxBody = 8 << 20
)

//go:embed models.json
var modelsJSON []byte

func models(ctx context.Context, call sdk.ModelsCall) (*protocol.ModelList, error) {
	embedded, err := embeddedModels()
	if err != nil {
		return nil, err
	}
	if pulled, aliases, ok := pullModels(ctx, call, embedded.Models); ok {
		rememberEfforts(call.Account.ID, pulled, aliases)
		return &protocol.ModelList{OwnedBy: embedded.OwnedBy, From: protocol.ModelListFromAccount, Models: pulled}, nil
	}
	embedded.From = protocol.ModelListFromExtension
	return embedded, nil
}

func embeddedModels() (*protocol.ModelList, error) {
	var list protocol.ModelList
	if err := json.Unmarshal(modelsJSON, &list); err != nil {
		return nil, err
	}
	return &list, nil
}

func pullModels(ctx context.Context, call sdk.ModelsCall, embedded []protocol.Model) (pulled []protocol.Model, aliases map[string]string, ok bool) {
	fail := func(reason string) ([]protocol.Model, map[string]string, bool) {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, nil, false
		}
		modelLog.Failed(call.Account.ID, call.Account.Credential, reason, sdk.BuiltinModelList)
		return nil, nil, false
	}
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return fail("the account's settings are invalid")
	}
	tg, err := accountTarget(s, call.Account.Credential)
	if err != nil {
		return fail("the account has no usable credential")
	}
	ctx, cancel := context.WithTimeout(ctx, modelsTimeout)
	defer cancel()

	if tg.cli {
		var list struct {
			Data []cliModel `json:"data"`
		}
		if reason := getJSON(ctx, tg, s, "/models", &list); reason != "" {
			return fail(reason)
		}
		pulled = cliModels(list.Data, embedded)
	} else {
		var list struct {
			Data []apiModel `json:"data"`
		}
		if reason := getJSON(ctx, tg, s, "/models", &list); reason != "" {
			return fail(reason)
		}
		pulled, aliases = apiModels(list.Data, typedModels(ctx, tg, s), embedded)
		pulled = withEmbeddingModels(pulled, embeddingModels(ctx, tg, s))
	}
	if len(pulled) == 0 {
		return fail("the list holds no models")
	}
	pulled = withMediaModels(pulled, embedded)
	modelLog.OK(call.Account.ID)
	return pulled, aliases, true
}

func getJSON(ctx context.Context, tg target, s settings, path string, out any) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tg.base+path, nil)
	if err != nil {
		return "the request could not be built"
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+tg.token)
	if tg.cli {
		setCLIIdentity(req, floors.cachedClientVersion(tg.base, s))
	} else {
		req.Header.Set("User-Agent", "pluxy-xai/"+version)
	}
	resp, err := client.Do(req)
	if err != nil {
		return sdk.RequestFailure(err)
	}
	defer resp.Body.Close()
	raw, readErr := bounded.ReadAll(resp.Body, modelsMaxBody)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	if readErr != nil {
		return "reading the reply failed"
	}
	if json.Unmarshal(raw, out) != nil {
		return "the reply was not valid JSON"
	}
	return ""
}

type cliModel struct {
	ID             string `json:"id"`
	Model          string `json:"model"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	ContextWindow  int    `json:"context_window"`
	SupportsEffort bool   `json:"supports_reasoning_effort"`
	Efforts        []struct {
		Value string `json:"value"`
	} `json:"reasoning_efforts"`
}

func cliModels(list []cliModel, embedded []protocol.Model) []protocol.Model {
	var out []protocol.Model
	seen := map[string]bool{}
	for _, item := range list {
		id := strings.TrimSpace(cmp.Or(item.ID, item.Model))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		var levels []string
		for _, e := range item.Efforts {
			levels = append(levels, e.Value)
		}
		m := protocol.Model{
			ID:            id,
			Name:          id,
			DisplayName:   strings.TrimSpace(item.Name),
			Description:   strings.TrimSpace(item.Description),
			OwnedBy:       "xai",
			ContextLength: max(item.ContextWindow, 0),
		}
		levels = canonicalLevels(levels)
		if !item.SupportsEffort || len(levels) > 0 {
			m.Capabilities = &protocol.ModelCapabilities{Reasoning: item.SupportsEffort, ReasoningLevels: levels}
		}
		out = append(out, fillFromEmbedded(m, embedded))
	}
	return out
}

type apiModel struct {
	ID            string   `json:"id"`
	Aliases       []string `json:"aliases"`
	Created       int64    `json:"created"`
	OwnedBy       string   `json:"owned_by"`
	ContextLength int      `json:"context_length"`
	Capabilities  *struct {
		Efforts []string `json:"reasoning_effort"`
	} `json:"capabilities"`
}

type typedModel struct {
	ID               string   `json:"id"`
	Aliases          []string `json:"aliases"`
	Version          string   `json:"version"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
}

func typedModels(ctx context.Context, tg target, s settings) map[string]typedModel {
	out := map[string]typedModel{}
	for _, path := range []string{"/language-models", "/image-generation-models", "/video-generation-models"} {
		var list struct {
			Models []typedModel `json:"models"`
		}
		if getJSON(ctx, tg, s, path, &list) != "" {
			continue
		}
		for _, m := range list.Models {
			out[strings.TrimSpace(m.ID)] = m
		}
	}
	return out
}

func embeddingModels(ctx context.Context, tg target, s settings) []typedModel {
	var list struct {
		Models []typedModel `json:"models"`
	}
	if getJSON(ctx, tg, s, "/embedding-models", &list) != "" {
		return nil
	}
	return list.Models
}

func withEmbeddingModels(pulled []protocol.Model, list []typedModel) []protocol.Model {
	for _, t := range list {
		id := strings.TrimSpace(t.ID)
		if id == "" || slices.ContainsFunc(pulled, func(m protocol.Model) bool { return m.ID == id }) {
			continue
		}
		pulled = append(pulled, protocol.Model{ID: id, Name: id, OwnedBy: "xai", Version: strings.TrimSpace(t.Version),
			InputModalities: t.InputModalities, OutputModalities: t.OutputModalities})
	}
	return pulled
}

func apiModels(list []apiModel, typed map[string]typedModel, embedded []protocol.Model) ([]protocol.Model, map[string]string) {
	var out []protocol.Model
	aliases := map[string]string{}
	seen := map[string]bool{}
	for _, item := range list {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		m := protocol.Model{ID: id, Name: id, Created: max(item.Created, 0), OwnedBy: cmp.Or(item.OwnedBy, "xai")}
		if t, ok := typed[id]; ok {
			m.Version = strings.TrimSpace(t.Version)
			m.InputModalities, m.OutputModalities = t.InputModalities, t.OutputModalities
		}
		if item.Capabilities != nil {
			levels := canonicalLevels(item.Capabilities.Efforts)
			m.Capabilities = &protocol.ModelCapabilities{Reasoning: len(levels) > 0, ReasoningLevels: levels}
		}
		if slices.Contains(m.OutputModalities, "text") || len(m.OutputModalities) == 0 {
			m.ContextLength = max(item.ContextLength, 0)
		}
		out = append(out, fillFromEmbedded(m, embedded))
		target := strings.ToLower(id)
		for _, a := range append(slices.Clone(item.Aliases), typed[id].Aliases...) {
			if a = strings.ToLower(strings.TrimSpace(a)); a != "" && a != target {
				aliases[a] = target
			}
		}
	}
	return out, aliases
}

func fillFromEmbedded(m protocol.Model, embedded []protocol.Model) protocol.Model {
	if i := slices.IndexFunc(embedded, func(b protocol.Model) bool { return b.ID == m.ID }); i >= 0 {
		b := embedded[i]
		m.DisplayName = cmp.Or(m.DisplayName, b.DisplayName)
		m.Description = cmp.Or(m.Description, b.Description)
		m.Created = cmp.Or(m.Created, b.Created)
		m.ContextLength = cmp.Or(m.ContextLength, b.ContextLength)
		m.MaxCompletionTokens = cmp.Or(m.MaxCompletionTokens, b.MaxCompletionTokens)
		if len(m.InputModalities) == 0 {
			m.InputModalities = slices.Clone(b.InputModalities)
		}
		if len(m.OutputModalities) == 0 {
			m.OutputModalities = slices.Clone(b.OutputModalities)
		}
	}
	if c := m.Capabilities; c != nil {
		c.Tools, c.StructuredOutput = true, true
		c.Vision = slices.Contains(m.InputModalities, "image")
	}
	return m
}

func isMediaModel(m protocol.Model) bool {
	for _, o := range m.OutputModalities {
		if o != "text" {
			return true
		}
	}
	return slices.ContainsFunc(m.InputModalities, func(i string) bool { return i == "audio" || i == "video" })
}

func withMediaModels(pulled, embedded []protocol.Model) []protocol.Model {
	have := map[string]bool{}
	for _, m := range pulled {
		have[m.ID] = true
	}
	for _, m := range embedded {
		if isMediaModel(m) && !have[m.ID] {
			pulled = append(pulled, m)
		}
	}
	return pulled
}

var effortOrder = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

func canonicalLevels(levels []string) []string {
	var out []string
	for _, l := range levels {
		l = strings.ToLower(strings.TrimSpace(l))
		if slices.Contains(effortOrder, l) && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return slices.Index(effortOrder, a) - slices.Index(effortOrder, b) })
	return out
}
