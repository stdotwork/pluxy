package management

import (
	"encoding/json"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	EventReady           = "ready"
	EventPackageChanged  = "package.changed"
	EventRequestFinished = "request.finished"
	EventAccountChanged  = "account.changed"
	EventQuotaUpdated    = "quota.updated"
	EventConfigChanged   = "config.changed"
	EventCoreStarted     = "core.started"
	EventPackageLog      = "package.log"
)

const (
	PackageNotInstalled = "not_installed"
	AccountNone         = "none"
)

const (
	CoreStartReasonStart  = "start"
	CoreStartReasonReload = "reload"
)

type Event struct {
	ID   uint64          `json:"id"`
	Type string          `json:"type"`
	At   time.Time       `json:"at"`
	Lost uint64          `json:"lost,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
}

type PackageLog struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Line    string `json:"line"`
}

type PackageChanged struct {
	ID       string `json:"id"`
	Version  string `json:"version,omitempty"`
	OldState string `json:"old_state"`
	State    string `json:"state"`
	Error    string `json:"error,omitempty"`
}

type AccountChanged struct {
	ID       string     `json:"id"`
	PublicID string     `json:"public_id,omitempty"`
	Label    string     `json:"label,omitempty"`
	Provider string     `json:"provider,omitempty"`
	OldState string     `json:"old_state"`
	State    string     `json:"state"`
	Until    *time.Time `json:"until,omitempty"`
	Reason   string     `json:"reason,omitempty"`
}

type QuotaUpdated struct {
	Account   string          `json:"account"`
	PublicID  string          `json:"public_id,omitempty"`
	Label     string          `json:"label,omitempty"`
	Provider  string          `json:"provider,omitempty"`
	FetchedAt time.Time       `json:"fetched_at"`
	Quota     *protocol.Quota `json:"quota"`
}

type ConfigChanged struct {
	Revision uint64   `json:"revision"`
	Sections []string `json:"sections"`
	Reason   string   `json:"reason"`
}

type CoreStarted struct {
	Version  string `json:"version"`
	Revision uint64 `json:"revision"`
	Reason   string `json:"reason"`
}
