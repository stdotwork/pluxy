package protocol

import "encoding/json"

// RouteMinor is the minor version that adds routing strategies and virtual models.
const RouteMinor = 43

// PreviewMinor is the minor version that adds previews: route calls with Preview set.
const PreviewMinor = 55

// OpRoute is listed in describe's operations by a program that runs its package's routing
// strategies or virtual models (minor version 43). Route calls travel on hook connections (OpHook),
// as route.call frames answered by route.result frames, one call at a time on each connection.
const OpRoute = "route"

const (
	// TypeRouteCall is a frame core sends on a hook connection: one routing decision to make.
	TypeRouteCall = "route.call"
	// TypeRouteResult is the program's answer to a route.call, with the call's ID.
	TypeRouteResult = "route.result"
)

// Router kinds, a RouteCall's Kind.
const (
	RouterStrategy = "strategy"
	RouterModel    = "model"
)

// Reasons a route call is made.
const (
	// RouteFirst asks a strategy for the first account of a request; RouteRetry for the next one
	// after an attempt failed.
	RouteFirst = "first"
	RouteRetry = "retry"
	// RouteUser asks a virtual model for a request that starts a conversation, or one with no
	// session key; RouteContinuation for one whose session's last request finished; RouteRetry
	// for one whose session's last request failed.
	RouteUser         = "user"
	RouteContinuation = "continuation"
)

// Limits on what crosses a route call.
const (
	MaxRouteValidMS = 5000
	MaxRouteState   = 16 << 10
	MaxRoutePrompt  = 16 << 10
	MaxRouteTargets = 8
	// MaxRouteResult is the largest route.result frame core reads; a longer one fails the call.
	MaxRouteResult = 64 << 10
	// MaxRouteName is the longest account ID or model name in an order or targets.
	MaxRouteName = 256
)

// RouteCall asks a program for one routing decision: an order of accounts from a strategy
// (Strategy set) or the real models to try from a virtual model (Model set).
type RouteCall struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	// Router is the strategy's or the virtual model's id in the manifest.
	Router string `json:"router"`
	Kind   string `json:"kind"`
	// BudgetMS is how long core waits for the result, from when it sent the call; past it core
	// closes the connection and routes without the answer.
	BudgetMS int64 `json:"budget_ms"`
	// Preview asks what the router would answer now, for a dry run such as GET /route, and not for
	// a request (minor version 55): the router must not change any state it keeps, and core keeps
	// nothing of the answer. A preview carries no request (Request is empty) and no Prompt. Core
	// sends previews only to a program that reports minor version 55 or later.
	Preview  bool                  `json:"preview,omitempty"`
	Strategy *RouteStrategyRequest `json:"strategy,omitempty"`
	Model    *RouteModelRequest    `json:"model,omitempty"`
}

// RouteStrategyRequest is what a strategy decides from. It never carries a credential or the
// request's content.
type RouteStrategyRequest struct {
	// Model is the model the accounts are asked for: the client's, or a chain step's or virtual
	// model's target.
	Model  string `json:"model"`
	Reason string `json:"reason"`
	// Failed is the attempt that failed, on a retry.
	Failed *RouteFailure `json:"failed,omitempty"`
	// Request is what core knows of the client's request, as a hook sees it.
	Request HookRequest `json:"request"`
	// Candidates are the accounts core would choose between now: those of the highest priority
	// that are free to take the request. Always at least two.
	Candidates []RouteCandidate `json:"candidates"`
}

// RouteCandidate is one account a strategy may put first.
type RouteCandidate struct {
	// ID is the account's public ID, as client replies and hooks name it.
	ID string `json:"id"`
	// Provider is the ID of the package that serves the account; Kind its credential's kind.
	Provider string `json:"provider"`
	Kind     string `json:"kind,omitempty"`
	// Model is the account's name upstream for the model asked.
	Model    string `json:"model"`
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
	// Active is how many requests the account serves now.
	Active int `json:"active"`
	// Plan, PlanTier and Limits are the account's last quota reading, read at QuotaAt (Unix
	// seconds); absent when core has none.
	Plan     string       `json:"plan,omitempty"`
	PlanTier string       `json:"plan_tier,omitempty"`
	Limits   []QuotaLimit `json:"limits,omitempty"`
	QuotaAt  int64        `json:"quota_at,omitempty"`
}

// RouteFailure is an attempt or request that failed.
type RouteFailure struct {
	Model   string `json:"model"`
	Account string `json:"account,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// RouteModelRequest is what a virtual model decides from.
type RouteModelRequest struct {
	// Model is the virtual model's name, as the client asked for it.
	Model  string `json:"model"`
	Reason string `json:"reason"`
	// Previous is the real model that served the session's last request.
	Previous string `json:"previous,omitempty"`
	// Failed is how the session's last request failed, when Reason is retry.
	Failed *RouteFailure `json:"failed,omitempty"`
	// State is what the router returned for this session last time.
	State   json.RawMessage `json:"state,omitempty"`
	Request HookRequest     `json:"request"`
	// Prompt is the text of the request's last user message, at most MaxRoutePrompt bytes, sent
	// only to a virtual model that declares needs: ["prompt"].
	Prompt string `json:"prompt,omitempty"`
}

// RouteResult answers a RouteCall. A strategy sets Order, account IDs best first, and may set
// ValidMS (at most MaxRouteValidMS) to let core reuse the order for the same model while the
// candidates stay the same. A virtual model sets Targets, real model names in the order to try
// (at most MaxRouteTargets), and may set State (at most MaxRouteState bytes) to get back on the
// session's next request. Error, when set, says the router could not decide; core counts it as
// the router failing.
type RouteResult struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Order   []string        `json:"order,omitempty"`
	ValidMS int64           `json:"valid_ms,omitempty"`
	Targets []string        `json:"targets,omitempty"`
	State   json.RawMessage `json:"state,omitempty"`
	Error   string          `json:"error,omitempty"`
}
