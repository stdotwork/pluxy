package management

import "github.com/stdotwork/pluxy/next/protocol"

const (
	EventReady          = "ready"
	EventPackageChanged = protocol.EventPackageChanged
)

const PackageNotInstalled = "not_installed"

type Event = protocol.Event

type PackageChanged struct {
	ID       string `json:"id"`
	Version  string `json:"version,omitempty"`
	OldState string `json:"old_state"`
	State    string `json:"state"`
	Error    string `json:"error,omitempty"`
}
