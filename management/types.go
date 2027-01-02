package management

import (
	"encoding/json"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/hooks"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/logfile"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/routers"
	"github.com/stdotwork/pluxy/internal/rules"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/payload"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const Prefix = "/v0/management"

const APIVersion = 2

const OldestAPIVersion = 2

const (
	APIHeader      = "X-Pluxy-Management-API"
	VersionHeader  = "X-Pluxy-Version"
	SafeModeHeader = "X-Pluxy-Safe-Mode"
)

type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Login   string `json:"login,omitempty"`
}

type Revision struct {
	Revision uint64    `json:"revision"`
	Hash     string    `json:"hash,omitempty"`
	At       time.Time `json:"at"`
	Error    string    `json:"error,omitempty"`
}

type ExtensionStatus struct {
	host.Status
	Current     bool  `json:"current"`
	MemoryBytes int64 `json:"memory_bytes,omitempty"`
}

type Status struct {
	SafeMode           bool                    `json:"safe_mode"`
	FirstRun           bool                    `json:"first_run"`
	Desired            Revision                `json:"desired"`
	Active             Revision                `json:"active"`
	Notices            []string                `json:"notices,omitempty"`
	Trouble            []string                `json:"trouble,omitempty"`
	Extensions         []ExtensionStatus       `json:"extensions"`
	Rules              []rules.SetStatus       `json:"rules,omitempty"`
	Hooks              []hooks.PackageStatus   `json:"hooks,omitempty"`
	Routers            []routers.PackageStatus `json:"routers,omitempty"`
	Strategy           *StrategyStatus         `json:"strategy,omitempty"`
	StartsWithComputer *bool                   `json:"starts_with_computer,omitempty"`
	ServiceCommand     string                  `json:"service_command,omitempty"`
	CanStartWith       bool                    `json:"can_start_with_computer,omitempty"`
	Version            string                  `json:"version"`
	Commit             string                  `json:"commit"`
	Built              string                  `json:"built"`
	ManagementAPI      int                     `json:"management_api"`
	CoreID             string                  `json:"core_id"`
	StartedAt          time.Time               `json:"started_at,omitzero"`
	MemoryBytes        int64                   `json:"memory_bytes,omitempty"`
	Listen             string                  `json:"listen,omitempty"`
	ListenAfterRestart string                  `json:"listen_after_restart,omitempty"`
	CanRestart         bool                    `json:"can_restart,omitempty"`
	LinkRequests       []LinkRequest           `json:"link_requests,omitempty"`
}

type StrategyStatus struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Default   string `json:"default"`
}

type Strategy struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Package  string `json:"package,omitempty"`
	BuiltIn  bool   `json:"built_in,omitempty"`
	Selected bool   `json:"selected,omitempty"`
}

type StrategiesReply struct {
	Strategies []Strategy `json:"strategies"`
	Selected   string     `json:"selected"`
	InUse      string     `json:"in_use"`
}

type InstallRequest struct {
	ID              string           `json:"id,omitempty"`
	Version         string           `json:"version,omitempty"`
	Registry        string           `json:"registry,omitempty"`
	Source          *packages.Source `json:"source,omitempty"`
	Enable          bool             `json:"enable,omitempty"`
	Replace         bool             `json:"replace,omitempty"`
	AllowUnverified bool             `json:"allow_unverified,omitempty"`
	ExpectSHA256    string           `json:"expect_sha256,omitempty"`
	Trial           bool             `json:"trial,omitempty"`
}

type Gate = packages.Gate

type GateReply struct {
	Error map[string]string `json:"error"`
	Gate  Gate              `json:"gate"`
}

type TrustedKey struct {
	Name     string `json:"name"`
	Key      string `json:"key"`
	KeyID    string `json:"key_id"`
	Official bool   `json:"official"`
}

type TrustedKeysReply struct {
	Keys []TrustedKey `json:"keys"`
}

type TrustedKeyReply struct {
	Key TrustedKey `json:"key"`
}

type Package struct {
	packages.Installed
	Title         string         `json:"title,omitempty"`
	Summary       string         `json:"summary,omitempty"`
	Kinds         []string       `json:"kinds"`
	Contributions map[string]int `json:"contributions"`
	Permissions   []string       `json:"permissions"`
	Settings      bool           `json:"settings,omitempty"`
	ReadsPrompt   bool           `json:"reads_prompt,omitempty"`
	State         string         `json:"state"`
	Error         string         `json:"error,omitempty"`
	Update        string         `json:"update,omitempty"`
	Home          string         `json:"home,omitempty"`
}

type PackageUpdate struct {
	ID        string `json:"id"`
	Installed string `json:"installed"`
	Version   string `json:"version"`
	Tier      string `json:"tier"`
	Signer    string `json:"signer,omitempty"`
}

type UpdatesReply struct {
	CheckedAt *time.Time      `json:"checked_at"`
	Updates   []PackageUpdate `json:"updates"`
	Errors    []string        `json:"errors"`
}

type UpdateRequest struct {
	AllowUnverified bool   `json:"allow_unverified,omitempty"`
	ExpectSHA256    string `json:"expect_sha256,omitempty"`
}

type PinRequest struct {
	Version         string `json:"version,omitempty"`
	AllowUnverified bool   `json:"allow_unverified,omitempty"`
	ExpectSHA256    string `json:"expect_sha256,omitempty"`
}

type PackagesReply struct {
	Packages []Package `json:"packages"`
}

type PackageReply struct {
	Package Package `json:"package"`
	Notice  string  `json:"notice,omitempty"`
}

type Registry struct {
	packages.Registry
	Signer   string            `json:"signer,omitempty"`
	Official bool              `json:"official,omitempty"`
	KeyID    string            `json:"key_id,omitempty"`
	Bundled  bool              `json:"bundled,omitempty"`
	Packages []RegistryPackage `json:"packages,omitempty"`
	Error    string            `json:"error,omitempty"`
}

type RegistryPackage struct {
	ID          string            `json:"id"`
	Title       string            `json:"title,omitempty"`
	Summary     string            `json:"summary,omitempty"`
	Kind        string            `json:"kind,omitempty"`
	Kinds       []string          `json:"kinds,omitempty"`
	Tier        string            `json:"tier"`
	Signer      string            `json:"signer,omitempty"`
	Suggest     []string          `json:"suggest"`
	Slots       []string          `json:"slots"`
	Permissions []string          `json:"permissions"`
	ReadsPrompt bool              `json:"reads_prompt,omitempty"`
	Categories  []string          `json:"categories"`
	Releases    []RegistryRelease `json:"releases"`
}

type RegistryRelease struct {
	Version      string   `json:"version"`
	Protocol     []int    `json:"protocol"`
	Platforms    []string `json:"platforms"`
	RequiresCore string   `json:"requires_core,omitempty"`
	Revoked      string   `json:"revoked,omitempty"`
	RunsHere     bool     `json:"runs_here"`
	WhyNot       string   `json:"why_not,omitempty"`
}

type RegistriesReply struct {
	Registries []Registry `json:"registries"`
}

type Health = route.Health

type Failures = route.Failures

const (
	ActionSignIn        = route.ActionSignIn
	ActionNewKey        = route.ActionNewKey
	ActionEditConfig    = route.ActionEditConfig
	ActionCheckProvider = route.ActionCheckProvider
	ActionWait          = route.ActionWait
	ActionTurnOn        = route.ActionTurnOn
	ActionCheckHome     = route.ActionCheckHome
	ActionAllowPaid     = route.ActionAllowPaid

	ActionInstallExtension = route.ActionInstallExtension
	ActionEnableExtension  = route.ActionEnableExtension
	ActionCheckExtension   = route.ActionCheckExtension
)

const (
	HealthOK             = route.HealthOK
	HealthCooling        = route.HealthCooling
	HealthExhausted      = route.HealthExhausted
	HealthNeedsLogin     = route.HealthNeedsLogin
	HealthWaitingForHome = route.HealthWaitingForHome
	HealthBanned         = route.HealthBanned
	HealthDisabled       = route.HealthDisabled
	HealthBroken         = route.HealthBroken
	HealthNoProvider     = route.HealthNoProvider

	SourceProvider   = route.SourceProvider
	SourceBackoff    = route.SourceBackoff
	SourceUnverified = route.SourceUnverified
)

type Account struct {
	ID             string         `json:"id"`
	HomeID         string         `json:"-"`
	PublicID       string         `json:"public_id"`
	Source         string         `json:"source"`
	Extension      string         `json:"extension,omitempty"`
	Kind           string         `json:"kind,omitempty"`
	State          string         `json:"state"`
	Disabled       bool           `json:"disabled,omitempty"`
	DisabledUntil  *time.Time     `json:"disabled_until,omitempty"`
	Reason         string         `json:"reason,omitempty"`
	Name           string         `json:"name"`
	Label          string         `json:"label,omitempty"`
	Tags           []string       `json:"tags,omitempty"`
	Version        uint64         `json:"version,omitempty"`
	SignIn         string         `json:"sign_in,omitempty"`
	ExpiresAt      int64          `json:"expires_at,omitempty"`
	ServesUntil    *time.Time     `json:"serves_until,omitempty"`
	Moving         *AccountMoving `json:"moving,omitempty"`
	OnlyHere       *bool          `json:"only_here,omitempty"`
	NotMoved       string         `json:"not_moved,omitempty"`
	Refreshable    bool           `json:"refreshable"`
	RenewalError   *llm.Error     `json:"renewal_error,omitempty"`
	CreatedAt      *time.Time     `json:"created_at,omitempty"`
	UpdatedAt      *time.Time     `json:"updated_at,omitempty"`
	Priority       int            `json:"priority,omitempty"`
	Weight         *int           `json:"weight,omitempty"`
	QuotaOnly      bool           `json:"quota_only,omitempty"`
	SpendPaidUsage bool           `json:"spend_paid_usage,omitempty"`
	OnlyFor        []string       `json:"only_for,omitempty"`
	NotFor         []string       `json:"not_for,omitempty"`
	// GoneKeys are the names in not_for that are no tool and no client key of this pluxy.
	GoneKeys        []string           `json:"gone_keys,omitempty"`
	DisableCooling  *bool              `json:"disable_cooling,omitempty"`
	MaxConcurrency  int                `json:"max_concurrency,omitempty"`
	RequestRetry    *int               `json:"request_retry,omitempty"`
	Prefix          string             `json:"prefix,omitempty"`
	Models          []route.ModelEntry `json:"models,omitempty"`
	ExcludedModels  []string           `json:"excluded_models,omitempty"`
	ModelAlias      []route.ModelAlias `json:"model_alias,omitempty"`
	Endpoint        string             `json:"endpoint,omitempty"`
	ProxyURL        string             `json:"proxy_url,omitempty"`
	Headers         map[string]string  `json:"headers,omitempty"`
	Timeouts        *protocol.Timeouts `json:"timeouts,omitempty"`
	Settings        json.RawMessage    `json:"settings,omitempty"`
	SettingsInexact bool               `json:"settings_inexact,omitempty"`
	EditInFile      string             `json:"edit_in_file,omitempty"`

	SettingsRevision string `json:"settings_revision,omitempty"`
	PauseRevision    string `json:"pause_revision,omitempty"`
	SettingsIdentity string `json:"settings_identity,omitempty"`

	Health Health `json:"health"`

	CooldownUntil  *time.Time       `json:"cooldown_until,omitempty"`
	Cooldowns      []route.Cooldown `json:"cooldowns,omitempty"`
	LastError      *llm.Error       `json:"last_error,omitempty"`
	LastErrorAt    *time.Time       `json:"last_error_at,omitempty"`
	ActiveRequests int              `json:"active_requests,omitempty"`

	Check *AccountCheck `json:"check,omitempty"`

	Quota *QuotaReply `json:"quota,omitempty"`
	// NoQuota is why the account has no quota reading to give, when its provider said so on a
	// recent read: an account with it set is not worth asking GET /accounts/{id}/quota for.
	NoQuota string `json:"no_quota,omitempty"`
}

type AccountMoving struct {
	Home  string    `json:"home"`
	Since time.Time `json:"since"`
}

const (
	CheckRunning    = "checking"
	CheckOK         = "ok"
	CheckFailed     = "failed"
	CheckNotChecked = "not_checked"
)

type AccountCheck struct {
	State  string     `json:"state"`
	Detail string     `json:"detail,omitempty"`
	Error  *llm.Error `json:"error,omitempty"`
	At     *time.Time `json:"at,omitempty"`
}

type RouteEntry struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

type IndexReply struct {
	ManagementAPI int          `json:"management_api"`
	Routes        []RouteEntry `json:"routes"`
}

type PanelCodeReply struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

type PanelSignInRequest struct {
	Code string `json:"code"`
}

type PanelSignInReply struct {
	Key string `json:"key"`
}

type AccountsReply struct {
	Accounts []Account `json:"accounts"`
}

type AccountReply struct {
	Account Account `json:"account"`
}

type AccountPatch struct {
	PauseRevision string `json:"pause_revision,omitempty"`
	AddTag        string `json:"add_tag,omitempty"`
	RemoveTag     string `json:"remove_tag,omitempty"`
	Disabled      *bool  `json:"disabled,omitempty"`
	// DisabledUntil goes with Disabled set to true: core turns the account on again at that time.
	DisabledUntil *time.Time `json:"disabled_until,omitempty"`
	OnlyHere      *bool      `json:"only_here,omitempty"`
	// OnlyIf makes a change of OnlyHere apply only while it holds; a core that does not know it
	// refuses the whole patch.
	OnlyIf *AccountCondition `json:"only_if,omitempty"`
}

// AccountCondition names the sign-in an account must hold still, as Account.SignIn gave it, and,
// when set, the core ID of the home this core must be linked to.
type AccountCondition struct {
	SignIn string `json:"sign_in"`
	Home   string `json:"home,omitempty"`
}

type LoginMethods struct {
	Extension string                 `json:"extension"`
	Methods   []protocol.LoginMethod `json:"methods"`
}

type LoginMethodsReply struct {
	Extensions []LoginMethods `json:"extensions"`
}

type Login = cred.LoginView

const (
	LoginPending   = cred.LoginPending
	LoginDone      = cred.LoginDone
	LoginFailed    = cred.LoginFailed
	LoginCancelled = cred.LoginCancelled
)

type LoginReply struct {
	Login Login `json:"login"`
}

type AddAccountRequest struct {
	ID            string            `json:"id,omitempty"`
	Extension     string            `json:"extension,omitempty"`
	Method        string            `json:"method"`
	Label         string            `json:"label,omitempty"`
	Input         map[string]string `json:"input,omitempty"`
	QuotaOnly     bool              `json:"quota_only,omitempty"`
	ProxyURL      string            `json:"proxy_url,omitempty"`
	LoginProxyURL string            `json:"login_proxy_url,omitempty"`
	OnlyHere      bool              `json:"only_here,omitempty"`
}

type LoginAgainRequest struct {
	Method        string            `json:"method"`
	Input         map[string]string `json:"input,omitempty"`
	LoginProxyURL string            `json:"login_proxy_url,omitempty"`
}

type LoginInputRequest struct {
	Input map[string]string `json:"input"`
}

type AuthImportRequest struct {
	Name     string `json:"name"`
	Content  string `json:"content"`
	OnlyHere bool   `json:"only_here,omitempty"`
}

type AuthImported struct {
	ID        string   `json:"id"`
	Extension string   `json:"extension"`
	Ignored   []string `json:"ignored,omitempty"`
}

type AuthImportReply struct {
	Imported []AuthImported `json:"imported"`
	Skipped  []string       `json:"skipped,omitempty"`
}

type VertexImportReply struct {
	Status    string `json:"status"`
	Account   string `json:"account"`
	ProjectID string `json:"project_id"`
	Email     string `json:"email,omitempty"`
	Location  string `json:"location"`
}

type RouteReply = route.Plan

type SessionPin struct {
	Session string    `json:"session"`
	ID      string    `json:"id"`
	Name    string    `json:"name,omitempty"`
	Account string    `json:"account"`
	Expires time.Time `json:"expires"`
}

type SessionPinsReply struct {
	Pins []SessionPin `json:"pins"`
}

type SessionPinRequest struct {
	Account string `json:"account"`
}

type ChainStep = route.Step

type Chain struct {
	Name  string      `json:"name"`
	Steps []ChainStep `json:"steps"`
}

type ChainsReply struct {
	Chains []Chain `json:"chains"`
	Home   string  `json:"home,omitempty"`
}

type ChainRequest struct {
	Steps []ChainStep `json:"steps"`
}

type CooldownResetReply struct {
	Account Account `json:"account"`
	Cleared int     `json:"cleared"`
}

type TestRequest struct {
	Model string `json:"model"`
}

type TestResult struct {
	QuotaCheck   bool                  `json:"quota_check,omitempty"`
	Limits       []protocol.QuotaLimit `json:"limits,omitempty"`
	OK           bool                  `json:"ok"`
	Model        string                `json:"model"`
	Served       string                `json:"served_model,omitempty"`
	LatencyMS    int64                 `json:"latency_ms"`
	Reply        string                `json:"reply,omitempty"`
	FinishReason string                `json:"finish_reason,omitempty"`
	Usage        *llm.Usage            `json:"usage,omitempty"`
	Error        *llm.Error            `json:"error,omitempty"`
}

type TestReply struct {
	Result TestResult `json:"result"`
}

type QuotaReply struct {
	FreshForMS         int64            `json:"fresh_for_ms,omitempty"`
	EstimatedDepletion map[string]int64 `json:"estimated_depletion,omitempty"`
	FetchedAt          time.Time        `json:"fetched_at"`
	Source             string           `json:"source,omitempty"`
	Quota              *protocol.Quota  `json:"quota"`
}

type UseResetRequest struct {
	Reset     string `json:"reset"`
	RequestID string `json:"request_id,omitempty"`
}

type UseResetReply struct {
	Outcome   string      `json:"outcome"`
	Message   string      `json:"message,omitempty"`
	RequestID string      `json:"request_id"`
	Quota     *QuotaReply `json:"quota"`
}

type QuotaHistoryReply struct {
	Account  string       `json:"account"`
	Readings []QuotaReply `json:"readings"`
}

type AccountModel struct {
	Price        *usage.AppliedPrice `json:"price,omitempty"`
	PriceMissing string              `json:"price_missing,omitempty"`
	PriceTiers   []usage.Tier        `json:"price_tiers,omitempty"`
	protocol.Model
	Names    []string `json:"names"`
	Excluded bool     `json:"excluded,omitempty"`
}

type AccountModelsReply struct {
	Models []AccountModel `json:"models"`
	From   string         `json:"from,omitempty"`
}

type ModelsReply struct {
	Models []route.ServedModel `json:"models"`
}

type RefreshModelsRequest struct {
	Account string `json:"account,omitempty"`
}

type RefreshAccountResult = route.RefreshResult

type RefreshModelsReply struct {
	Models   []route.ServedModel    `json:"models"`
	Accounts []RefreshAccountResult `json:"accounts"`
}

type ClientKey struct {
	AllowPause bool   `json:"allow_pause,omitempty"`
	ID         string `json:"id"`
	Masked     string `json:"masked"`
	Label      string `json:"label,omitempty"`
	Source     string `json:"source,omitempty"`

	Tools    []string   `json:"tools,omitempty"`
	EndsAt   *time.Time `json:"ends_at,omitempty"`
	EndedAt  *time.Time `json:"ended_at,omitempty"`
	Ended    bool       `json:"ended,omitempty"`
	Accounts *[]string  `json:"accounts,omitempty"`
}

const KeySourceHome = "home"

type ClientKeysReply struct {
	Keys []ClientKey `json:"keys"`
}

type NewClientKeyReply struct {
	Key   ClientKey `json:"key"`
	Value string    `json:"value"`
}

type Config struct {
	Format  string `json:"format"`
	Hash    string `json:"hash"`
	Content string `json:"content"`
}

type ConfigHistoryEntry struct {
	ID       uint64    `json:"id"`
	Kind     string    `json:"kind"`
	Account  string    `json:"account,omitempty"`
	At       time.Time `json:"at"`
	By       string    `json:"by"`
	Why      string    `json:"why"`
	Hash     string    `json:"hash"`
	Sections []string  `json:"sections,omitempty"`
	Current  bool      `json:"current"`
}

const (
	HistoryConfig     = "config"
	HistoryAccount    = "account"
	HistoryAppearance = "appearance"
)

type ConfigHistory struct {
	Entries []ConfigHistoryEntry `json:"entries"`
}

type ConfigHistoryVersion struct {
	ConfigHistoryEntry
	Format  string `json:"format"`
	Content string `json:"content"`
	Now     string `json:"now"`
	NowHash string `json:"now_hash,omitempty"`
	Gone    bool   `json:"gone,omitempty"`
}

type ConfigRestored struct {
	Restored uint64   `json:"restored"`
	Kind     string   `json:"kind"`
	Account  string   `json:"account,omitempty"`
	Changed  bool     `json:"changed"`
	Notes    []string `json:"notes,omitempty"`
}

type Settings struct {
	Routing               RoutingSettings           `json:"routing"`
	Logs                  LogSettings               `json:"logs"`
	Usage                 UsageSettings             `json:"usage"`
	Models                ModelsSettings            `json:"models"`
	Packages              PackagesSettings          `json:"packages"`
	Update                UpdateSettings            `json:"update"`
	DropPolicy            string                    `json:"drop_policy"`
	TokenCountEstimate    bool                      `json:"token_count_estimate"`
	ProxyURL              string                    `json:"proxy_url"`
	TrustedProxies        []string                  `json:"trusted_proxies"`
	CORS                  CORSSettings              `json:"cors"`
	Tools                 ToolsSettings             `json:"tools"`
	Extensions            map[string]ModelNameRules `json:"extensions"`
	Payload               *payload.Rules            `json:"payload,omitempty"`
	ManagementAllowRemote bool                      `json:"management_allow_remote"`
	Listen                string                    `json:"listen"`
	ListenAfterRestart    string                    `json:"listen_after_restart,omitempty"`
	TLS                   TLSSettings               `json:"tls"`
	TLSAfterRestart       *TLSSettings              `json:"tls_after_restart,omitempty"`
	FromThisComputer      bool                      `json:"from_this_computer"`
	CanRestart            bool                      `json:"can_restart,omitempty"`
	StaleClients          []StaleClient             `json:"stale_clients,omitempty"`
}

type StaleClient struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Config           string `json:"config,omitempty"`
	CanConnect       bool   `json:"can_connect,omitempty"`
	ConnectedByPluxy bool   `json:"connected_by_pluxy,omitempty"`
	QuotaSource      bool   `json:"quota_source,omitempty"`
}

type TLSSettings struct {
	Enable bool   `json:"enable"`
	Cert   string `json:"cert"`
	Key    string `json:"key"`
}

type ModelsSettings struct {
	CatalogueRefresh bool                   `json:"catalogue_refresh"`
	Prices           map[string]usage.Rates `json:"prices"`
}

type UpdateSettings struct {
	Check bool `json:"check"`
}

type PackagesSettings struct {
	UpdateCheck bool `json:"update_check"`
	AutoUpdate  bool `json:"auto_update"`
}

type ToolsSettings struct {
	Env map[string]string `json:"env"`
}

type CORSSettings struct {
	AllowedOrigins []string `json:"allowed_origins"`
}

type ModelNameRules struct {
	ModelAlias     []route.ModelAlias `json:"model_alias,omitempty"`
	ExcludedModels []string           `json:"excluded_models,omitempty"`
}

type LogSettings struct {
	ToFile            bool `json:"to_file"`
	MaxTotalSizeMB    int  `json:"max_total_size_mb"`
	RequestLog        bool `json:"request_log"`
	ErrorLogsMaxFiles int  `json:"error_logs_max_files"`
}

type UsageSettings struct {
	Enabled   bool  `json:"enabled"`
	MaxEvents int   `json:"max_events"`
	MaxAgeMS  int64 `json:"max_age_ms"`
	KeepDays  int   `json:"keep_days"`
}

type RoutingSettings struct {
	Strategy                 string                  `json:"strategy"`
	SessionAffinity          SessionAffinitySettings `json:"session_affinity"`
	ForceModelPrefix         bool                    `json:"force_model_prefix"`
	MaxAttempts              int                     `json:"max_attempts"`
	MaxAccounts              int                     `json:"max_accounts"`
	MaxWaitMS                int64                   `json:"max_wait_ms"`
	RequestRetry             *int                    `json:"request_retry"`
	DisableCooling           bool                    `json:"disable_cooling"`
	TransientErrorCooldownMS int64                   `json:"transient_error_cooldown_ms"`
	QuotaResponseMode        string                  `json:"quota_response_mode"`
	Timeouts                 *protocol.Timeouts      `json:"timeouts,omitempty"`
	NonstreamKeepaliveMS     int64                   `json:"nonstream_keepalive_ms"`
	PauseProviderAfter       int                     `json:"pause_provider_after"`
	MaxProviderAttempts      int                     `json:"max_provider_attempts"`
	QuotaRefreshMS           int64                   `json:"quota_refresh_ms"`
	Explain                  bool                    `json:"explain"`
}

type SessionAffinitySettings struct {
	Enabled bool  `json:"enabled"`
	TTLMS   int64 `json:"ttl_ms"`
}

type Setting struct {
	Name    string          `json:"name"`
	Type    string          `json:"type"`
	Unit    string          `json:"unit,omitempty"`
	Values  []string        `json:"values,omitempty"`
	Min     *int64          `json:"min,omitempty"`
	Max     *int64          `json:"max,omitempty"`
	Default json.RawMessage `json:"default"`
	Restart bool            `json:"restart,omitempty"`
	About   string          `json:"about"`
	YAML    string          `json:"yaml,omitempty"`
	Home    string          `json:"home,omitempty"`
}

type SettingsSchema struct {
	Settings []Setting `json:"settings"`
}

type LogLines = logfile.Lines

type ErrorLogFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

type ErrorLogsReply struct {
	Files []ErrorLogFile `json:"files"`
}

type LogsCleared struct {
	Removed int `json:"removed"`
}

type UsageReply struct {
	Enabled bool `json:"enabled"`
	usage.Summary
	KeptSince *time.Time `json:"kept_since,omitempty"`
}

type UsageImport struct {
	Events []usage.Event `json:"events"`
}

type UsageImported = usage.ImportResult

type UsageEventsReply struct {
	Trace   string `json:"trace,omitempty"`
	Enabled bool   `json:"enabled"`
	usage.Page
}

const (
	ClientStateNotConfigured = "not-configured"
	ClientStateConfigured    = "configured"
	ClientStateNeedsUpdate   = "needs-update"
	ClientStateRefused       = "refused"
	ClientStateUnchecked     = "unchecked"
)

const (
	SetupApplyDone  = "done"
	SetupApplyError = "error"

	SetupApplyUnverified = "unverified"
)

var SetupSteps = []string{"switch", "install", "accounts", "tools"}

type Setup struct {
	FirstRun   bool        `json:"first_run"`
	Scanning   bool        `json:"scanning"`
	ScannedAt  *time.Time  `json:"scanned_at,omitempty"`
	Found      SetupFound  `json:"found"`
	Picks      []SetupPick `json:"picks"`
	Pools      []SetupPool `json:"pools"`
	Registries int         `json:"registries"`

	UpdateCheck      bool `json:"update_check"`
	UpdateCheckAsked bool `json:"update_check_asked"`

	Skipped []string `json:"skipped"`
}

type SetupFound struct {
	Clients []SetupClient `json:"clients"`
	SignIns []SetupSignIn `json:"sign_ins"`
	Imports []SetupImport `json:"imports"`
	Core    SetupCore     `json:"core"`
}

type SetupClient struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Installed        bool   `json:"installed"`
	Version          string `json:"version,omitempty"`
	Config           string `json:"config"`
	State            string `json:"state"`
	CanConnect       bool   `json:"can_connect,omitempty"`
	ConnectedByPluxy bool   `json:"connected_by_pluxy,omitempty"`
	SettingsLeft     bool   `json:"settings_left,omitempty"`
	KeyID            string `json:"key_id,omitempty"`
	Model            string `json:"model,omitempty"`
	AgentTools       string `json:"agent_tools,omitempty"`

	Update *ClientUpdate `json:"update,omitempty"`
}

const (
	ClientUpdateOffered = "offered"
	ClientUpdateApplied = "applied"
)

type ClientUpdate struct {
	State   string               `json:"state"`
	Plan    string               `json:"plan,omitempty"`
	At      *time.Time           `json:"at,omitempty"`
	Summary []ClientUpdateLine   `json:"summary,omitempty"`
	Changes []ClientUpdateChange `json:"changes"`
	More    int                  `json:"more,omitempty"`
	Seen    bool                 `json:"seen,omitempty"`
}

type ClientUpdateLine struct {
	Text   string `json:"text"`
	Edited bool   `json:"edited,omitempty"`
}

type ClientUpdateReply struct {
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Update *ClientUpdate `json:"update"`
}

type ClientUpdateChange struct {
	File    string `json:"file"`
	Setting string `json:"setting"`
	Change  string `json:"change"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Edited  bool   `json:"edited,omitempty"`
}

const (
	ClientSettingAdded   = "added"
	ClientSettingChanged = "changed"
	ClientSettingRemoved = "removed"
)

const (
	AgentToolsOn          = "on"
	AgentToolsOff         = "off"
	AgentToolsUnsupported = "unsupported"
)

type ClientConnection struct {
	Client            SetupClient            `json:"client"`
	Files             []ClientConnectionFile `json:"files"`
	Key               *ClientKey             `json:"key,omitempty"`
	KeyMade           bool                   `json:"key_made,omitempty"`
	KeyRemoved        bool                   `json:"key_removed,omitempty"`
	Model             string                 `json:"model,omitempty"`
	Replaced          []ClientModelChange    `json:"replaced,omitempty"`
	AgentToolsProblem string                 `json:"agent_tools_problem,omitempty"`
}

type ClaudeCodeModels struct {
	Models        map[string]string   `json:"models"`
	StartupModel  string              `json:"startup_model"`
	SubagentModel string              `json:"subagent_model"`
	Replaced      []ClientModelChange `json:"replaced,omitempty"`
	Preselected   string              `json:"preselected,omitempty"`

	MaxContextTokens int `json:"max_context_tokens"`
}

type CodexModels struct {
	Models []map[string]any `json:"models"`
}

type ClientModelChange struct {
	What string `json:"what"`
	From string `json:"from"`
	To   string `json:"to"`
}

type QuotaSource struct {
	URL   string            `json:"url"`
	Tools []QuotaSourceTool `json:"tools"`
}

type QuotaSourceTool struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Installed  bool       `json:"installed"`
	Connected  bool       `json:"connected"`
	Settings   string     `json:"settings,omitempty"`
	Key        *ClientKey `json:"key,omitempty"`
	Problem    string     `json:"problem,omitempty"`
	AgentTools string     `json:"agent_tools"`
}

type QuotaSourceConnection struct {
	Tool              QuotaSourceTool `json:"tool"`
	Change            string          `json:"change"`
	KeyMade           bool            `json:"key_made,omitempty"`
	KeyRemoved        bool            `json:"key_removed,omitempty"`
	AgentToolsRemoved bool            `json:"agent_tools_removed,omitempty"`
	AgentToolsProblem string          `json:"agent_tools_problem,omitempty"`
}

const (
	ClientFileCreated   = "created"
	ClientFileChanged   = "changed"
	ClientFileUnchanged = "unchanged"
	ClientFileRestored  = "restored"
	ClientFileRemoved   = "removed"
	ClientFileMerged    = "merged"
)

type ClientConnectionFile struct {
	Path   string `json:"path"`
	Change string `json:"change"`
}

type SetupSignIn struct {
	Provider string `json:"provider"`
	From     string `json:"from"`
	Label    string `json:"label"`
	Movable  bool   `json:"movable,omitempty"`
}

type UseSignInRequest struct {
	OnlyHere bool `json:"only_here,omitempty"`
}

type SignInMoved struct {
	Account   string            `json:"account"`
	Connected *ClientConnection `json:"connected,omitempty"`
	Problem   string            `json:"problem,omitempty"`
	Note      string            `json:"note,omitempty"`
}

type SetupImport struct {
	Kind       string           `json:"kind"`
	Config     string           `json:"config"`
	AuthDir    string           `json:"auth_dir"`
	Accounts   int              `json:"accounts"`
	Address    string           `json:"address,omitempty"`
	Running    *SetupRunning    `json:"running,omitempty"`
	LastImport *SetupLastImport `json:"last_import,omitempty"`
	Switched   *SetupSwitched   `json:"switched,omitempty"`
}

type SetupRunning struct {
	PID    int    `json:"pid"`
	Unit   string `json:"unit,omitempty"`
	System bool   `json:"system,omitempty"`
	App    string `json:"app,omitempty"`
}

type SetupSwitched struct {
	At      time.Time `json:"at"`
	Address string    `json:"address"`
	Before  string    `json:"before"`
}

type SwitchRequest struct {
	Config  string `json:"config"`
	AuthDir string `json:"auth_dir,omitempty"`
	DryRun  bool   `json:"dry_run,omitempty"`
}

type SwitchBackRequest struct {
	DryRun bool `json:"dry_run,omitempty"`
}

type SwitchReport struct {
	DryRun  bool          `json:"dry_run"`
	Done    bool          `json:"done"`
	Address string        `json:"address"`
	Import  *ImportReport `json:"import,omitempty"`
	Steps   []SwitchStep  `json:"steps"`
	Advice  []string      `json:"advice"`
}

type SwitchStep struct {
	What   string `json:"what"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

const (
	SwitchStepDone    = "done"
	SwitchStepWould   = "would"
	SwitchStepSkipped = "skipped"
	SwitchStepFailed  = "failed"
	SwitchStepUndone  = "undone"
)

type SetupLastImport struct {
	At         time.Time `json:"at"`
	Brought    int       `json:"brought"`
	Changed    int       `json:"changed"`
	NotBrought int       `json:"not_brought"`
}

type SetupCore struct {
	Listen               string `json:"listen"`
	ReachableFromNetwork bool   `json:"reachable_from_network"`
	OS                   string `json:"os"`
}

type SetupPick struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Installed bool   `json:"installed"`
	Suggested bool   `json:"suggested"`
	Because   string `json:"because,omitempty"`
	Declined  bool   `json:"declined,omitempty"`
}

type SetupPool struct {
	Provider string   `json:"provider"`
	Kind     string   `json:"kind"`
	Accounts []string `json:"accounts"`
}

type SetupApplyRequest struct {
	Picks           []string       `json:"picks"`
	AllowUnverified bool           `json:"allow_unverified,omitempty"`
	Consents        []SetupConsent `json:"consents,omitempty"`
	UpdateCheck     *bool          `json:"update_check,omitempty"`
}

// SetupConsent agrees to install one unverified pick: the release its gate
// showed, and only while the package's digest is still ExpectSHA256.
type SetupConsent struct {
	ID           string `json:"id"`
	Version      string `json:"version,omitempty"`
	ExpectSHA256 string `json:"expect_sha256"`
}

type SetupSkipRequest struct {
	Step string `json:"step"`
}

type SetupApplyResult struct {
	ID      string   `json:"id"`
	Status  string   `json:"status"`
	Package *Package `json:"package,omitempty"`
	Error   string   `json:"error,omitempty"`
	Gate    *Gate    `json:"gate,omitempty"`
}

type SetupApplyReply struct {
	Results     []SetupApplyResult `json:"results"`
	UpdateCheck *bool              `json:"update_check,omitempty"`
}

type SetupImportRequest struct {
	Config  string `json:"config"`
	AuthDir string `json:"auth_dir,omitempty"`
	DryRun  bool   `json:"dry_run,omitempty"`
}

type ImportReport struct {
	DryRun     bool         `json:"dry_run"`
	Brought    []ImportRow  `json:"brought"`
	Changed    []ImportRow  `json:"changed"`
	NotBrought []ImportRow  `json:"not_brought"`
	Needs      []ImportNeed `json:"needs"`
}

type ImportRow struct {
	What     string `json:"what"`
	Name     string `json:"name,omitempty"`
	As       string `json:"as,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Why      string `json:"why,omitempty"`
	KeepWith string `json:"keep_with,omitempty"`
}

type ImportNeed struct {
	Pick string `json:"pick"`
	Why  string `json:"why"`
}

type SetupDoneReply struct {
	FirstRun bool `json:"first_run"`
}

type StartWithComputer struct {
	On bool `json:"on"`
}

type StopReply struct {
	Stopping bool `json:"stopping"`
}

type RestartReply struct {
	Restarting bool   `json:"restarting"`
	Listen     string `json:"listen,omitempty"`
}

const (
	CoreUpdateInstalling = "installing"
	CoreUpdateRestarting = "restarting"
	CoreUpdateInstalled  = "installed"
	CoreUpdateFailed     = "failed"

	CoreUpdateActionUpdate   = "update"
	CoreUpdateActionRollback = "rollback"

	CoreRestartInPlace = "in_place"
	CoreRestartService = "service"
	CoreRestartManual  = "manual"
)

type CoreUpdate struct {
	Version    string          `json:"version"`
	Install    CoreInstall     `json:"install"`
	Check      bool            `json:"check"`
	Latest     string          `json:"latest,omitempty"`
	Newer      bool            `json:"newer"`
	CheckedAt  *time.Time      `json:"checked_at,omitempty"`
	CheckError string          `json:"check_error,omitempty"`
	Previous   string          `json:"previous,omitempty"`
	Installed  string          `json:"installed,omitempty"`
	Restart    string          `json:"restart"`
	Task       *CoreUpdateTask `json:"task,omitempty"`
	Last       *CoreUpdateDone `json:"last,omitempty"`
}

type CoreInstall struct {
	Updatable bool   `json:"updatable"`
	Kind      string `json:"kind,omitempty"`
	Dir       string `json:"dir,omitempty"`
	Program   string `json:"program,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Why       string `json:"why,omitempty"`
}

type CoreUpdateTask struct {
	Action    string    `json:"action"`
	From      string    `json:"from"`
	To        string    `json:"to,omitempty"`
	State     string    `json:"state"`
	Error     string    `json:"error,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

type CoreUpdateDone struct {
	Action string    `json:"action"`
	From   string    `json:"from"`
	To     string    `json:"to"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason,omitempty"`
}

type ClientPaste struct {
	Tool        string             `json:"tool"`
	Name        string             `json:"name"`
	BaseURL     string             `json:"base_url"`
	Key         string             `json:"key"`
	Files       []ClientPasteFile  `json:"files"`
	Note        string             `json:"note,omitempty"`
	Model       string             `json:"model,omitempty"`
	Models      []string           `json:"models"`
	ModelGroups []ClientModelGroup `json:"model_groups"`
}

type ClientModelGroup struct {
	Extension string   `json:"extension"`
	Models    []string `json:"models"`
}

type ClientPasteFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type ClientTestRequest struct {
	KeyID string `json:"key_id,omitempty"`
	Model string `json:"model,omitempty"`
}

type ClientTestResult struct {
	OK          bool   `json:"ok"`
	Tool        string `json:"tool"`
	API         string `json:"api"`
	Model       string `json:"model"`
	ServedModel string `json:"served_model,omitempty"`
	Provider    string `json:"provider,omitempty"`
	Account     string `json:"account,omitempty"`
	AccountName string `json:"account_name,omitempty"`
	RequestID   string `json:"request_id,omitempty"`
	KeyID       string `json:"key_id"`
	Key         string `json:"key"`
	Status      int    `json:"status"`
	LatencyMS   int64  `json:"latency_ms"`
	Reply       string `json:"reply,omitempty"`
	Error       string `json:"error,omitempty"`
}

type ClientTestReply struct {
	Result ClientTestResult `json:"result"`
}

type ThemeSummary struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Bytes   int    `json:"bytes"`
	Source  string `json:"source"`
	Package string `json:"package,omitempty"`
}

type ThemesReply struct {
	Current string         `json:"current"`
	Themes  []ThemeSummary `json:"themes"`
}

type ThemeSelection struct {
	ID string `json:"id"`
}

type Appearance struct {
	Theme   string            `json:"theme"`
	Mode    string            `json:"mode"`
	Plans   string            `json:"plans"`
	Density string            `json:"density"`
	Layout  map[string]string `json:"layout"`
	Saved   bool              `json:"saved"`
}

type RunningRequest struct {
	ID            string    `json:"id"`
	StartedAt     time.Time `json:"started_at"`
	Endpoint      string    `json:"endpoint"`
	Format        string    `json:"format,omitempty"`
	Stream        bool      `json:"stream"`
	Model         string    `json:"model,omitempty"`
	KeyID         string    `json:"key_id,omitempty"`
	ClientIP      string    `json:"client_ip,omitempty"`
	Account       string    `json:"account,omitempty"`
	AccountName   string    `json:"account_name,omitempty"`
	Provider      string    `json:"provider,omitempty"`
	UpstreamModel string    `json:"upstream_model,omitempty"`
	Attempts      int       `json:"attempts,omitempty"`
	// ProgressAt is when the current attempt last uploaded something or heard from the upstream, to
	// within 10 seconds. Replying is true once the upstream's reply has started.
	ProgressAt *time.Time `json:"progress_at,omitempty"`
	Replying   bool       `json:"replying,omitempty"`
	// State is what the current attempt is doing: RequestUploading, RequestWaiting or
	// RequestReplying. Upload is set while it is uploading, from an extension of protocol minor
	// version 75 or later.
	State  string         `json:"state"`
	Upload *RequestUpload `json:"upload,omitempty"`
}

const (
	RequestUploading = "uploading"
	RequestWaiting   = "waiting"
	RequestReplying  = "replying"
)

// RequestUpload counts the bytes of a request as they go to the provider, so compressed when the
// provider takes that.
type RequestUpload struct {
	Sent int64 `json:"sent"`
	Size int64 `json:"size"`
}

// UploadLink says how the computer's upload link holds up the running requests. It is there only
// while the link is full.
type UploadLink struct {
	Requests       int    `json:"requests"`
	BytesPerSecond int64  `json:"bytes_per_second"`
	Notice         string `json:"notice"`
}

type RequestsReply struct {
	Requests   []RunningRequest `json:"requests"`
	UploadLink *UploadLink      `json:"upload_link,omitempty"`
}

type RequestReply struct {
	Request RunningRequest `json:"request"`
}

type PieceError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Piece is one piece of a slot. It carries exactly one of Data (good data in Shape), Bad (why
// the data the package sent is not a piece of its shape) and Error (why its program could not
// answer); with Error, Data may hold the last good data, and Stale is then true.
type Piece struct {
	Package        string          `json:"package"`
	PackageTitle   string          `json:"package_title"`
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Summary        string          `json:"summary,omitempty"`
	Shape          string          `json:"shape"`
	Source         string          `json:"source"`
	RefreshSeconds int             `json:"refresh_seconds"`
	Data           json.RawMessage `json:"data,omitempty"`
	Stale          bool            `json:"stale,omitempty"`
	Bad            string          `json:"bad,omitempty"`
	Error          *PieceError     `json:"error,omitempty"`
	FetchedAt      time.Time       `json:"fetched_at"`
}

type PieceSuggestion struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Summary     string   `json:"summary"`
	Registry    string   `json:"registry"`
	Version     string   `json:"version"`
	SHA256      string   `json:"sha256"`
	Tier        string   `json:"tier"`
	Signer      string   `json:"signer"`
	Kinds       []string `json:"kinds"`
	Permissions []string `json:"permissions"`
	Notice      string   `json:"notice,omitempty"`
}

type PiecesReply struct {
	Slot             string            `json:"slot"`
	Pieces           []Piece           `json:"pieces"`
	Suggestions      []PieceSuggestion `json:"suggestions"`
	More             int               `json:"more"`
	SuggestionsError string            `json:"suggestions_error,omitempty"`
	RegistriesRead   int               `json:"registries_read"`
}

// Command is a command a package that is turned on declares, as GET /extensions/commands lists
// it.
type Command struct {
	Name           string `json:"name"`
	Summary        string `json:"summary"`
	Usage          string `json:"usage,omitempty"`
	Package        string `json:"package"`
	PackageTitle   string `json:"package_title"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

type CommandsReply struct {
	Commands []Command `json:"commands"`
}

// CommandRunRequest is the body of POST /extensions/commands/run. Package may be left out when
// one package that is turned on declares Command.
type CommandRunRequest struct {
	Package string   `json:"package,omitempty"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	TTY     bool     `json:"tty,omitempty"`
	Stream  bool     `json:"stream,omitempty"`
}

// The types of the lines of a streamed command run.
const (
	CommandStart = "start"
	CommandOut   = "out"
	CommandErr   = "err"
	CommandExit  = "exit"
	CommandError = "error"
)

// MaxCommandLine is the longest line of a streamed command run.
const MaxCommandLine = 1 << 20

// CommandOutput is one line of a streamed command run: the start (Package and Command), output
// text, the exit (Code), or an error that ended the run without an exit.
type CommandOutput struct {
	Type    string       `json:"type"`
	Package string       `json:"package,omitempty"`
	Command string       `json:"command,omitempty"`
	Text    string       `json:"text,omitempty"`
	Code    int          `json:"code,omitempty"`
	Error   *ErrorDetail `json:"error,omitempty"`
}

// CommandResult is the reply of a run that is not streamed: its output, up to
// MaxCommandOutput bytes of each stream, and its exit code, or Failed when it ended without one.
type CommandResult struct {
	Package   string       `json:"package"`
	Command   string       `json:"command"`
	ExitCode  int          `json:"exit_code"`
	Out       string       `json:"out"`
	Err       string       `json:"err"`
	Truncated bool         `json:"truncated,omitempty"`
	Failed    *ErrorDetail `json:"failed,omitempty"`
}

// MaxCommandOutput is the most of each stream a run that is not streamed keeps.
const MaxCommandOutput = 1 << 20

// GlanceReply is the one-glance summary returned by GET /glance.
type GlanceReply struct {
	Alerts   []string `json:"alerts,omitempty"`
	NeedsYou int      `json:"needs_you"`
	// Notices say what is wrong with pluxy itself, such as a folder it cannot save in.
	Notices []string     `json:"notices,omitempty"`
	Pools   []GlancePool `json:"pools"`

	LinkRequests []LinkRequest `json:"link_requests,omitempty"`
}

// GlancePool is one provider's pooled quota across its healthy serving accounts.
type GlancePool struct {
	Extension string        `json:"extension"`
	Title     string        `json:"title"`
	Accounts  int           `json:"accounts"`
	Limits    []GlanceLimit `json:"limits"`
}

// GlanceLimit is one pooled limit in a GlancePool.
type GlanceLimit struct {
	ID                 string `json:"id"`
	Label              string `json:"label"`
	LeftPercent        int    `json:"left_percent"`
	ResetsAt           int64  `json:"resets_at,omitempty"`
	ReportingAccounts  int    `json:"reporting_accounts,omitempty"`
	ModelGroupAccounts int    `json:"model_group_accounts,omitempty"`
}

// Outage is a provider that failed several requests in a row, whichever account sent them, for
// a reason other than a limit or a sign-in. Core holds back its accounts and tries it again at NextTry.
type Outage struct {
	Provider       string    `json:"provider"`
	Since          time.Time `json:"since"`
	LastFailed     time.Time `json:"last_failed"`
	NextTry        time.Time `json:"next_try"`
	Accounts       []string  `json:"accounts"`
	FailedRequests int       `json:"failed_requests"`
	Status         int       `json:"status,omitempty"`
	Code           string    `json:"code,omitempty"`
	// Unreached is true when no connection to the provider could be made.
	Unreached bool `json:"unreached,omitempty"`
	// OthersWork is true when another provider answered a request since the outage began.
	OthersWork bool `json:"others_work"`
	// StandIn is the model that answers the provider's requests until it recovers.
	StandIn string `json:"stand_in,omitempty"`
	// StandIns are models of other providers that can stand in: the ones that cost per use last, then the most used first.
	StandIns []StandIn `json:"stand_ins,omitempty"`
}

// StandIn is a model that can answer for a failing provider.
type StandIn struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	// CostsPerUse is true when the accounts that would answer are API keys of a paid service.
	CostsPerUse bool `json:"costs_per_use,omitempty"`
}

// OutagesReply is returned by GET /outages.
type OutagesReply struct {
	Outages []Outage `json:"outages"`
}

// StandInRequest is the body of PUT /outages/{publisher}/{name}/stand-in.
type StandInRequest struct {
	Model string `json:"model"`
}
