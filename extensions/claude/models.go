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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var modelLog = sdk.NewModelListLog("claude", os.Stderr)

const (
	modelsTimeout  = 10 * time.Second
	modelsPageSize = 1000
	modelsMaxPages = 100
	modelsMaxBody  = 8 << 20
)

//go:embed models.json
var modelsJSON []byte

func listModels(ctx context.Context, call sdk.ModelsCall) (*protocol.ModelList, error) {
	switch models, read := fetchModels(ctx, call); read {
	case listRead:
		return &protocol.ModelList{
			OwnedBy:      "anthropic",
			From:         protocol.ModelListFromAccount,
			NativeFormat: protocol.NativeModelsAnthropic,
			Models:       models,
		}, nil
	case listAbsent:
		return &protocol.ModelList{}, nil
	}
	return builtinModels()
}

type listResult int

const (
	listFailed listResult = iota
	listRead
	listAbsent
)

func builtinModels() (*protocol.ModelList, error) {
	var list protocol.ModelList
	if err := json.Unmarshal(modelsJSON, &list); err != nil {
		return nil, err
	}
	list.From = protocol.ModelListFromExtension
	list.NativeFormat = protocol.NativeModelsAnthropic
	return &list, nil
}

type support struct {
	Supported bool `json:"supported"`
}

type listedCapabilities struct {
	ImageInput        *support `json:"image_input"`
	PDFInput          *support `json:"pdf_input"`
	StructuredOutputs *support `json:"structured_outputs"`
	Thinking          *support `json:"thinking"`
	Effort            struct {
		Low    *support `json:"low"`
		Medium *support `json:"medium"`
		High   *support `json:"high"`
		XHigh  *support `json:"xhigh"`
		Max    *support `json:"max"`
	} `json:"effort"`
}

func (c *listedCapabilities) model(deprecatedAt int64) *protocol.ModelCapabilities {
	if c == nil || c.ImageInput == nil || c.PDFInput == nil || c.StructuredOutputs == nil || c.Thinking == nil {
		return nil
	}
	var levels []string
	for _, l := range []struct {
		name    string
		support *support
	}{{"low", c.Effort.Low}, {"medium", c.Effort.Medium}, {"high", c.Effort.High}, {"xhigh", c.Effort.XHigh}, {"max", c.Effort.Max}} {
		if l.support != nil && l.support.Supported {
			levels = append(levels, l.name)
		}
	}
	return &protocol.ModelCapabilities{
		// Anthropic's list has no capability for tool use; every Claude model has it:
		// https://platform.claude.com/docs/en/models/overview
		Tools:            true,
		StructuredOutput: c.StructuredOutputs.Supported,
		Vision:           c.ImageInput.Supported,
		PDF:              c.PDFInput.Supported,
		Reasoning:        c.Thinking.Supported || len(levels) > 0,
		ReasoningLevels:  levels,
		DeprecatedAt:     deprecatedAt,
	}
}

func unixSeconds(rfc3339 string) int64 {
	t, err := time.Parse(time.RFC3339Nano, rfc3339)
	if err != nil {
		return 0
	}
	return t.Unix()
}

func fetchModels(ctx context.Context, call sdk.ModelsCall) ([]protocol.Model, listResult) {
	s, err := accountSettings(call.Account)
	gateway := err == nil && !isAnthropicBase(s.BaseURL)
	fail := func(reason string) ([]protocol.Model, listResult) {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, listFailed
		}
		modelLog.Failed(call.Account.ID, call.Account.Credential, reason, "serving the built-in list")
		return nil, listFailed
	}
	absent := func(reason string) ([]protocol.Model, listResult) {
		if !gateway {
			return fail(reason)
		}
		modelLog.Failed(call.Account.ID, call.Account.Credential, reason, "the gateway has no model list, so the account takes any model name")
		return nil, listAbsent
	}
	if setAuth(make(http.Header), call.Account.Credential, gateway) != nil {
		return fail("the account has no usable credential")
	}
	if err != nil {
		return fail("the account's settings are invalid")
	}
	base, err := url.Parse(s.BaseURL + "/v1/models")
	if err != nil {
		return fail("the base URL is invalid")
	}

	ctx, cancel := context.WithTimeout(ctx, modelsTimeout)
	defer cancel()

	var (
		models  []protocol.Model
		seen    = make(map[string]bool)
		afterID string
	)
	for range modelsMaxPages {
		u := *base
		q := u.Query()
		q.Set("limit", strconv.Itoa(modelsPageSize))
		if afterID != "" {
			q.Set("after_id", afterID)
		}
		u.RawQuery = q.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return fail("the request could not be built")
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Anthropic-Version", anthropicVersion)
		if req, err = authorize(req, call.Account.Credential); err != nil {
			return fail("the account has no usable credential")
		}

		resp, err := client.Do(req)
		if err != nil {
			return fail(sdk.RequestFailure(err))
		}
		raw, readErr := bounded.ReadAll(resp.Body, modelsMaxBody)
		resp.Body.Close()
		switch {
		case len(models) == 0 && slices.Contains([]int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented}, resp.StatusCode):
			return absent(fmt.Sprintf("HTTP %d", resp.StatusCode))
		case resp.StatusCode < 200 || resp.StatusCode > 299:
			return fail(fmt.Sprintf("HTTP %d", resp.StatusCode))
		}
		if errors.Is(readErr, bounded.ErrTooLarge) {
			return fail(fmt.Sprintf("the reply is larger than %d MiB", modelsMaxBody>>20))
		}
		if readErr != nil {
			return fail("reading the reply failed")
		}

		var page struct {
			Data    []json.RawMessage `json:"data"`
			HasMore bool              `json:"has_more"`
			LastID  string            `json:"last_id"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return fail("the reply was not valid JSON")
		}
		var lastID string
		for _, entry := range page.Data {
			var item struct {
				ID             string              `json:"id"`
				DisplayName    string              `json:"display_name"`
				CreatedAt      string              `json:"created_at"`
				DeprecatedAt   string              `json:"deprecated_at"`
				MaxInputTokens int                 `json:"max_input_tokens"`
				MaxTokens      int                 `json:"max_tokens"`
				Capabilities   *listedCapabilities `json:"capabilities"`
			}
			if err := json.Unmarshal(entry, &item); err != nil {
				return fail("the reply was not valid JSON")
			}
			id := strings.TrimSpace(item.ID)
			lastID = id
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			m := protocol.Model{
				ID:                  id,
				DisplayName:         strings.TrimSpace(item.DisplayName),
				Created:             unixSeconds(item.CreatedAt),
				OwnedBy:             "anthropic",
				ContextLength:       max(item.MaxInputTokens, 0),
				MaxCompletionTokens: max(item.MaxTokens, 0),
				Capabilities:        item.Capabilities.model(max(unixSeconds(item.DeprecatedAt), 0)),
			}
			if len(entry) <= protocol.MaxNativeModel {
				m.Native = &protocol.NativeModel{Format: protocol.NativeModelsAnthropic, Entry: entry}
			}
			models = append(models, m)
		}
		if !page.HasMore {
			break
		}
		next := cmp.Or(strings.TrimSpace(page.LastID), lastID)
		if next == "" || next == afterID {
			break
		}
		afterID = next
	}
	if len(models) == 0 {
		return absent("the list holds no models")
	}
	modelLog.OK(call.Account.ID)
	pulledOutputLimits.Store(call.Account.ID, outputLimits(models))
	return models, listRead
}

var pulledOutputLimits sync.Map

var limitReads sync.Map

const limitRereadAfter = 5 * time.Minute

func listedOutputLimits(accountID string) map[string]int {
	v, _ := pulledOutputLimits.Load(accountID)
	l, _ := v.(map[string]int)
	return l
}

func listedOrReadOutputLimits(account protocol.Account, model string) map[string]int {
	if l := listedOutputLimits(account.ID); l != nil {
		return l
	}
	if _, known := maxOutputTokens(model, nil); known {
		return nil
	}
	now := time.Now()
	if last, loaded := limitReads.LoadOrStore(account.ID, now); loaded {
		if now.Sub(last.(time.Time)) < limitRereadAfter || !limitReads.CompareAndSwap(account.ID, last, now) {
			return nil
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		fetchModels(ctx, sdk.ModelsCall{Account: account})
	}()
	return nil
}

func outputLimits(models []protocol.Model) map[string]int {
	out := map[string]int{}
	for _, m := range models {
		if m.MaxCompletionTokens > 0 {
			out[strings.ToLower(m.ID)] = m.MaxCompletionTokens
		}
	}
	return out
}

var builtinOutputLimits = sync.OnceValue(func() map[string]int {
	list, err := builtinModels()
	if err != nil {
		return nil
	}
	return outputLimits(list.Models)
})

var dated = regexp.MustCompile(`-\d{8}$`)

func maxOutputTokens(model string, listed map[string]int) (n int, ok bool) {
	name := strings.ToLower(strings.TrimSpace(model))
	name, _, _ = strings.Cut(name, "[")
	name, _, _ = strings.Cut(name, "@")
	if _, rest, found := strings.Cut(name, "anthropic."); found {
		name = rest
	}
	for _, limits := range []map[string]int{listed, builtinOutputLimits()} {
		if n, ok := outputLimit(limits, name); ok {
			return n, true
		}
	}
	return 0, false
}

func outputLimit(limits map[string]int, name string) (int, bool) {
	if n, ok := limits[name]; ok {
		return n, true
	}
	if suffix := dated.FindStringIndex(name); suffix != nil {
		name = name[:suffix[0]]
		if n, ok := limits[name]; ok {
			return n, true
		}
	}
	var lowest int
	for id, n := range limits {
		if strings.HasPrefix(id, name) && dated.ReplaceAllString(id, "") == name {
			if lowest == 0 || n < lowest {
				lowest = n
			}
		}
	}
	return lowest, lowest > 0
}
