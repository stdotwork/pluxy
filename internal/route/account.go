package route

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/internal/proxyurl"
	"github.com/stdotwork/pluxy/internal/upheader"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type Account struct {
	ID             string               `json:"id"`
	Models         []ModelEntry         `json:"models,omitempty"`
	ExcludedModels []string             `json:"excluded_models,omitempty"`
	ModelAlias     []ModelAlias         `json:"model_alias,omitempty"`
	Prefix         string               `json:"prefix,omitempty"`
	Priority       int                  `json:"priority,omitempty"`
	Weight         *int                 `json:"weight,omitempty"`
	QuotaOnly      bool                 `json:"quota_only,omitempty"`
	SpendPaidUsage bool                 `json:"spend_paid_usage,omitempty"`
	OnlyFor        []string             `json:"only_for,omitempty"`
	NotFor         []string             `json:"not_for,omitempty"`
	DisableCooling *bool                `json:"disable_cooling,omitempty"`
	MaxConcurrency int                  `json:"max_concurrency,omitempty"`
	RequestRetry   *int                 `json:"request_retry,omitempty"`
	Endpoint       string               `json:"endpoint,omitempty"`
	Settings       json.RawMessage      `json:"settings,omitempty"`
	ProxyURL       string               `json:"proxy_url,omitempty"`
	Headers        map[string]string    `json:"headers,omitempty"`
	Timeouts       *protocol.Timeouts   `json:"timeouts,omitempty"`
	Credential     *protocol.Credential `json:"credential,omitempty"`
	Managed        bool                 `json:"-"`
	Name           string               `json:"-"`
	Kind           string               `json:"-"`
	Extension      string               `json:"-"`
	Held           string               `json:"-"`
	Lent           bool                 `json:"-"`
	HomeID         string               `json:"-"`

	gen      uint64
	rev      uint64
	upstream string
	pooled   bool
	table    *nameTable
}

func (a *Account) Check() error {
	if a.MaxConcurrency < 0 {
		return errors.New("max_concurrency must not be negative")
	}
	if a.RequestRetry != nil && *a.RequestRetry < 0 {
		return errors.New("request_retry must not be negative")
	}
	if err := proxyurl.Check("proxy_url", a.ProxyURL); err != nil {
		return err
	}
	if err := upheader.Check("headers", a.Headers); err != nil {
		return err
	}
	if err := ValidateTimeouts("timeouts", a.Timeouts); err != nil {
		return err
	}
	if err := a.checkAccess(); err != nil {
		return err
	}
	return a.CheckNames()
}

func (a *Account) weight() int {
	if a.Weight == nil {
		return 1
	}
	return max(*a.Weight, 0)
}

func (a Account) CredentialKind() string { return a.kind() }

func (a *Account) kind() string {
	if a.Kind == "" && a.Credential != nil {
		return a.Credential.Kind
	}
	return a.Kind
}

type AccountPool struct {
	Extension string
	Kind      string
	Accounts  []string
}

func AccountPools(accounts []Account) []AccountPool {
	byPriority := slices.Clone(accounts)
	slices.SortStableFunc(byPriority, func(a, b Account) int { return cmp.Compare(b.Priority, a.Priority) })
	var pools []AccountPool
	for i := range byPriority {
		a := &byPriority[i]
		j := slices.IndexFunc(pools, func(p AccountPool) bool { return p.Extension == a.Extension && p.Kind == a.kind() })
		if j < 0 {
			pools = append(pools, AccountPool{Extension: a.Extension, Kind: a.kind()})
			j = len(pools) - 1
		}
		pools[j].Accounts = append(pools[j].Accounts, a.ID)
	}
	slices.SortFunc(pools, func(a, b AccountPool) int {
		return cmp.Or(strings.Compare(a.Extension, b.Extension), strings.Compare(a.Kind, b.Kind))
	})
	return pools
}

func (a *Account) kindRank() int {
	switch a.kind() {
	case "":
		return 0
	case protocol.CredentialAPIKey:
		return 1
	}
	return 2
}

func (a *Account) endpoint() string {
	if a.Endpoint != "" {
		return a.Endpoint
	}
	return a.ID
}

func (a *Account) call() protocol.Account {
	return protocol.Account{ID: a.ID, Settings: a.Settings, Credential: a.Credential, ProxyURL: a.ProxyURL, Headers: a.Headers, Timeouts: a.Timeouts}
}

func LogName(id, name string) string {
	if name == "" || name == id {
		return strconv.Quote(id)
	}
	return strconv.Quote(name) + " (" + strconv.Quote(id) + ")"
}
