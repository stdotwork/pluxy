package protocol

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

// HostMinor is the minor version that adds events and host calls on the attach connection.
const HostMinor = 42

// NativeMinor is the minor version that adds the host calls quota.refresh and accounts.models,
// generate with a request that has only a native body, the hook field native, and formats on
// every request, attempt and reply hook.
const NativeMinor = 46

// Frame types on the attach connection since minor version 42.
const (
	// TypeEvent carries one event core published (Event) to a program whose package listens to
	// its type. It has no reply.
	TypeEvent = "event"
	// TypeHost is a call the program makes into core: Method and Params, under an ID of the
	// program's own.
	TypeHost = "host"
	// TypeHostResult is core's answer to a host call, with the call's ID and either Result or
	// Error.
	TypeHostResult = "host.result"
)

// Event types core publishes. A package's own events are ExtEventPrefix, its ID, a dot and the
// event's name.
const (
	EventRequestFinished = "request.finished"
	EventAccountChanged  = "account.changed"
	EventQuotaUpdated    = "quota.updated"
	EventPackageChanged  = "package.changed"
	EventConfigChanged   = "config.changed"
	EventCoreStarted     = "core.started"
	EventNotification    = "notification"
	ExtEventPrefix       = "ext."
)

// Permissions a package lists in its manifest.
const (
	PermAccountsRead = "accounts.read"
	PermQuotaRead    = "quota.read"
	PermUsageRead    = "usage.read"
	PermNotify       = "notify"
	PermGenerate     = "generate"
	PermRoutingWrite = "routing.write"
)

// Host call methods.
const (
	HostStateGet       = "state.get"
	HostStatePut       = "state.put"
	HostStateDelete    = "state.delete"
	HostStateList      = "state.list"
	HostAccountsList   = "accounts.list"
	HostQuotaGet       = "quota.get"
	HostUsageQuery     = "usage.query"
	HostNotify         = "notify"
	HostGenerate       = "generate"
	HostRoutingReset   = "routing.reset"
	HostEventsEmit     = "events.emit"
	HostQuotaRefresh   = "quota.refresh"
	HostAccountsModels = "accounts.models"
	HostQuotaHistory   = "quota.history"
)

// Error codes of host calls besides the llm codes they share with error events.
const (
	CodePermissionDenied = "permission_denied"
	CodeTooLarge         = "too_large"
)

// Limits of host calls.
const (
	MaxHostCallID       = 64
	MaxHostCallsWaiting = 16
	MaxStateKey         = 256
	MaxStateValue       = 1 << 20
	MaxStateBytes       = 64 << 20
	MaxStateKeys        = 10000
	MaxNotifyTitle      = 120
	MaxNotifyBody       = 1000
	MaxEmitData         = 64 << 10
	MaxUsageLimit       = 1000
	DefaultUsageLimit   = 100
	MaxListenedEvents   = 32
)

var hostPermissions = map[string]string{
	HostStateGet:       "",
	HostStatePut:       "",
	HostStateDelete:    "",
	HostStateList:      "",
	HostAccountsList:   PermAccountsRead,
	HostQuotaGet:       PermQuotaRead,
	HostUsageQuery:     PermUsageRead,
	HostNotify:         PermNotify,
	HostGenerate:       PermGenerate,
	HostRoutingReset:   PermRoutingWrite,
	HostEventsEmit:     "",
	HostQuotaRefresh:   PermQuotaRead,
	HostAccountsModels: PermAccountsRead,
	HostQuotaHistory:   PermQuotaRead,
}

// HostPermission returns the permission a host call method needs ("" for none), and whether
// core knows the method.
func HostPermission(method string) (string, bool) {
	p, ok := hostPermissions[method]
	return p, ok
}

var eventPermissions = map[string]string{
	EventRequestFinished: PermUsageRead,
	EventAccountChanged:  PermAccountsRead,
	EventQuotaUpdated:    PermQuotaRead,
	EventPackageChanged:  "",
	EventConfigChanged:   "",
	EventCoreStarted:     "",
	EventNotification:    PermAccountsRead,
	EventPiecesChanged:   "",
}

var (
	extEventName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	packageID    = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*/[a-z0-9][a-z0-9.-]*$`)
)

// ValidPackageID reports whether id is a package ID: publisher/name, each part in lower-case
// letters, digits, '-' and '.', starting with a letter or digit.
func ValidPackageID(id string) bool { return packageID.MatchString(id) }

// EventPermission returns the permission listening to an event type needs ("" for none), and
// whether the type is one a package may listen to: one of core's, or ExtEvent of a package.
func EventPermission(typ string) (string, bool) {
	if p, ok := eventPermissions[typ]; ok {
		return p, true
	}
	pkg, name, ok := SplitExtEvent(typ)
	return "", ok && pkg != "" && name != ""
}

// EventTypes lists core's event types a package can listen to, sorted.
func EventTypes() []string { return slices.Sorted(maps.Keys(eventPermissions)) }

// ValidExtEventName reports whether name may be emitted with events.emit.
func ValidExtEventName(name string) bool { return extEventName.MatchString(name) }

// ExtEvent is the event type a package's events.emit of name publishes.
func ExtEvent(pkg, name string) string { return ExtEventPrefix + pkg + "." + name }

// SplitExtEvent splits a package event type into the package ID and the event's name.
func SplitExtEvent(typ string) (pkg, name string, ok bool) {
	rest, found := strings.CutPrefix(typ, ExtEventPrefix)
	i := strings.LastIndexByte(rest, '.')
	if !found || i < 0 {
		return "", "", false
	}
	pkg, name = rest[:i], rest[i+1:]
	if !ValidPackageID(pkg) || !extEventName.MatchString(name) {
		return "", "", false
	}
	return pkg, name, true
}

// Event is one event core published: on the management event stream, and in an event frame to
// a listening program.
type Event struct {
	ID   uint64          `json:"id"`
	Type string          `json:"type"`
	At   time.Time       `json:"at"`
	Lost uint64          `json:"lost,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
}

type StateKey struct {
	Key string `json:"key"`
}

type StateValue struct {
	Found bool            `json:"found"`
	Value json.RawMessage `json:"value,omitempty"`
}

type StatePut struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

type StateFound struct {
	Found bool `json:"found"`
}

type StateList struct {
	Prefix string `json:"prefix,omitempty"`
}

type StateKeys struct {
	Keys []string `json:"keys"`
}

type AccountsQuery struct {
	Provider string `json:"provider,omitempty"`
}

// HostAccount is an account as accounts.list shows it: never a credential.
type HostAccount struct {
	ID        string     `json:"id"`
	PublicID  string     `json:"public_id,omitempty"`
	Label     string     `json:"label,omitempty"`
	Provider  string     `json:"provider,omitempty"`
	Kind      string     `json:"kind,omitempty"`
	State     string     `json:"state"`
	Until     *time.Time `json:"until,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	Disabled  bool       `json:"disabled,omitempty"`
	Priority  int        `json:"priority,omitempty"`
	QuotaOnly bool       `json:"quota_only,omitempty"`
}

type HostAccounts struct {
	Accounts []HostAccount `json:"accounts"`
}

type AccountRef struct {
	Account string `json:"account,omitempty"`
}

// QuotaReading is the last quota core read of an account.
type QuotaReading struct {
	Account   string    `json:"account"`
	PublicID  string    `json:"public_id,omitempty"`
	Label     string    `json:"label,omitempty"`
	Provider  string    `json:"provider,omitempty"`
	FetchedAt time.Time `json:"fetched_at"`
	// Source is how core got the reading (minor version 51): "check" when core asked the
	// provider, "reply" when a reply the account served showed it.
	Source string `json:"source,omitempty"`
	Quota  *Quota `json:"quota"`
}

// QuotaHistoryQuery asks for the readings core kept of one account (minor version 51): those taken
// at Since or later and, when Until is set, at Until or earlier, in Unix seconds.
type QuotaHistoryQuery struct {
	Account string `json:"account"`
	Since   int64  `json:"since,omitempty"`
	Until   int64  `json:"until,omitempty"`
}

// AccountModel is one model of an account as accounts.models shows it: the model as its provider
// lists it, the names core serves it under, and whether the account's settings leave it out.
type AccountModel struct {
	Model
	Names    []string `json:"names"`
	Excluded bool     `json:"excluded,omitempty"`
}

type AccountModels struct {
	Models []AccountModel `json:"models"`
}

type QuotaReadings struct {
	Readings []QuotaReading `json:"readings"`
}

type UsageQuery struct {
	Since    string `json:"since,omitempty"`
	Until    string `json:"until,omitempty"`
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	Account  string `json:"account,omitempty"`
	KeyID    string `json:"key_id,omitempty"`
	Failed   *bool  `json:"failed,omitempty"`
	After    uint64 `json:"after,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

// UsageRecord is one request's usage record, as request.finished and usage.query carry it.
type UsageRecord struct {
	ServiceTier   string        `json:"service_tier,omitempty"`
	CostReason    string        `json:"cost_reason,omitempty"`
	PaidExtra     bool          `json:"paid_extra,omitempty"`
	Seq           uint64        `json:"seq"`
	ID            string        `json:"id,omitempty"`
	Timestamp     time.Time     `json:"timestamp"`
	Endpoint      string        `json:"endpoint"`
	Stream        bool          `json:"stream"`
	Model         string        `json:"model"`
	UpstreamModel string        `json:"upstream_model,omitempty"`
	ServedModel   string        `json:"served_model,omitempty"`
	Provider      string        `json:"provider,omitempty"`
	Account       string        `json:"account,omitempty"`
	ChainStep     int           `json:"chain_step,omitempty"`
	ChainModel    string        `json:"chain_model,omitempty"`
	ReplyNote     string        `json:"reply_note,omitempty"`
	Why           string        `json:"why,omitempty"`
	PinnedAccount string        `json:"pinned_account,omitempty"`
	Attempts      int           `json:"attempts,omitempty"`
	Tried         []llm.Tried   `json:"tried,omitempty"`
	LeftOut       []llm.LeftOut `json:"left_out,omitempty"`
	KeyID         string        `json:"key_id,omitempty"`
	Label         string        `json:"label,omitempty"`
	Package       string        `json:"package,omitempty"`
	Device        string        `json:"device,omitempty"`
	ClientIP      string        `json:"client_ip,omitempty"`
	Failed        bool          `json:"failed"`
	Status        int           `json:"status,omitempty"`
	ErrorCode     string        `json:"error_code,omitempty"`
	RetryAt       *time.Time    `json:"retry_at,omitempty"`
	LatencyMS     int64         `json:"latency_ms"`
	TTFTMS        *int64        `json:"ttft_ms,omitempty"`
	AccountKind   string        `json:"account_kind,omitempty"`
	Tokens        UsageTokens   `json:"tokens"`
	CostUSD       *float64      `json:"cost_usd,omitempty"`
	CostMissing   string        `json:"cost_missing,omitempty"`
	CostSource    string        `json:"cost_source,omitempty"`
	CostEstimated bool          `json:"cost_estimated,omitempty"`
	Price         *UsagePrice   `json:"price,omitempty"`
}

type UsagePrice struct {
	Model        string   `json:"model"`
	Source       string   `json:"source"`
	Input        float64  `json:"input"`
	Output       float64  `json:"output"`
	CacheRead    *float64 `json:"cache_read,omitempty"`
	CacheWrite   *float64 `json:"cache_write,omitempty"`
	CacheWrite1h *float64 `json:"cache_write_1h,omitempty"`
	Reasoning    *float64 `json:"reasoning,omitempty"`
	Above        int64    `json:"above_tokens,omitempty"`
	Multiplier   float64  `json:"multiplier,omitempty"`
	ToolsUSD     float64  `json:"tools_usd,omitempty"`
	MediaUSD     float64  `json:"media_usd,omitempty"`
}

type UsageTokens struct {
	Input        *int64 `json:"input_tokens,omitempty"`
	Output       *int64 `json:"output_tokens,omitempty"`
	Reasoning    *int64 `json:"reasoning_tokens,omitempty"`
	Cached       *int64 `json:"cached_tokens,omitempty"`
	CacheWrite   *int64 `json:"cache_creation_tokens,omitempty"`
	CacheWrite1h *int64 `json:"cache_creation_1h_tokens,omitempty"`
	Total        *int64 `json:"total_tokens,omitempty"`
}

type UsagePage struct {
	Events []UsageRecord `json:"events"`
	Next   uint64        `json:"next"`
	More   bool          `json:"more"`
}

// Notification tones.
const (
	ToneInfo = "info"
	ToneGood = "good"
	ToneWarn = "warn"
	ToneBad  = "bad"
)

type Notify struct {
	Title   string `json:"title"`
	Body    string `json:"body,omitempty"`
	Tone    string `json:"tone,omitempty"`
	Account string `json:"account,omitempty"`
}

type Notified struct {
	ID string `json:"id"`
}

type GenerateCall struct {
	Request llm.Request `json:"request"`
	Account string      `json:"account,omitempty"`
}

type Generated struct {
	Account  string     `json:"account"`
	Provider string     `json:"provider"`
	Model    string     `json:"model"`
	Text     string     `json:"text"`
	Finish   string     `json:"finish,omitempty"`
	Usage    *llm.Usage `json:"usage,omitempty"`
}

type RoutingReset struct {
	Cleared int `json:"cleared"`
}

type Emit struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data,omitempty"`
}
