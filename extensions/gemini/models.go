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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var modelLog = sdk.NewModelListLog("gemini", os.Stderr)

const (
	modelsTimeout  = 10 * time.Second
	modelsPageSize = 1000
	modelsMaxPages = 100
	modelsMaxBody  = 8 << 20
)

//go:embed models.json
var geminiModelsJSON []byte

//go:embed vertex-models.json
var vertexModelsJSON []byte

func listModels(ctx context.Context, call sdk.ModelsCall) (*protocol.ModelList, error) {
	s, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	var (
		models   []protocol.Model
		ok       bool
		fallback = geminiModelsJSON
	)
	if s.Vertex != nil {
		fallback = vertexModelsJSON
		models, ok = fetchVertexModels(ctx, call.Account.ID, s, call.Account.Credential)
	} else {
		models, ok = fetchGeminiModels(ctx, call.Account.ID, s.BaseURL, call.Account.Credential)
	}
	if !ok {
		return builtinModels(fallback)
	}
	rememberModels(call.Account.ID, s, models)
	return &protocol.ModelList{
		OwnedBy: "google",
		From:    protocol.ModelListFromAccount,
		Models:  models,
	}, nil
}

func builtinModels(raw []byte) (*protocol.ModelList, error) {
	var list protocol.ModelList
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	list.From = protocol.ModelListFromExtension
	return &list, nil
}

var pulled = struct {
	sync.Mutex
	byAccount map[string]pulledList
}{byAccount: map[string]pulledList{}}

type pulledList struct {
	baseURL string
	models  map[string]protocol.Model
}

func rememberModels(accountID string, s settings, models []protocol.Model) {
	byID := make(map[string]protocol.Model, len(models))
	for _, m := range models {
		byID[m.ID] = m
	}
	pulled.Lock()
	defer pulled.Unlock()
	pulled.byAccount[accountID] = pulledList{baseURL: s.BaseURL, models: byID}
}

func accountModel(accountID string, s settings, model string) protocol.Model {
	model = strings.TrimPrefix(model, "models/")
	pulled.Lock()
	var m protocol.Model
	if list := pulled.byAccount[accountID]; list.baseURL == s.BaseURL {
		m = list.models[model]
	}
	pulled.Unlock()
	builtin := builtinModel(s, model)
	if len(m.GenerationMethods) == 0 {
		m.GenerationMethods = builtin.GenerationMethods
	}
	m.OutputTokenLimit = cmp.Or(m.OutputTokenLimit, m.MaxCompletionTokens, builtin.OutputTokenLimit, builtin.MaxCompletionTokens)
	return m
}

var (
	geminiBuiltin = sync.OnceValue(func() []protocol.Model { return builtinList(geminiModelsJSON) })
	vertexBuiltin = sync.OnceValue(func() []protocol.Model { return builtinList(vertexModelsJSON) })
)

func builtinList(raw []byte) []protocol.Model {
	list, err := builtinModels(raw)
	if err != nil {
		return nil
	}
	return list.Models
}

func builtinModel(s settings, id string) protocol.Model {
	models := geminiBuiltin()
	if s.Vertex != nil {
		models = vertexBuiltin()
	}
	if i := slices.IndexFunc(models, func(m protocol.Model) bool { return m.ID == id }); i >= 0 {
		return models[i]
	}
	return protocol.Model{}
}

func generatesContent(m protocol.Model) bool {
	return len(m.GenerationMethods) == 0 || slices.Contains(m.GenerationMethods, "generateContent") ||
		slices.Contains(m.GenerationMethods, "streamGenerateContent")
}

func generateNotFound(err error, m protocol.Model) error {
	var e *llm.Error
	if errors.As(err, &e) && e.Code == llm.CodeNotFound && !generatesContent(m) {
		e.Scope = llm.ScopeRequest
	}
	return err
}

func listedCapabilities(id string, methods []string) *protocol.ModelCapabilities {
	if !slices.Contains(methods, "generateContent") {
		return nil
	}
	return geminigenerate.Capabilities(id)
}

func fetchGeminiModels(ctx context.Context, accountID, baseURL string, cred *protocol.Credential) ([]protocol.Model, bool) {
	if cred == nil || cred.Kind != protocol.CredentialAPIKey || cred.APIKey == "" {
		return nil, false
	}
	base, err := url.Parse(baseURL + "/v1beta/models")
	if err != nil {
		return nil, modelsRead(ctx, accountID, cred, "the base URL is invalid")
	}

	ctx, cancel := context.WithTimeout(ctx, modelsTimeout)
	defer cancel()

	var (
		models []protocol.Model
		seen   = make(map[string]bool)
	)
	authorize := func(h http.Header) { h.Set("X-Goog-Api-Key", cred.APIKey) }
	_, reason := readModelPages(ctx, base, authorize, func(raw []byte) (string, error) {
		var page struct {
			Models []struct {
				Name                       string   `json:"name"`
				Version                    string   `json:"version"`
				DisplayName                string   `json:"displayName"`
				Description                string   `json:"description"`
				InputTokenLimit            int      `json:"inputTokenLimit"`
				OutputTokenLimit           int      `json:"outputTokenLimit"`
				SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return "", err
		}
		for _, item := range page.Models {
			rawName := strings.TrimSpace(item.Name)
			id := strings.TrimPrefix(rawName, "models/")
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			name := rawName
			if !strings.HasPrefix(name, "models/") {
				name = "models/" + id
			}
			inLimit := max(item.InputTokenLimit, 0)
			outLimit := max(item.OutputTokenLimit, 0)
			models = append(models, protocol.Model{
				ID:                  id,
				Name:                name,
				DisplayName:         strings.TrimSpace(item.DisplayName),
				Description:         strings.TrimSpace(item.Description),
				Version:             strings.TrimSpace(item.Version),
				OwnedBy:             "google",
				ContextLength:       inLimit,
				MaxCompletionTokens: outLimit,
				InputTokenLimit:     inLimit,
				OutputTokenLimit:    outLimit,
				GenerationMethods:   item.SupportedGenerationMethods,
				Capabilities:        listedCapabilities(id, item.SupportedGenerationMethods),
			})
		}
		return page.NextPageToken, nil
	})
	if reason == "" && len(models) == 0 {
		reason = "the list holds no models"
	}
	return models, modelsRead(ctx, accountID, cred, reason)
}

func fetchVertexModels(ctx context.Context, accountID string, s settings, cred *protocol.Credential) ([]protocol.Model, bool) {
	if cred == nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, modelsTimeout)
	defer cancel()

	host := s.BaseURL
	var (
		authorize func(http.Header)
		sa        *serviceAccount
		token     string
	)
	switch {
	case cred.Kind == protocol.CredentialAPIKey && cred.APIKey != "":
		authorize = func(h http.Header) { h.Set("X-Goog-Api-Key", cred.APIKey) }
		if host == "" {
			host = vertexHost("")
		}
	case cred.Kind == CredentialServiceAccount:
		var err error
		if sa, token, _, err = serviceAccountAccess(cred); err != nil {
			return nil, modelsRead(ctx, accountID, cred, "the service account key is not usable")
		}
		if token, err = accessToken(ctx, sa, token); err != nil {
			return nil, modelsRead(ctx, accountID, cred, "no access token for the service account")
		}
		authorize = func(h http.Header) { h.Set("Authorization", "Bearer "+token) }
		if host == "" {
			host = vertexHost(s.Vertex.Location)
		}
	default:
		return nil, false
	}
	base, err := url.Parse(publisherModelsURL(host))
	if err != nil {
		return nil, modelsRead(ctx, accountID, cred, "the base URL is invalid")
	}

	builtin := vertexBuiltin()
	var (
		models []protocol.Model
		seen   = make(map[string]bool)
	)
	status, reason := readModelPages(ctx, base, authorize, func(raw []byte) (string, error) {
		var page struct {
			PublisherModels []struct {
				Name string `json:"name"`
			} `json:"publisherModels"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return "", err
		}
		for _, item := range page.PublisherModels {
			id, ok := strings.CutPrefix(strings.TrimSpace(item.Name), "publishers/google/models/")
			embedding := strings.HasPrefix(id, "text-embedding-") || strings.HasPrefix(id, "text-multilingual-embedding-") ||
				strings.HasPrefix(id, "gemini-embedding-")
			if !ok || seen[id] || !embedding && !strings.HasPrefix(id, "gemini-") {
				continue
			}
			seen[id] = true
			m := protocol.Model{ID: id, Name: "models/" + id, OwnedBy: "google", Capabilities: geminigenerate.Capabilities(id)}
			if i := slices.IndexFunc(builtin, func(b protocol.Model) bool { return b.ID == id }); i >= 0 {
				m = builtin[i]
			} else if embedding {
				m.GenerationMethods = []string{"embedContent"}
			}
			models = append(models, m)
		}
		return page.NextPageToken, nil
	})
	if sa != nil && status == http.StatusUnauthorized {
		tokens.invalidate(ctx, sa, token)
	}
	if reason == "" && len(models) == 0 {
		reason = "the list holds no Gemini models"
	}
	if reason == "" {
		for _, b := range builtin {
			if !seen[b.ID] {
				models = append(models, b)
			}
		}
	}
	return models, modelsRead(ctx, accountID, cred, reason)
}

func publisherModelsURL(base string) string {
	for _, cut := range []string{"/publishers/", "/projects/"} {
		base, _, _ = strings.Cut(base, cut)
	}
	return versionSegment.ReplaceAllString(base, "") + "/v1beta1/publishers/google/models"
}

func modelsRead(ctx context.Context, accountID string, cred *protocol.Credential, failure string) bool {
	switch {
	case failure == "":
		modelLog.OK(accountID)
		return true
	case !errors.Is(ctx.Err(), context.Canceled):
		modelLog.Failed(accountID, cred, failure, sdk.BuiltinModelList)
	}
	return false
}

func readModelPages(ctx context.Context, base *url.URL, authorize func(http.Header), add func(raw []byte) (string, error)) (status int, failure string) {
	pageToken := ""
	for range modelsMaxPages {
		u := *base
		q := u.Query()
		q.Set("pageSize", strconv.Itoa(modelsPageSize))
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		u.RawQuery = q.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return 0, "the request could not be built"
		}
		req.Header.Set("Accept", "application/json")
		authorize(req.Header)

		resp, err := client.Do(req)
		if err != nil {
			return 0, sdk.RequestFailure(err)
		}
		raw, readErr := bounded.ReadAll(resp.Body, modelsMaxBody)
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		if errors.Is(readErr, bounded.ErrTooLarge) {
			return resp.StatusCode, fmt.Sprintf("the reply is larger than %d MiB", modelsMaxBody>>20)
		}
		if readErr != nil {
			return resp.StatusCode, "reading the reply failed"
		}
		next, err := add(raw)
		if err != nil {
			return resp.StatusCode, "the reply was not valid JSON"
		}
		next = strings.TrimSpace(next)
		if next == "" || next == pageToken {
			break
		}
		pageToken = next
	}
	return http.StatusOK, ""
}
