package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

//go:embed models.json
var modelsJSON []byte

var catalog = func() []protocol.Model {
	var m []protocol.Model
	if err := json.Unmarshal(modelsJSON, &m); err != nil {
		panic("antigravity: models.json: " + err.Error())
	}
	return m
}()

const (
	maxModelsReply = 8 << 20
	maxModelIDs    = 1024
	maxModelIDLen  = 256
	maxKeptLists   = 256

	lastModelsTTL   = 6 * time.Hour
	firstModelRetry = 2 * time.Minute
	lastModelRetry  = 30 * time.Minute
)

var (
	lastMu     sync.Mutex
	lastModels = map[string]*keptList{}
	modelsNow  = time.Now
	jitter     = rand.Float64
)

type modelMeta struct {
	MaxOutputTokens   int
	Thinking          bool
	ThinkingBudget    int
	MinThinkingBudget int
	WebSearch         bool
	Image             bool
}

type keptList struct {
	models   []protocol.Model
	meta     map[string]modelMeta
	pulled   bool
	used     time.Time
	failures int
	retryAt  time.Time
}

func listKey(accountID, project, baseURL string) string {
	return strings.Join([]string{accountID, project, baseURL}, "\x00")
}

func listModels(ctx context.Context, call sdk.ModelsCall) (*protocol.ModelList, error) {
	list := &protocol.ModelList{OwnedBy: "antigravity"}
	s, err := readSettings(ctx, call.Account.Settings)
	if err != nil {
		return nil, err
	}
	c := call.Account.Credential
	if c == nil || c.AccessToken == "" {
		return list, nil
	}
	project := readData(c).ProjectID
	key := listKey(call.Account.ID, project, s.BaseURL)

	lastMu.Lock()
	now := modelsNow()
	dropUnused(now)
	kept := lastModels[key]
	wait := kept != nil && now.Before(kept.retryAt)
	lastMu.Unlock()

	var pulled *keptList
	if !wait {
		pulled = fetchModels(ctx, s, c.AccessToken, project)
	}

	lastMu.Lock()
	defer lastMu.Unlock()
	now = modelsNow()
	kept = lastModels[key]
	switch {
	case pulled != nil:
		kept = pulled
	case kept == nil:
		kept = &keptList{}
	}
	if pulled == nil && !wait {
		kept.failures++
		kept.retryAt = now.Add(modelRetryAfter(kept.failures))
	}
	kept.used = now
	keep(key, kept)
	list.From = protocol.ModelListFromAccount
	if !kept.pulled {
		list.From = protocol.ModelListFromExtension
		list.Models = slices.Clone(catalog)
		return list, nil
	}
	list.Models = slices.Clone(kept.models)
	return list, nil
}

func modelRetryAfter(failures int) time.Duration {
	d := firstModelRetry << min(failures-1, 4)
	d = min(d, lastModelRetry)
	return d/2 + time.Duration(jitter()*float64(d/2))
}

func dropUnused(now time.Time) {
	for k, kept := range lastModels {
		if now.Sub(kept.used) > lastModelsTTL {
			delete(lastModels, k)
		}
	}
}

func keep(key string, kept *keptList) {
	if _, ok := lastModels[key]; !ok && len(lastModels) >= maxKeptLists {
		oldest := ""
		for k, v := range lastModels {
			if oldest == "" || v.used.Before(lastModels[oldest].used) {
				oldest = k
			}
		}
		delete(lastModels, oldest)
	}
	lastModels[key] = kept
}

func metaFor(accountID, project, baseURL, model string) modelMeta {
	id := strings.ToLower(strings.TrimSpace(model))
	lastMu.Lock()
	kept := lastModels[listKey(accountID, project, baseURL)]
	var m modelMeta
	found := false
	if kept != nil && kept.pulled {
		m, found = kept.meta[id]
	}
	lastMu.Unlock()
	if found {
		return m
	}
	for _, c := range catalog {
		if c.ID == id {
			return modelMeta{MaxOutputTokens: c.MaxCompletionTokens, Image: slices.Contains(c.OutputModalities, "image")}
		}
	}
	return modelMeta{}
}

type listedModel struct {
	DisplayName       string `json:"displayName"`
	MaxTokens         int    `json:"maxTokens"`
	MaxOutputTokens   int    `json:"maxOutputTokens"`
	SupportsImages    bool   `json:"supportsImages"`
	SupportsVideo     bool   `json:"supportsVideo"`
	SupportsThinking  bool   `json:"supportsThinking"`
	ThinkingBudget    int    `json:"thinkingBudget"`
	MinThinkingBudget int    `json:"minThinkingBudget"`
	IsInternal        bool   `json:"isInternal"`
	Disabled          bool   `json:"disabled"`
}

type modelsReply struct {
	Models          map[string]json.RawMessage `json:"models"`
	WebSearch       []string                   `json:"webSearchModelIds"`
	ImageGeneration []string                   `json:"imageGenerationModelIds"`
	Deprecated      map[string]json.RawMessage `json:"deprecatedModelIds"`
}

func modelID(raw string) string {
	id := strings.ToLower(strings.TrimSpace(raw))
	return strings.TrimPrefix(id, "models/")
}

func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[modelID(id)] = true
	}
	return set
}

func fetchModels(ctx context.Context, s settings, token, project string) *keptList {
	body, _ := json.Marshal(map[string]string{"project": project})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.BaseURL+"/v1internal:fetchAvailableModels", bytes.NewReader(body))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", s.UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil
	}
	raw, err := bounded.ReadAll(resp.Body, maxModelsReply)
	if err != nil {
		return nil
	}
	var reply modelsReply
	if json.Unmarshal(raw, &reply) != nil || reply.Models == nil || len(reply.Models) > maxModelIDs ||
		len(reply.WebSearch) > maxModelIDs || len(reply.ImageGeneration) > maxModelIDs || len(reply.Deprecated) > maxModelIDs {
		return nil
	}
	known := make(map[string]protocol.Model, len(catalog))
	for _, m := range catalog {
		known[m.ID] = m
	}
	webSearch, image := idSet(reply.WebSearch), idSet(reply.ImageGeneration)
	deprecated := map[string]bool{}
	for k := range reply.Deprecated {
		deprecated[modelID(k)] = true
	}
	keys := make([]string, 0, len(reply.Models))
	for k := range reply.Models {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	kept := &keptList{models: []protocol.Model{}, meta: map[string]modelMeta{}, pulled: true}
	for _, k := range keys {
		id := modelID(k)
		if _, seen := kept.meta[id]; id == "" || len(id) > maxModelIDLen || seen || deprecated[id] {
			continue
		}
		var l listedModel
		_ = json.Unmarshal(reply.Models[k], &l)
		name := strings.TrimSpace(l.DisplayName)
		m, inCatalog := known[id]
		if l.IsInternal || l.Disabled || name == "" && !inCatalog {
			continue
		}
		if !inCatalog {
			m = protocol.Model{ID: id, OwnedBy: "antigravity", InputModalities: []string{"text"}, OutputModalities: []string{"text"}}
			if l.SupportsImages {
				m.InputModalities = append(m.InputModalities, "image")
			}
			if l.SupportsVideo {
				m.InputModalities = append(m.InputModalities, "video")
			}
		}
		if image[id] && !slices.Contains(m.OutputModalities, "image") {
			m.OutputModalities = append(slices.Clone(m.OutputModalities), "image")
		}
		if name != "" {
			m.DisplayName = name
			if m.Description == "" {
				m.Description = name
			}
		}
		if l.MaxTokens > 0 {
			m.ContextLength = l.MaxTokens
		}
		if l.MaxOutputTokens > 0 {
			m.MaxCompletionTokens = l.MaxOutputTokens
		}
		kept.models = append(kept.models, m)
		kept.meta[id] = modelMeta{
			MaxOutputTokens:   m.MaxCompletionTokens,
			Thinking:          l.SupportsThinking,
			ThinkingBudget:    l.ThinkingBudget,
			MinThinkingBudget: l.MinThinkingBudget,
			WebSearch:         webSearch[id],
			Image:             slices.Contains(m.OutputModalities, "image"),
		}
	}
	slices.SortFunc(kept.models, func(a, b protocol.Model) int { return strings.Compare(a.ID, b.ID) })
	return kept
}
