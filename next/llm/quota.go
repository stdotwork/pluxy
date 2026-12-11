package llm

import "encoding/json"

type Quota struct {
	Plan string `json:"plan,omitempty"`
	// PlanTier places the plan on a fixed ladder, one of protocol.PlanTiers (minor version 37). Core drops
	// any other value, and the value from an extension below minor version 37.
	PlanTier string `json:"plan_tier,omitempty"`
	// PlanEndsAt is when the subscription ends, in Unix seconds; zero means unknown (0.10).
	PlanEndsAt int64        `json:"plan_ends_at,omitempty"`
	Limits     []QuotaLimit `json:"limits"`
	// Resets are the banked resets the account holds (minor version 57). Core drops them from an
	// extension below minor version 57.
	Resets []QuotaReset `json:"resets,omitempty"`
	// Raw holds the provider's replies the quota was read from, as one JSON object.
	Raw json.RawMessage `json:"raw,omitempty"`
}

// Every amount is optional: a provider reports a share used, amounts, or both.
type QuotaLimit struct {
	// ID names the limit within the extension, stable across calls (for example "five_hour").
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	// UsedPercent is the share of the limit used, from 0 to 100.
	UsedPercent *float64 `json:"used_percent,omitempty"`
	// Used, Limit and Remaining are amounts in Unit.
	Used      *float64 `json:"used,omitempty"`
	Limit     *float64 `json:"limit,omitempty"`
	Remaining *float64 `json:"remaining,omitempty"`
	// Unit is what the amounts count, for example "requests", "tokens", "credits" or "usd".
	Unit      string `json:"unit,omitempty"`
	Unlimited bool   `json:"unlimited,omitempty"`
	// ResetsAt is when the limit resets, in Unix seconds.
	ResetsAt      int64 `json:"resets_at,omitempty"`
	WindowSeconds int64 `json:"window_seconds,omitempty"`
	// Models are the models the limit applies to, when not all of the account's.
	Models []string `json:"models,omitempty"`
	// Feature is true when the limit counts one feature of the plan (code review, another
	// app's allowance, a credit pool for one product) rather than the account's requests to its
	// models (minor version 18). Core never holds an account or a model on such a limit. A
	// feature's limit lists no Models.
	Feature bool `json:"feature,omitempty"`
	// ExtraUsage is true when the limit counts paid use past the plan's own limits, such as
	// Claude's Extra Usage (minor version 61). When the plan's limits that apply to a model are
	// used up and this one has room, the provider keeps serving at a price, so core holds the
	// account back unless its spend_extra_usage is on. It has room when it shows a share used
	// below 100 or an amount remaining; a limit with neither, such as one that is switched off,
	// has none.
	ExtraUsage bool `json:"extra_usage,omitempty"`
	// Note is a short sentence for people about the limit, such as why extra usage is off
	// (minor version 61).
	Note string `json:"note,omitempty"`
}

// QuotaReset is a banked reset the account holds: something a person may spend, through
// protocol.OpUseReset, to reset some of the account's limits.
type QuotaReset struct {
	// ID is the provider's name for the reset, sent back unchanged to use it.
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	// Left is how many uses it has left; 0 means 1.
	Left int `json:"left,omitempty"`
	// ExpiresAt is when it can no longer be used, in Unix seconds.
	ExpiresAt int64 `json:"expires_at,omitempty"`
	// Usable is true when it can be used now; Reason says why not otherwise.
	Usable bool   `json:"usable"`
	Reason string `json:"reason,omitempty"`
	// Clears are the IDs of the limits it resets.
	Clears []string `json:"clears,omitempty"`
}
