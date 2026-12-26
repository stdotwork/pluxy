package management

import "time"

type PanelSession struct {
	ID       string    `json:"id"`
	Device   string    `json:"device"`
	Address  string    `json:"address"`
	Since    time.Time `json:"since"`
	LastSeen time.Time `json:"last_seen"`
	Expires  time.Time `json:"expires"`
	Check    string    `json:"check,omitempty"`
	Current  bool      `json:"current,omitempty"`
}

type PanelFailure struct {
	Device  string    `json:"device"`
	Address string    `json:"address"`
	At      time.Time `json:"at"`
	Reason  string    `json:"reason"`
}

type PanelSessions struct {
	Sessions []PanelSession `json:"sessions"`
	Failures []PanelFailure `json:"failures"`
}
