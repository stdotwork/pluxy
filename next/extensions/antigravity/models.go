package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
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
)

var (
	lastMu     sync.Mutex
	lastModels = map[string]keptList{}
	modelsNow  = time.Now
)

const lastModelsTTL = 6 * time.Hour

type keptList struct {
	models []protocol.Model
	used   time.Time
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
	key := strings.Join([]string{call.Account.ID, readData(c).ProjectID, s.BaseURL, s.UserAgent}, "\x00")
	models, ok := fetchModels(ctx, s, c.AccessToken, readData(c).ProjectID)
	lastMu.Lock()
	defer lastMu.Unlock()
	now := modelsNow()
	for k, kept := range lastModels {
		if now.Sub(kept.used) > lastModelsTTL {
			delete(lastModels, k)
		}
	}
	list.From = protocol.ModelListFromAccount
	if !ok {
		kept, found := lastModels[key]
		if !found {
			list.From = protocol.ModelListFromExtension
			list.Models = slices.Clone(catalog)
			return list, nil
		}
		models = kept.models
	}
	list.Models = models
	lastModels[key] = keptList{models: models, used: now}
	return list, nil
}

type listedModel struct {
	DisplayName     string `json:"displayName"`
	MaxTokens       int    `json:"maxTokens"`
	MaxOutputTokens int    `json:"maxOutputTokens"`
	SupportsImages  bool   `json:"supportsImages"`
	SupportsVideo   bool   `json:"supportsVideo"`
	IsInternal      bool   `json:"isInternal"`
	Disabled        bool   `json:"disabled"`
}

func fetchModels(ctx context.Context, s settings, token, project string) ([]protocol.Model, bool) {
	body, _ := json.Marshal(map[string]string{"project": project})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.BaseURL+"/v1internal:fetchAvailableModels", bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", s.UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, false
	}
	raw, err := bounded.ReadAll(resp.Body, maxModelsReply)
	if err != nil {
		return nil, false
	}
	var reply struct {
		Models map[string]json.RawMessage `json:"models"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply.Models == nil || len(reply.Models) > maxModelIDs {
		return nil, false
	}
	known := make(map[string]protocol.Model, len(catalog))
	for _, m := range catalog {
		known[m.ID] = m
	}
	keys := make([]string, 0, len(reply.Models))
	for k := range reply.Models {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	models := []protocol.Model{}
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		id := strings.ToLower(strings.TrimSpace(k))
		if id == "" || len(id) > maxModelIDLen || seen[id] {
			continue
		}
		var l listedModel
		_ = json.Unmarshal(reply.Models[k], &l)
		name := strings.TrimSpace(l.DisplayName)
		m, inCatalog := known[id]
		if l.IsInternal || l.Disabled || name == "" && !inCatalog {
			continue
		}
		seen[id] = true
		if !inCatalog {
			m = protocol.Model{ID: id, OwnedBy: "antigravity", InputModalities: []string{"text"}, OutputModalities: []string{"text"}}
			if l.SupportsImages {
				m.InputModalities = append(m.InputModalities, "image")
			}
			if l.SupportsVideo {
				m.InputModalities = append(m.InputModalities, "video")
			}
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
		models = append(models, m)
	}
	slices.SortFunc(models, func(a, b protocol.Model) int { return strings.Compare(a.ID, b.ID) })
	return models, true
}
