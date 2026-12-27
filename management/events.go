package management

import (
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	EventReady            = "ready"
	EventPackageChanged   = protocol.EventPackageChanged
	EventRequestStarted   = "request.started"
	EventRequestFinished  = protocol.EventRequestFinished
	EventAccountChanged   = protocol.EventAccountChanged
	EventQuotaUpdated     = protocol.EventQuotaUpdated
	EventConfigChanged    = protocol.EventConfigChanged
	EventCoreStarted      = protocol.EventCoreStarted
	EventNotification     = protocol.EventNotification
	EventPiecesChanged    = protocol.EventPiecesChanged
	EventPackageLog       = "package.log"
	EventDevicesChanged   = "devices.changed"
	EventDeviceAsked      = "device.asked"
	EventComputersRunning = "computers.running"
	EventLinkChanged      = "link.changed"
	EventClientChanged    = "client.changed"
	EventOutageChanged    = "outage.changed"
)

const (
	PackageNotInstalled = "not_installed"
	AccountNone         = "none"
)

const (
	CoreStartReasonStart  = "start"
	CoreStartReasonReload = "reload"
)

type Event = protocol.Event

type PiecesChanged = protocol.PiecesChanged

type DevicesChanged struct {
	Usage bool `json:"usage,omitempty"`
}

type ClientChanged struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	State            string `json:"state"`
	ConnectedByPluxy bool   `json:"connected_by_pluxy"`
	AgentTools       string `json:"agent_tools"`
	Update           string `json:"update,omitempty"`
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

type RequestStarted struct {
	ID        string    `json:"id"`
	StartedAt time.Time `json:"started_at"`
	Endpoint  string    `json:"endpoint"`
	Stream    bool      `json:"stream"`
	Model     string    `json:"model"`
	KeyID     string    `json:"key_id,omitempty"`
	Label     string    `json:"label,omitempty"`
}

type AccountChanged struct {
	ID       string     `json:"id"`
	PublicID string     `json:"public_id,omitempty"`
	Name     string     `json:"name,omitempty"`
	Label    string     `json:"label,omitempty"`
	Provider string     `json:"provider,omitempty"`
	OldState string     `json:"old_state"`
	State    string     `json:"state"`
	Until    *time.Time `json:"until,omitempty"`
	Reason   string     `json:"reason,omitempty"`
	// TurnedBackOn is true when core turned the account on at the time it was turned off until.
	TurnedBackOn bool `json:"turned_back_on,omitempty"`
}

type OutageChanged struct {
	Outage
	Over bool `json:"over,omitempty"`
	// Answered is true when the outage is over because the provider answered a request.
	Answered bool `json:"answered,omitempty"`
}

type QuotaUpdated struct {
	Account   string          `json:"account"`
	PublicID  string          `json:"public_id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Label     string          `json:"label,omitempty"`
	Provider  string          `json:"provider,omitempty"`
	FetchedAt time.Time       `json:"fetched_at"`
	Source    string          `json:"source,omitempty"`
	Quota     *protocol.Quota `json:"quota"`
}

type ConfigChanged struct {
	Revision uint64   `json:"revision"`
	Sections []string `json:"sections"`
	Reason   string   `json:"reason"`
}

type Notification struct {
	Alert        bool      `json:"alert,omitempty"`
	ID           string    `json:"id"`
	Package      string    `json:"package"`
	PackageTitle string    `json:"package_title,omitempty"`
	Title        string    `json:"title"`
	Body         string    `json:"body,omitempty"`
	Tone         string    `json:"tone"`
	Account      string    `json:"account,omitempty"`
	At           time.Time `json:"at"`
}

type NotificationsReply struct {
	Notifications []Notification `json:"notifications"`
}

type CoreStarted struct {
	Version  string `json:"version"`
	Revision uint64 `json:"revision"`
	Reason   string `json:"reason"`
}
