package core

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

const (
	sharedTextMost   = 256
	usageNoticeEvery = 2 * time.Second
	usageLenderWait  = 10 * time.Second
	usageAheadMost   = 5 * time.Minute
	usageLatencyMost = float64(24 * time.Hour / time.Millisecond)
	usageCostMost    = 10000.0
	usageTokensMost  = 1_000_000_000
)

var errUsageNotSaved = errors.New("this home cannot save usage records now")

var errLenderNotReady = errors.New("this home is still working out which accounts it lends")

type sharedUsage struct {
	ReplyNote     string       `json:"reply_note,omitempty"`
	SpendID       string       `json:"spend_id,omitempty"`
	PaidExtra     bool         `json:"paid_extra,omitempty"`
	ServiceTier   string       `json:"service_tier,omitempty"`
	CostReason    string       `json:"cost_reason,omitempty"`
	ID            string       `json:"id,omitempty"`
	Timestamp     time.Time    `json:"timestamp"`
	Endpoint      string       `json:"endpoint,omitempty"`
	Stream        bool         `json:"stream,omitempty"`
	Model         string       `json:"model,omitempty"`
	UpstreamModel string       `json:"upstream_model,omitempty"`
	ServedModel   string       `json:"served_model,omitempty"`
	Provider      string       `json:"provider,omitempty"`
	Account       string       `json:"account,omitempty"`
	AccountName   string       `json:"account_name,omitempty"`
	AccountKind   string       `json:"account_kind,omitempty"`
	ChainStep     int          `json:"chain_step,omitempty"`
	ChainModel    string       `json:"chain_model,omitempty"`
	Why           string       `json:"why,omitempty"`
	PinnedAccount string       `json:"pinned_account,omitempty"`
	Attempts      int          `json:"attempts,omitempty"`
	KeyID         string       `json:"key_id,omitempty"`
	Label         string       `json:"label,omitempty"`
	Package       string       `json:"package,omitempty"`
	Failed        bool         `json:"failed,omitempty"`
	Status        int          `json:"status,omitempty"`
	ErrorCode     string       `json:"error_code,omitempty"`
	Error         string       `json:"error,omitempty"`
	RetryAt       *time.Time   `json:"retry_at,omitempty"`
	LatencyMS     int64        `json:"latency_ms"`
	TTFTMS        *int64       `json:"ttft_ms,omitempty"`
	Tokens        usage.Tokens `json:"tokens"`
	CostUSD       *float64     `json:"cost_usd,omitempty"`
	CostMissing   string       `json:"cost_missing,omitempty"`
	CostSource    string       `json:"cost_source,omitempty"`
	CostEstimated bool         `json:"cost_estimated,omitempty"`
}

func (c *Core) shareUsage(e usage.Event) {
	if e.Device != "" || c.node == nil {
		return
	}
	c.node.SendUsage(func() json.RawMessage {
		if e.LinkGeneration != c.node.LinkGeneration() {
			return nil
		}
		if e.HomeKey != nil {
			e.KeyID, e.Label = e.HomeKey.ID, e.HomeKey.Label
		}
		if e.RetryAt != nil {
			at := c.node.AtHome(*e.RetryAt)
			e.RetryAt = &at
		}
		s := sharedUsage{SpendID: e.SpendID, PaidExtra: e.PaidExtra, ServiceTier: e.ServiceTier, CostReason: e.CostReason, ID: e.ID, Timestamp: c.node.AtHome(e.Timestamp), Endpoint: e.Endpoint, Stream: e.Stream, Model: e.Model, UpstreamModel: e.UpstreamModel,
			ServedModel: e.ServedModel, Provider: e.Provider, Account: e.PublicID, AccountName: e.AccountName, AccountKind: e.AccountKind, ChainStep: e.ChainStep, ChainModel: e.ChainModel,
			Why: e.Why, PinnedAccount: e.PinnedAccount, Attempts: e.Attempts, KeyID: e.KeyID, Label: e.Label, Package: e.Package, Failed: e.Failed, Status: e.Status,
			ErrorCode: e.ErrorCode, Error: e.Error, RetryAt: e.RetryAt, LatencyMS: e.LatencyMS, TTFTMS: e.TTFTMS, Tokens: e.Tokens, CostUSD: e.CostUSD, CostMissing: e.CostMissing,
			CostSource: e.CostSource, CostEstimated: e.Price != nil && e.CostUSD != nil && e.CostSource == "", ReplyNote: e.ReplyNote}
		raw, err := json.Marshal(s)
		if err != nil {
			log.Printf("error: link: a usage record for your home: %v", err)
			return nil
		}
		return raw
	})
}

func (c *Core) takeDeviceUsage(device, name string, records []json.RawMessage) (int, error) {
	cfg := c.Config()
	if !cfg.Usage.On() {
		return len(records), nil
	}
	if !c.lender.awaitFirstPass(usageLenderWait) {
		return 0, errLenderNotReady
	}
	lent := c.lender.lentPublicIDs()
	now := time.Now()
	var oldest time.Time
	if days := cfg.Usage.KeepDaysValue(); days > 0 {
		today := now.UTC().Truncate(24 * time.Hour)
		oldest = today.AddDate(0, 0, -(days - 1))
	}
	refused := 0
	stored := false
	taken := len(records)
	for i, raw := range records {
		var s sharedUsage
		if err := json.Unmarshal(raw, &s); err != nil {
			refused++
			continue
		}
		e, err := s.event(now)
		if err != nil {
			refused++
			continue
		}
		if !oldest.IsZero() && e.Timestamp.Before(oldest) {
			continue
		}
		if id, ok := lent[e.Account]; ok {
			e.Account = id
		}
		e.Device, e.DeviceName = device, name
		if _, kept := c.usage.Keep(e); !kept {
			taken = i
			break
		}
		stored = true
	}
	if refused > 0 {
		log.Printf("link: %d usage records from %s (%s) were not stored: they are not usage records this home reads", refused, name, device)
	}
	c.usage.Sync()
	if taken == 0 && len(records) > 0 {
		return 0, errUsageNotSaved
	}
	if taken < len(records) {
		log.Printf("link: the usage records from %s (%s) are stored up to %d of %d: this home cannot save more now, and the rest are sent again", name, device, taken, len(records))
	}
	if stored {
		c.deviceUsageArrived()
	}
	return taken, nil
}

func (s sharedUsage) event(now time.Time) (usage.Event, error) {
	switch {
	case s.Timestamp.IsZero() || s.Timestamp.After(now.Add(usageAheadMost)):
		return usage.Event{}, errors.New("no time, or a time ahead of this home's clock")
	case s.Model == "" && s.Endpoint == "":
		return usage.Event{}, errors.New("neither a model nor an endpoint")
	case !inRange(float64(s.LatencyMS), 0, usageLatencyMost) || (s.TTFTMS != nil && !inRange(float64(*s.TTFTMS), 0, usageLatencyMost)) ||
		(s.CostUSD != nil && !inRange(*s.CostUSD, 0, usageCostMost)) || s.Status < 0 || s.Status > 999 ||
		s.Attempts < 0 || s.ChainStep < 0 || impossibleTokens(s.Tokens):
		return usage.Event{}, errors.New("a negative, non-finite or implausible number")
	}
	if s.ReplyNote != usage.ReplyEmpty && s.ReplyNote != usage.ReplyReasoningOnly {
		s.ReplyNote = ""
	}
	return usage.Event{SpendID: sharedText(s.SpendID), PaidExtra: s.PaidExtra, ServiceTier: sharedText(s.ServiceTier), CostReason: sharedText(s.CostReason), ID: sharedText(s.ID), Timestamp: s.Timestamp.UTC(), Endpoint: sharedText(s.Endpoint), Stream: s.Stream, Model: sharedText(s.Model),
		UpstreamModel: sharedText(s.UpstreamModel), ServedModel: sharedText(s.ServedModel), Provider: sharedText(s.Provider), Account: sharedText(s.Account),
		AccountName: sharedText(s.AccountName), AccountKind: sharedText(s.AccountKind), ChainStep: s.ChainStep, ChainModel: sharedText(s.ChainModel), Why: sharedText(s.Why), PinnedAccount: sharedText(s.PinnedAccount),
		Attempts: s.Attempts, KeyID: sharedText(s.KeyID), Label: sharedText(s.Label), Package: sharedText(s.Package), Failed: s.Failed,
		Status: s.Status, ErrorCode: sharedText(s.ErrorCode), Error: usage.ErrorText(s.Error), RetryAt: s.RetryAt, LatencyMS: s.LatencyMS, TTFTMS: s.TTFTMS, Tokens: s.Tokens, CostUSD: s.CostUSD,
		CostMissing: sharedText(s.CostMissing), CostSource: sharedText(s.CostSource), CostEstimated: s.CostEstimated, ReplyNote: s.ReplyNote}, nil
}

func impossibleTokens(t usage.Tokens) bool {
	for _, n := range []*int64{t.Input, t.Output, t.Reasoning, t.Cached, t.CacheWrite, t.CacheWrite1h, t.Total} {
		if n != nil && (*n < 0 || *n > usageTokensMost) {
			return true
		}
	}
	return false
}

func inRange(v, lo, hi float64) bool {
	return v >= lo && v <= hi
}

func sharedText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > sharedTextMost {
		s = string(r[:sharedTextMost])
	}
	return s
}

func (c *Core) deviceUsageArrived() {
	c.usageNoticeMu.Lock()
	defer c.usageNoticeMu.Unlock()
	if c.usageNotice != nil {
		return
	}
	wait := max(usageNoticeEvery-time.Since(c.usageNoticed), 0)
	c.usageNotice = time.AfterFunc(wait, func() {
		c.usageNoticeMu.Lock()
		c.usageNotice, c.usageNoticed = nil, time.Now()
		c.usageNoticeMu.Unlock()
		c.publishLinkEvent(management.EventDevicesChanged, management.DevicesChanged{Usage: true})
	})
}

func (c *Core) fillDeviceRequests(devices []management.Device) {
	ids := make([]string, len(devices))
	for i := range devices {
		ids[i] = devices[i].ID
	}
	counts := c.usage.DeviceRequests(time.Now(), ids)
	for i, id := range ids {
		n := counts[id]
		devices[i].Requests = &management.DeviceRequests{Today: n.Today, LastHour: n.LastHour}
	}
}
