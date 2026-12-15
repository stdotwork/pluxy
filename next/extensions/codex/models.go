package main

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

var modelLog = sdk.NewModelListLog("codex", os.Stderr)

const (
	modelsOwner        = "openai"
	codexClientVersion = "0.177.4"
	modelsTimeout      = 10 * time.Second
	modelsMaxBody      = 8 << 20
)

//go:embed models.json
var modelsJSON []byte

var (
	nonTextModelWords    = []string{"audio", "babbage", "davinci", "embed", "embedding", "embeddings", "image", "moderation", "realtime", "sora", "transcribe", "tts", "whisper"}
	nonTextModelPrefixes = []string{"dall-e-", "gpt-3.5-turbo-instruct", "gpt-live-"}
	chatOnlyModelMarks   = []string{"-search-api", "-search-preview"}
	endpointModelWords   = []string{"embed", "embedding", "embeddings", "transcribe", "tts", "whisper"}
)

var planModels = func() map[string][]protocol.Model {
	var m map[string][]protocol.Model
	if err := json.Unmarshal(modelsJSON, &m); err != nil {
		panic("codex: models.json: " + err.Error())
	}
	for plan, list := range m {
		m[plan] = append(list, imageModels...)
	}
	return m
}()

func listModels(ctx context.Context, call sdk.ModelsCall) (*protocol.ModelList, error) {
	builtin := builtinModels(call.Account.Credential)
	ctx, s, a, err := accountFor(ctx, call.Account)
	if err != nil {
		var e *llm.Error
		if errors.As(err, &e) && e.Code == llm.CodeInvalidRequest {
			return nil, err
		}
		return builtin, nil
	}
	var fetch func(context.Context, sdk.ModelsCall, settings, account, []protocol.Model) ([]protocol.Model, bool)
	switch {
	case a.subscription:
		fetch = fetchCodexModels
	case a.siwc:
		fetch = fetchSIWCModels
	case call.Account.Credential.Kind == protocol.CredentialAPIKey:
		fetch = fetchAPIKeyModels
	default:
		return builtin, nil
	}
	models, ok := fetch(ctx, call, s, a, builtin.Models)
	if !ok {
		return builtin, nil
	}
	return &protocol.ModelList{
		Models:  models,
		OwnedBy: modelsOwner,
		From:    protocol.ModelListFromAccount,
	}, nil
}

func fillFromBuiltin(m protocol.Model, list []protocol.Model) protocol.Model {
	i := slices.IndexFunc(list, func(b protocol.Model) bool { return b.ID == m.ID })
	if i < 0 {
		return m
	}
	b := list[i]
	m.DisplayName = cmp.Or(m.DisplayName, b.DisplayName)
	m.Description = cmp.Or(m.Description, b.Description)
	m.Version = cmp.Or(m.Version, b.Version)
	m.Created = cmp.Or(m.Created, b.Created)
	m.ContextLength = cmp.Or(m.ContextLength, b.ContextLength)
	m.MaxCompletionTokens = cmp.Or(m.MaxCompletionTokens, b.MaxCompletionTokens)
	if len(m.InputModalities) == 0 {
		m.InputModalities = slices.Clone(b.InputModalities)
	}
	if len(m.OutputModalities) == 0 {
		m.OutputModalities = slices.Clone(b.OutputModalities)
	}
	if m.Capabilities == nil && b.Capabilities != nil {
		c := *b.Capabilities
		c.ReasoningLevels = slices.Clone(c.ReasoningLevels)
		m.Capabilities = &c
	}
	return m
}

func builtinModels(c *protocol.Credential) *protocol.ModelList {
	plan := "pro"
	if c != nil && c.Kind == protocol.CredentialOAuth {
		var d credentialData
		if len(c.Data) > 0 {
			_ = json.Unmarshal(c.Data, &d)
		}
		if p, signedIn := d.plan(); signedIn {
			switch p := strings.ToLower(strings.TrimSpace(p)); p {
			case "", "free":
				plan = "free"
			case "plus", "team":
				plan = p
			case "business", "go":
				plan = "team"
			}
		}
	}
	models := planModels[plan]
	if isSIWC(c) {
		models = slices.DeleteFunc(slices.Clone(models), func(m protocol.Model) bool { return imageModel(m.ID) != "" })
	}
	return &protocol.ModelList{
		Models:  models,
		OwnedBy: modelsOwner,
		From:    protocol.ModelListFromExtension,
	}
}

func modelReadFailure(ctx context.Context, call sdk.ModelsCall, reason string) ([]protocol.Model, bool) {
	if !errors.Is(ctx.Err(), context.Canceled) {
		modelLog.Failed(call.Account.ID, call.Account.Credential, reason, sdk.BuiltinModelList)
	}
	return nil, false
}

func readModelList(ctx context.Context, endpoint string, query url.Values, s settings, a account) (raw []byte, failure string) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, "the base URL is invalid"
	}
	if len(query) > 0 {
		q := u.Query()
		for k, v := range query {
			q[k] = v
		}
		u.RawQuery = q.Encode()
	}

	ctx, cancel := context.WithTimeout(ctx, modelsTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "the request could not be built"
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	if a.siwc {
		req.Header.Set("User-Agent", siwcUserAgent(s))
	} else {
		setIdentity(req.Header, nil, s, a)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, sdk.RequestFailure(err)
	}
	raw, readErr := bounded.ReadAll(resp.Body, modelsMaxBody)
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	if errors.Is(readErr, bounded.ErrTooLarge) {
		return nil, fmt.Sprintf("the reply is larger than %d MiB", modelsMaxBody>>20)
	}
	if readErr != nil {
		return nil, "reading the reply failed"
	}
	return raw, ""
}

func withImageModels(models []protocol.Model, listed map[string]bool) []protocol.Model {
	for _, im := range imageModels {
		if !listed[im.ID] {
			models = append(models, im)
		}
	}
	return models
}

func servedAsText(id string) bool {
	id = strings.ToLower(id)
	if slices.ContainsFunc(nonTextModelPrefixes, func(p string) bool { return strings.HasPrefix(id, p) }) ||
		slices.ContainsFunc(chatOnlyModelMarks, func(m string) bool { return strings.Contains(id, m) }) {
		return false
	}
	return !slices.ContainsFunc(modelWords(id), func(w string) bool { return slices.Contains(nonTextModelWords, w) })
}

func servedByEndpoint(id string) bool {
	id = strings.ToLower(id)
	if slices.ContainsFunc(nonTextModelPrefixes, func(p string) bool { return strings.HasPrefix(id, p) }) {
		return false
	}
	words := modelWords(id)
	return slices.ContainsFunc(words, func(w string) bool { return slices.Contains(endpointModelWords, w) }) &&
		!slices.ContainsFunc(words, func(w string) bool {
			return slices.Contains(nonTextModelWords, w) && !slices.Contains(endpointModelWords, w)
		})
}

func modelWords(id string) []string {
	return strings.FieldsFunc(id, func(r rune) bool { return strings.ContainsRune("-_.:/", r) })
}

func fetchAPIKeyModels(ctx context.Context, call sdk.ModelsCall, s settings, a account, builtin []protocol.Model) ([]protocol.Model, bool) {
	raw, failure := readModelList(ctx, baseURL(s, a)+"/models", nil, s, a)
	if failure != "" {
		return modelReadFailure(ctx, call, failure)
	}
	var payload struct {
		Data []struct {
			ID      string `json:"id"`
			Created int64  `json:"created"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return modelReadFailure(ctx, call, "the reply was not valid JSON")
	}
	var (
		models []protocol.Model
		seen   = make(map[string]bool)
	)
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] || imageModel(id) == "" && !servedAsText(id) && !servedByEndpoint(id) {
			continue
		}
		seen[id] = true
		m := fillFromBuiltin(protocol.Model{ID: id, OwnedBy: modelsOwner}, builtin)
		m.Created = cmp.Or(m.Created, max(item.Created, 0))
		models = append(models, m)
	}
	if len(models) == 0 {
		return modelReadFailure(ctx, call, "the list holds no model for the account")
	}
	modelLog.OK(call.Account.ID)
	return withImageModels(models, seen), true
}

func fetchCodexModels(ctx context.Context, call sdk.ModelsCall, s settings, a account, builtin []protocol.Model) ([]protocol.Model, bool) {
	raw, failure := readModelList(ctx, baseURL(s, a)+"/models", url.Values{"client_version": {s.clientVersion()}}, s, a)
	if failure != "" {
		return modelReadFailure(ctx, call, failure)
	}
	c, err := readCatalog(raw, a.planType, builtin, false)
	if err != nil {
		return modelReadFailure(ctx, call, "the reply was not valid JSON")
	}
	if len(c.models) == 0 {
		return modelReadFailure(ctx, call, "the list holds no model for the account")
	}
	rememberShapes(call.Account.ID, c.entries)
	modelLog.OK(call.Account.ID)
	return withImageModels(c.models, c.seen), true
}

func fetchSIWCModels(ctx context.Context, call sdk.ModelsCall, s settings, a account, builtin []protocol.Model) ([]protocol.Model, bool) {
	raw, failure := readModelList(ctx, baseURL(s, a)+"/models", nil, s, a)
	if failure != "" {
		return modelReadFailure(ctx, call, failure)
	}
	c, err := readCatalog(raw, a.planType, builtin, true)
	if err != nil {
		return modelReadFailure(ctx, call, "the reply was not valid JSON")
	}
	if len(c.models) == 0 {
		return modelReadFailure(ctx, call, "the list holds no model for the account")
	}
	modelLog.OK(call.Account.ID)
	return c.models, true
}

type catalog struct {
	models  []protocol.Model
	entries []accountEntry
	seen    map[string]bool
}

func readCatalog(raw []byte, plan string, builtin []protocol.Model, siwc bool) (catalog, error) {
	var payload struct {
		Models []json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return catalog{}, err
	}
	plan = strings.ToLower(strings.TrimSpace(plan))
	c := catalog{seen: make(map[string]bool)}
	for _, entry := range payload.Models {
		var item struct {
			Slug             string   `json:"slug"`
			DisplayName      string   `json:"display_name"`
			Description      string   `json:"description"`
			ContextWindow    int      `json:"context_window"`
			InputModalities  []string `json:"input_modalities"`
			AvailableInPlans []string `json:"available_in_plans"`
			Visibility       string   `json:"visibility"`
		}
		if json.Unmarshal(entry, &item) != nil {
			continue
		}
		slug := strings.TrimSpace(item.Slug)
		if slug == "" || c.seen[slug] {
			continue
		}
		if siwc && (item.Visibility != "list" || imageModel(slug) != "") {
			continue
		}
		if plan != "" && len(item.AvailableInPlans) > 0 {
			allowed := slices.ContainsFunc(item.AvailableInPlans, func(p string) bool {
				return strings.EqualFold(strings.TrimSpace(p), plan)
			})
			if !allowed {
				continue
			}
		}
		c.seen[slug] = true
		c.entries = append(c.entries, accountEntry{slug: slug, raw: entry})
		var modalities []string
		for _, m := range item.InputModalities {
			if m = strings.TrimSpace(m); m != "" {
				modalities = append(modalities, m)
			}
		}
		m := protocol.Model{
			ID:              slug,
			DisplayName:     strings.TrimSpace(item.DisplayName),
			Description:     strings.TrimSpace(item.Description),
			OwnedBy:         modelsOwner,
			ContextLength:   max(item.ContextWindow, 0),
			InputModalities: modalities,
		}
		if native := (protocol.NativeModel{Format: protocol.NativeModelsCodex, Entry: entry}); !siwc && native.Valid() {
			m.Native = &native
		}
		c.models = append(c.models, fillFromBuiltin(m, builtin))
	}
	return c, nil
}
