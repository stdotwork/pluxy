package management

import (
	"encoding/json"
	"time"
)

const (
	EventReady          = "ready"
	EventPackageChanged = "package.changed"
	EventPackageLog     = "package.log"
)

const PackageNotInstalled = "not_installed"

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
