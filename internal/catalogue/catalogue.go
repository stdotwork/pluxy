package catalogue

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/httptransport"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

//go:generate go run ./gen.go

//go:embed snapshot.json
var embeddedSnapshot []byte

const (
	DefaultURL      = "https://models.dev/api.json"
	DefaultTimeout  = 10 * time.Second
	RefreshInterval = 24 * time.Hour
	unpricedRetry   = 50 * time.Minute
	unpricedFor     = 3 * 24 * time.Hour
	maxUnpriced     = 256
	maxRefreshBytes = 16 << 20
)

var (
	canonicalEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
	dateSuffixRE     = regexp.MustCompile(`-\d{8}$`)
	effortSuffixRE   = regexp.MustCompile(`-(?:` + strings.Join(append(slices.Clone(canonicalEfforts), "thinking"), "|") + `)$`)
)

var keptProviders = []string{
	"anthropic",
	"google-vertex-anthropic",
	"openai",
	"google",
	"google-vertex",
	"moonshotai",
	"moonshotai-cn",
	"kimi-code-plan-global",
	"kimi-code-plan-cn",
	"xai",
	"meta",
}

type Options struct {
	StatePath string
	URL       string
	Client    *http.Client
	Timeout   time.Duration
	Declared  func() []string
}

type Catalogue struct {
	statePath string
	url       string
	client    *http.Client
	timeout   time.Duration
	declared  func() []string

	refreshing chan struct{}

	mu         sync.RWMutex
	base       map[string]map[string]protocol.Model
	byProvider map[string]map[string]protocol.Model
	basePrices map[string]map[string]usage.Price
	prices     map[string]map[string]usage.Price
	etag       string
	asked      []string
	unpriced   map[string]unpricedModel
	fullUntil  time.Time
}

type unpricedModel struct {
	providers []string
	since     time.Time
}

func New(opts Options) *Catalogue {
	c := &Catalogue{
		statePath: opts.StatePath,
		url:       cmp.Or(opts.URL, DefaultURL),
		client:    opts.Client,
		timeout:   opts.Timeout,
		declared:  opts.Declared,
		asked:     keptProviders,

		refreshing: make(chan struct{}, 1),
	}
	if c.client == nil {
		c.client = &http.Client{Transport: httptransport.Default}
	}
	if c.timeout <= 0 {
		c.timeout = DefaultTimeout
	}
	base, basePrices, _, _, err := parseCatalogueJSON(embeddedSnapshot, nil)
	if err != nil {
		base, basePrices = map[string]map[string]protocol.Model{}, map[string]map[string]usage.Price{}
	}
	c.base, c.basePrices = base, basePrices
	c.byProvider = cloneProviders(base)
	c.prices = mergePrices(basePrices, nil)

	if c.statePath != "" {
		if raw, err := private.ReadFile(c.statePath); err == nil && len(raw) > 0 {
			if diskModels, diskPrices, meta, _, err := parseCatalogueJSON(raw, nil); err == nil && len(diskModels) > 0 {
				c.byProvider = mergeProviders(c.base, diskModels)
				c.prices = mergePrices(c.basePrices, diskPrices)
				c.etag = meta.ETag
				if meta.Asked != nil {
					c.asked = meta.Asked
				}
			}
		}
	}
	return c
}

func (c *Catalogue) LookupFor(decl *protocol.Catalogue, settings json.RawMessage, id string) (protocol.Model, bool) {
	key := strings.ToLower(strings.TrimSpace(id))
	key = strings.TrimPrefix(key, "models/")
	if key == "" {
		return protocol.Model{}, false
	}

	providers := providersFor(decl, settings)
	if len(providers) == 0 {
		return protocol.Model{}, false
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, provider := range providers {
		models := c.byProvider[provider]
		if m, ok := lookupModel(models, key); ok {
			return cloneModel(m), true
		}
		if i := strings.LastIndexByte(key, '/'); i >= 0 && i+1 < len(key) {
			if m, ok := lookupModel(models, key[i+1:]); ok {
				return cloneModel(m), true
			}
		}
	}
	return protocol.Model{}, false
}

func (c *Catalogue) PriceFor(decl *protocol.Catalogue, settings json.RawMessage, id string) (usage.Price, bool) {
	key := strings.ToLower(strings.TrimSpace(id))
	key = strings.TrimPrefix(key, "models/")
	if key == "" || decl == nil || decl.Any {
		return usage.Price{}, false
	}
	providers := providersFor(decl, settings)
	c.mu.RLock()
	p, ok := c.price(providers, key)
	c.mu.RUnlock()
	if ok {
		return p, true
	}
	if len(providers) > 0 {
		c.noteUnpriced(providers, key, time.Now())
	}
	return usage.Price{}, false
}

func (c *Catalogue) price(providers []string, key string) (usage.Price, bool) {
	for _, provider := range providers {
		prices := c.prices[provider]
		for _, k := range priceKeys(key) {
			if p, ok := prices[k]; ok {
				p.Tiers = slices.Clone(p.Tiers)
				return p, true
			}
		}
		if provider == "openai" {
			p := usage.Price{Model: key, Source: "OpenAI", Provider: provider}
			switch key {
			case "gpt-audio":
				p.Input, p.Output = 2.5, 10
			case "gpt-image-1":
				cached := 1.25
				p.Input, p.Output, p.CacheRead = 5, 40, &cached
			default:
				continue
			}
			return p, true
		}
	}
	return usage.Price{}, false
}

func (c *Catalogue) noteUnpriced(providers []string, key string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, seen := c.unpriced[key]; seen {
		return
	}
	if len(c.unpriced) >= maxUnpriced && !c.evictExpiredRetry(now) {
		return
	}
	if c.unpriced == nil {
		c.unpriced = map[string]unpricedModel{}
	}
	c.unpriced[key] = unpricedModel{providers, now}
}

func (c *Catalogue) evictExpiredRetry(now time.Time) bool {
	if now.Before(c.fullUntil) {
		return false
	}
	var oldest string
	var since time.Time
	for key, m := range c.unpriced {
		if since.IsZero() || m.since.Before(since) {
			oldest, since = key, m.since
		}
	}
	c.fullUntil = since.Add(unpricedFor)
	if now.Before(c.fullUntil) {
		return false
	}
	delete(c.unpriced, oldest)
	return true
}

func (c *Catalogue) waitsForPrice(now time.Time) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, m := range c.unpriced {
		if now.Sub(m.since) < unpricedFor {
			return true
		}
	}
	return false
}

func priceKeys(key string) []string {
	keys := []string{key, strings.TrimSuffix(key, "[1m]"), stripDate(key), stripDate(strings.TrimSuffix(key, "[1m]"))}
	if bare := effortSuffixRE.ReplaceAllString(key, ""); bare != key && bare != "" {
		keys = append(keys, bare, stripDate(bare))
	}
	return keys
}

func providersFor(decl *protocol.Catalogue, settings json.RawMessage) []string {
	switch {
	case decl == nil:
		return nil
	case decl.Any:
		return keptProviders
	}
	if len(decl.When) > 0 {
		var account map[string]json.RawMessage
		if json.Unmarshal(settings, &account) == nil {
			for _, w := range decl.When {
				if v, ok := account[w.Setting]; ok && string(v) != "null" {
					return w.Providers
				}
			}
		}
	}
	return decl.Providers
}

func lookupModel(models map[string]protocol.Model, key string) (protocol.Model, bool) {
	if m, ok := models[key]; ok {
		return m, true
	}
	for _, trimmed := range []string{
		strings.TrimSuffix(key, "[1m]"),
		strings.TrimSuffix(key, "-1m"),
		strings.TrimSuffix(key, "-preview"),
		key + "-preview",
	} {
		if trimmed != key && trimmed != "" {
			if m, ok := models[trimmed]; ok {
				return m, true
			}
		}
	}
	if undated := stripDate(key); undated != key && undated != "" {
		if m, ok := models[undated]; ok {
			return m, true
		}
	}
	return protocol.Model{}, false
}

func stripDate(id string) string {
	return dateSuffixRE.ReplaceAllString(id, "")
}

func (c *Catalogue) wanted() []string {
	want := slices.Clone(keptProviders)
	if c.declared == nil {
		return want
	}
	extra := slices.DeleteFunc(c.declared(), func(p string) bool { return p == "" || slices.Contains(keptProviders, p) })
	slices.Sort(extra)
	return append(want, slices.Compact(extra)...)
}

func (c *Catalogue) askedFor(want []string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !slices.ContainsFunc(want, func(p string) bool { return !slices.Contains(c.asked, p) })
}

func (c *Catalogue) Stale(now time.Time) bool {
	if c.statePath == "" || !c.askedFor(c.wanted()) {
		return true
	}
	info, err := os.Stat(c.statePath)
	if err != nil {
		return true
	}
	age := now.Sub(info.ModTime())
	return age >= RefreshInterval || age >= unpricedRetry && c.waitsForPrice(now)
}

func (c *Catalogue) Refresh(ctx context.Context) error {
	select {
	case c.refreshing <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-c.refreshing }()

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	want := c.wanted()
	c.mu.RLock()
	etag := c.etag
	c.mu.RUnlock()
	if etag != "" && c.askedFor(want) {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		if c.statePath != "" {
			now := time.Now()
			if err := os.Chtimes(c.statePath, now, now); err != nil {
				return err
			}
		}
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("catalogue refresh: status %d", resp.StatusCode)
	}
	raw, err := bounded.ReadAll(resp.Body, maxRefreshBytes)
	if errors.Is(err, bounded.ErrTooLarge) || (err == nil && len(raw) == 0) {
		return errors.New("catalogue refresh: empty or oversized response body")
	}
	if err != nil {
		return err
	}

	newETag := strings.TrimSpace(resp.Header.Get("ETag"))
	parsed, parsedPrices, meta, trimmedJSON, err := parseCatalogueJSON(raw, want)
	if err != nil {
		return err
	}
	if len(parsed) == 0 {
		return errors.New("catalogue refresh: response contained no models")
	}
	if newETag == "" {
		newETag = meta.ETag
	}

	if c.statePath != "" {
		if err := private.WritePath(c.statePath, attachMeta(trimmedJSON, stateMeta{ETag: newETag, Asked: want}), private.WriteOptions{}); err != nil {
			return err
		}
	}

	c.mu.Lock()
	c.byProvider = mergeProviders(c.base, parsed)
	c.prices = mergePrices(c.basePrices, parsedPrices)
	c.etag = newETag
	c.asked = want
	maps.DeleteFunc(c.unpriced, func(key string, m unpricedModel) bool {
		_, ok := c.price(m.providers, key)
		return ok
	})
	c.mu.Unlock()
	return nil
}

type rawProvider struct {
	Models map[string]rawModel `json:"models"`
}

type rawModel struct {
	Limit            *rawLimit         `json:"limit,omitempty"`
	Modalities       *rawModalities    `json:"modalities,omitempty"`
	ToolCall         bool              `json:"tool_call,omitempty"`
	Reasoning        bool              `json:"reasoning,omitempty"`
	ReasoningOptions []rawReasoningOpt `json:"reasoning_options,omitempty"`
	StructuredOutput bool              `json:"structured_output,omitempty"`
	Attachment       bool              `json:"attachment,omitempty"`
	Cost             *rawCost          `json:"cost,omitempty"`
}

type rawRates struct {
	Input        *float64 `json:"input,omitempty"`
	Output       *float64 `json:"output,omitempty"`
	CacheRead    *float64 `json:"cache_read,omitempty"`
	CacheWrite   *float64 `json:"cache_write,omitempty"`
	CacheWrite1h *float64 `json:"cache_write_1h,omitempty"`
	Reasoning    *float64 `json:"reasoning,omitempty"`
}

type rawCost struct {
	rawRates
	Tiers []rawTier `json:"tiers,omitempty"`
}

type rawTier struct {
	rawRates
	Tier struct {
		Type string `json:"type"`
		Size int64  `json:"size"`
	} `json:"tier"`
}

type rawLimit struct {
	Context int `json:"context,omitempty"`
	Input   int `json:"input,omitempty"`
	Output  int `json:"output,omitempty"`
}

type rawModalities struct {
	Input  []string `json:"input,omitempty"`
	Output []string `json:"output,omitempty"`
}

type rawReasoningOpt struct {
	Type   string   `json:"type"`
	Values []string `json:"values,omitempty"`
}

type stateMeta struct {
	ETag  string
	Asked []string
}

func parseCatalogueJSON(raw []byte, keep []string) (models map[string]map[string]protocol.Model, prices map[string]map[string]usage.Price, meta stateMeta, trimmed []byte, err error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, nil, stateMeta{}, nil, err
	}
	if rawETag, ok := top["_etag"]; ok {
		_ = json.Unmarshal(rawETag, &meta.ETag)
		delete(top, "_etag")
	}
	if rawAsked, ok := top["_asked"]; ok {
		_ = json.Unmarshal(rawAsked, &meta.Asked)
		delete(top, "_asked")
	}
	if keep == nil {
		keep = slices.Sorted(maps.Keys(top))
	}

	order := make([]string, 0, len(top))
	for _, p := range keep {
		if _, ok := top[p]; ok {
			order = append(order, p)
		}
	}

	models = map[string]map[string]protocol.Model{}
	prices = map[string]map[string]usage.Price{}
	trimmedProviders := map[string]rawProvider{}

	for _, p := range order {
		var rp rawProvider
		if err := json.Unmarshal(top[p], &rp); err != nil || len(rp.Models) == 0 {
			continue
		}
		ids := make([]string, 0, len(rp.Models))
		for id := range rp.Models {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		keptMap := make(map[string]rawModel, len(ids))
		providerModels := map[string]protocol.Model{}
		providerPrices := map[string]usage.Price{}
		for _, id := range ids {
			rm := trimRawModel(rp.Models[id])
			keptMap[id] = rm
			pm := toProtocolModel(id, rm)
			price, priced := toPrice(id, rm.Cost)
			price.Provider = p
			if priced && p == anthropicProvider {
				price = withHourWrite(price)
			}
			for _, key := range indexKeys(id) {
				if _, exists := providerModels[key]; !exists {
					providerModels[key] = pm
				}
				if _, exists := providerPrices[key]; priced && !exists {
					providerPrices[key] = price
				}
			}
		}
		if len(keptMap) > 0 {
			models[p] = providerModels
			prices[p] = providerPrices
			trimmedProviders[p] = rawProvider{Models: keptMap}
		}
	}

	if len(trimmedProviders) > 0 {
		trimmed, err = json.Marshal(trimmedProviders)
		if err != nil {
			return nil, nil, stateMeta{}, nil, err
		}
	}
	return models, prices, meta, trimmed, nil
}

const (
	anthropicProvider   = "anthropic"
	hourWriteTimesInput = 2
)

func withHourWrite(p usage.Price) usage.Price {
	if p.CacheWrite != nil && p.CacheWrite1h == nil {
		hour := p.Input * hourWriteTimesInput
		p.CacheWrite1h = &hour
	}
	for i := range p.Tiers {
		if p.Tiers[i].CacheWrite != nil && p.Tiers[i].CacheWrite1h == nil {
			hour := p.Tiers[i].Input * hourWriteTimesInput
			p.Tiers[i].CacheWrite1h = &hour
		}
	}
	return p
}

func toPrice(id string, c *rawCost) (usage.Price, bool) {
	rates, ok := toRates(c.rates())
	if !ok {
		return usage.Price{}, false
	}
	p := usage.Price{Model: id, Source: usage.SourceModelsDev, Rates: rates}
	for _, t := range c.Tiers {
		if tr, ok := toRates(t.rawRates); ok && t.Tier.Type == "context" && t.Tier.Size > 0 {
			p.Tiers = append(p.Tiers, usage.Tier{Above: t.Tier.Size, Rates: tr})
		}
	}
	return p, true
}

func (c *rawCost) rates() rawRates {
	if c == nil {
		return rawRates{}
	}
	return c.rawRates
}

func toRates(r rawRates) (usage.Rates, bool) {
	valid := func(v *float64) bool { return v == nil || (*v >= 0 && !math.IsInf(*v, 0) && !math.IsNaN(*v)) }
	if r.Input == nil || r.Output == nil || !valid(r.Input) || !valid(r.Output) || !valid(r.CacheRead) || !valid(r.CacheWrite) || !valid(r.CacheWrite1h) || !valid(r.Reasoning) {
		return usage.Rates{}, false
	}
	return usage.Rates{Input: *r.Input, Output: *r.Output, CacheRead: r.CacheRead, CacheWrite: r.CacheWrite, CacheWrite1h: r.CacheWrite1h, Reasoning: r.Reasoning}, true
}

func attachMeta(trimmed []byte, meta stateMeta) []byte {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &top); err != nil {
		return trimmed
	}
	if b, err := json.Marshal(meta.ETag); err == nil && meta.ETag != "" {
		top["_etag"] = b
	}
	if b, err := json.Marshal(meta.Asked); err == nil {
		top["_asked"] = b
	}
	if out, err := json.Marshal(top); err == nil {
		return out
	}
	return trimmed
}

func indexKeys(id string) []string {
	low := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(id), "models/"))
	if low == "" {
		return nil
	}
	keys := []string{low}
	add := func(k string) {
		if k != "" && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	if i := strings.LastIndexByte(low, '/'); i >= 0 && i+1 < len(low) {
		add(low[i+1:])
	}
	if idx := strings.IndexByte(low, '@'); idx > 0 {
		base, suffix := low[:idx], low[idx+1:]
		if suffix == "default" {
			add(base)
		} else {
			add(base + "-" + suffix)
			add(base)
		}
	}
	return keys
}

func trimRawModel(m rawModel) rawModel {
	var out rawModel
	if m.Limit != nil && (m.Limit.Context > 0 || m.Limit.Input > 0 || m.Limit.Output > 0) {
		out.Limit = &rawLimit{
			Context: max(m.Limit.Context, 0),
			Input:   max(m.Limit.Input, 0),
			Output:  max(m.Limit.Output, 0),
		}
	}
	if m.Modalities != nil && (len(m.Modalities.Input) > 0 || len(m.Modalities.Output) > 0) {
		out.Modalities = &rawModalities{
			Input:  slices.Clone(m.Modalities.Input),
			Output: slices.Clone(m.Modalities.Output),
		}
	}
	out.ToolCall = m.ToolCall
	out.Reasoning = m.Reasoning
	out.StructuredOutput = m.StructuredOutput
	out.Attachment = m.Attachment
	if _, ok := toPrice("", m.Cost); ok {
		out.Cost = &rawCost{rawRates: m.Cost.rawRates}
		for _, t := range m.Cost.Tiers {
			if _, ok := toRates(t.rawRates); ok && t.Tier.Type == "context" && t.Tier.Size > 0 {
				out.Cost.Tiers = append(out.Cost.Tiers, t)
			}
		}
	}
	for _, opt := range m.ReasoningOptions {
		if opt.Type == "effort" && len(opt.Values) > 0 {
			var vals []string
			for _, v := range opt.Values {
				v = strings.ToLower(strings.TrimSpace(v))
				if slices.Contains(canonicalEfforts, v) && !slices.Contains(vals, v) {
					vals = append(vals, v)
				}
			}
			if len(vals) > 0 {
				out.ReasoningOptions = []rawReasoningOpt{{Type: "effort", Values: vals}}
				out.Reasoning = true
			}
			break
		}
	}
	return out
}

func toProtocolModel(id string, rm rawModel) protocol.Model {
	var ctxLen, maxOut int
	if rm.Limit != nil {
		ctxLen = cmp.Or(rm.Limit.Input, rm.Limit.Context)
		maxOut = rm.Limit.Output
	}
	var inMod, outMod []string
	var vision, pdf bool
	if rm.Modalities != nil {
		for _, m := range rm.Modalities.Input {
			low := strings.ToLower(strings.TrimSpace(m))
			if low != "" {
				inMod = append(inMod, low)
			}
			switch low {
			case "image":
				vision = true
			case "pdf":
				pdf = true
			}
		}
		for _, m := range rm.Modalities.Output {
			low := strings.ToLower(strings.TrimSpace(m))
			if low != "" {
				outMod = append(outMod, low)
			}
		}
	}
	var levels []string
	for _, opt := range rm.ReasoningOptions {
		if opt.Type == "effort" && len(opt.Values) > 0 {
			levels = slices.Clone(opt.Values)
			break
		}
	}
	return protocol.Model{
		ID:                  id,
		ContextLength:       ctxLen,
		MaxCompletionTokens: maxOut,
		InputModalities:     inMod,
		OutputModalities:    outMod,
		Capabilities: &protocol.ModelCapabilities{
			Tools:            rm.ToolCall,
			StructuredOutput: rm.StructuredOutput,
			Vision:           vision,
			PDF:              pdf,
			Reasoning:        rm.Reasoning || len(levels) > 0,
			ReasoningLevels:  levels,
		},
	}
}

func cloneModel(m protocol.Model) protocol.Model {
	m.GenerationMethods = slices.Clone(m.GenerationMethods)
	m.InputModalities = slices.Clone(m.InputModalities)
	m.OutputModalities = slices.Clone(m.OutputModalities)
	if m.Capabilities != nil {
		c := *m.Capabilities
		c.ReasoningLevels = slices.Clone(c.ReasoningLevels)
		m.Capabilities = &c
	}
	return m
}

func cloneProviders(src map[string]map[string]protocol.Model) map[string]map[string]protocol.Model {
	dst := make(map[string]map[string]protocol.Model, len(src))
	for provider, models := range src {
		dst[provider] = cloneMap(models)
	}
	return dst
}

func mergeProviders(base, overlay map[string]map[string]protocol.Model) map[string]map[string]protocol.Model {
	merged := cloneProviders(base)
	for provider, models := range overlay {
		if merged[provider] == nil {
			merged[provider] = map[string]protocol.Model{}
		}
		for key, model := range models {
			merged[provider][key] = cloneModel(model)
		}
	}
	return merged
}

func mergePrices(base, overlay map[string]map[string]usage.Price) map[string]map[string]usage.Price {
	merged := make(map[string]map[string]usage.Price, len(base))
	for provider, prices := range base {
		merged[provider] = maps.Clone(prices)
	}
	for provider, prices := range overlay {
		if merged[provider] == nil {
			merged[provider] = map[string]usage.Price{}
		}
		maps.Copy(merged[provider], prices)
	}
	return merged
}

func cloneMap(src map[string]protocol.Model) map[string]protocol.Model {
	dst := make(map[string]protocol.Model, len(src))
	for k, v := range src {
		dst[k] = cloneModel(v)
	}
	return dst
}
