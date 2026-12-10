package uipiece

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/protocol"
)

const Version = 0

const (
	SlotHomeCard        = "home.card"
	SlotAccountDetail   = "account.detail"
	SlotUsageChart      = "usage.chart"
	SlotRequestDetail   = "request.detail"
	SlotExtensionDetail = "extension.detail"
	SlotToolsConnection = "tools.connection"
	SlotTray            = "tray"
)

var Slots = []string{SlotHomeCard, SlotAccountDetail, SlotUsageChart, SlotRequestDetail, SlotExtensionDetail, SlotToolsConnection, SlotTray}

const SlotRoutingStrategy = "routing.strategy"

var SuggestSlots = append(slices.Clone(Slots), SlotRoutingStrategy)

const (
	SourceProgram      = "program"
	SourceCounter      = "counter"
	SourceQuotaAccount = "quota.account"
	SourceQuotaPool    = "quota.pool"
	SourceQuotaHistory = "quota.history"
)

var Sources = []string{SourceProgram, SourceCounter, SourceQuotaAccount, SourceQuotaPool, SourceQuotaHistory}

const (
	CounterRuleMatches   = "rule_matches"
	CounterRuleRefusals  = "rule_refusals"
	CounterHookRefusals  = "hook_refusals"
	CounterHookTimeouts  = "hook_timeouts"
	CounterHookOverloads = "hook_overloads"
)

var Counters = []string{CounterRuleMatches, CounterRuleRefusals, CounterHookRefusals, CounterHookTimeouts, CounterHookOverloads}

const (
	MaxPieces             = 32
	DefaultRefreshSeconds = 60
	MinRefreshSeconds     = 5
	MaxRefreshSeconds     = 86400
	CounterDays           = 7
	maxTitle              = 80
	maxSummary            = 300
)

type Decl struct {
	Slot           string `json:"slot"`
	ID             string `json:"id"`
	Title          string `json:"title"`
	Summary        string `json:"summary,omitempty"`
	Shape          string `json:"shape"`
	Source         string `json:"source,omitempty"`
	Counter        string `json:"counter,omitempty"`
	Label          string `json:"label,omitempty"`
	RefreshSeconds *int   `json:"refresh_seconds,omitempty"`
}

func (d *Decl) UnmarshalJSON(b []byte) error {
	type plain Decl
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p plain
	if err := dec.Decode(&p); err != nil {
		return fmt.Errorf("a piece: %w", err)
	}
	*d = Decl(p)
	return nil
}

func (d Decl) From() string {
	if d.Source == "" {
		return SourceProgram
	}
	return d.Source
}

func (d Decl) Refresh() int {
	if d.RefreshSeconds == nil {
		return DefaultRefreshSeconds
	}
	return *d.RefreshSeconds
}

func (d Decl) CounterLabel() string {
	if d.Label != "" {
		return d.Label
	}
	return "today"
}

type Package struct {
	Runs     bool
	HasRules bool
	HasHooks bool
}

var pieceID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func Check(decls []Decl, version *int, p Package) error {
	if version != nil && *version != Version {
		return fmt.Errorf("contributes.pieces_version %d needs a newer pluxy (this one reads pieces version %d)", *version, Version)
	}
	if version != nil && len(decls) == 0 {
		return fmt.Errorf("contributes.pieces_version is the version of the package's pieces, and it has none")
	}
	if len(decls) > MaxPieces {
		return fmt.Errorf("contributes.pieces lists more than %d pieces", MaxPieces)
	}
	for i, d := range decls {
		if err := d.check(p); err != nil {
			return fmt.Errorf("contributes.pieces[%d] (%s): %w", i, d.ID, err)
		}
		if slices.IndexFunc(decls, func(o Decl) bool { return o.ID == d.ID }) != i {
			return fmt.Errorf("contributes.pieces: the id %q is used twice", d.ID)
		}
	}
	return nil
}

func (d Decl) check(p Package) error {
	if !pieceID.MatchString(d.ID) {
		return fmt.Errorf("id must be 1 to 64 lower-case letters, digits, _ or -, starting with a letter or digit")
	}
	if !slices.Contains(Slots, d.Slot) {
		return fmt.Errorf("slot %q is not a slot that takes pieces (%s)", d.Slot, strings.Join(Slots, ", "))
	}
	if err := text("title", d.Title, maxTitle, true); err != nil {
		return err
	}
	if err := text("summary", d.Summary, maxSummary, false); err != nil {
		return err
	}
	if !slices.Contains(protocol.Shapes, d.Shape) {
		return fmt.Errorf("shape %q is not a piece shape (%s)", d.Shape, strings.Join(protocol.Shapes, ", "))
	}
	if d.Slot == SlotTray && d.Shape != protocol.ShapeStat {
		return fmt.Errorf("slot %q only takes %q pieces", SlotTray, protocol.ShapeStat)
	}
	if r := d.RefreshSeconds; r != nil && (*r < MinRefreshSeconds || *r > MaxRefreshSeconds) {
		return fmt.Errorf("refresh_seconds must be from %d to %d", MinRefreshSeconds, MaxRefreshSeconds)
	}
	if d.Counter != "" && d.From() != SourceCounter {
		return fmt.Errorf("counter is only read with source %q", SourceCounter)
	}
	if d.Label != "" && d.From() != SourceCounter {
		return fmt.Errorf("label is only read with source %q; a program sends its own labels", SourceCounter)
	}
	if err := text("label", d.Label, protocol.MaxPieceLabel, false); err != nil {
		return err
	}
	switch d.From() {
	case SourceProgram:
		if !p.Runs {
			return fmt.Errorf("its data comes from the package's program, and the package has none: declare programs and protocol, or name a core source (%s)", strings.Join(Sources[1:], ", "))
		}
	case SourceCounter:
		return d.checkCounter(p)
	case SourceQuotaAccount:
		if d.Shape != protocol.ShapeMeters || d.Slot != SlotAccountDetail {
			return fmt.Errorf("source %q gives meters in the %s slot", SourceQuotaAccount, SlotAccountDetail)
		}
	case SourceQuotaPool:
		if d.Shape != protocol.ShapeMeters {
			return fmt.Errorf("source %q gives meters", SourceQuotaPool)
		}
	case SourceQuotaHistory:
		if d.Shape != protocol.ShapeChart || d.Slot != SlotAccountDetail {
			return fmt.Errorf("source %q gives a chart in the %s slot", SourceQuotaHistory, SlotAccountDetail)
		}
	default:
		return fmt.Errorf("source %q is not a piece source (%s)", d.Source, strings.Join(Sources, ", "))
	}
	return nil
}

func (d Decl) checkCounter(p Package) error {
	if d.Shape != protocol.ShapeStat && d.Shape != protocol.ShapeChart {
		return fmt.Errorf("source %q gives a stat (today) or a chart (the last %d days)", SourceCounter, CounterDays)
	}
	switch d.Counter {
	case CounterRuleMatches, CounterRuleRefusals:
		if !p.HasRules {
			return fmt.Errorf("counter %q counts the package's rules, and it has none", d.Counter)
		}
	case CounterHookRefusals, CounterHookTimeouts, CounterHookOverloads:
		if !p.HasHooks {
			return fmt.Errorf("counter %q counts the package's hooks, and it has none", d.Counter)
		}
	default:
		return fmt.Errorf("counter must be one of %s", strings.Join(Counters, ", "))
	}
	return nil
}

func (d Decl) Params() []string {
	switch d.Slot {
	case SlotAccountDetail:
		return []string{"account"}
	case SlotRequestDetail:
		return []string{"request"}
	}
	return nil
}

func SlotParams(slot string) []string { return Decl{Slot: slot}.Params() }

func text(field, s string, limit int, required bool) error {
	switch {
	case s == "" && required:
		return fmt.Errorf("%s must be set", field)
	case !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl):
		return fmt.Errorf("%s must be one line of text", field)
	case utf8.RuneCountInString(s) > limit:
		return fmt.Errorf("%s is longer than %d characters", field, limit)
	}
	return nil
}
