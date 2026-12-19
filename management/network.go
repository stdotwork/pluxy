package management

import (
	"encoding/json"
	"time"
)

const (
	NetworkLocal     = "local"
	NetworkTailscale = "tailscale"
)

const (
	LocalReachable  = "reachable"
	LocalLoopback   = WhyLoopback
	LocalNeedsHTTPS = WhyNeedsHTTPS
	LocalNoAddress  = WhyNoAddress
)

const (
	TailscaleRunning       = "running"
	TailscaleNotInstalled  = "not_installed"
	TailscaleNotRunning    = "not_running"
	TailscaleNoAccess      = "no_access"
	TailscaleLoggedOut     = "logged_out"
	TailscaleNeedsApproval = "needs_approval"
	TailscaleStopped       = "stopped"
	TailscaleStarting      = "starting"
	TailscaleOtherUser     = "other_user"
	TailscaleUnknown       = "unknown"
)

const (
	TailscaleProblemNotInstalled      = "not_installed"
	TailscaleProblemNotRunning        = "not_running"
	TailscaleProblemNoAccess          = "no_access"
	TailscaleProblemLoggedOut         = "logged_out"
	TailscaleProblemNeedsApproval     = "needs_approval"
	TailscaleProblemStopped           = "stopped"
	TailscaleProblemStarting          = "starting"
	TailscaleProblemOtherUser         = "other_user"
	TailscaleProblemMagicDNSOff       = "magic_dns_off"
	TailscaleProblemHTTPSOff          = "https_off"
	TailscaleProblemNoAnswer          = "no_answer"
	TailscaleProblemFailed            = "tailscale_failed"
	TailscaleProblemNeedsOperator     = "needs_operator"
	TailscaleProblemPortTaken         = "port_taken"
	TailscaleProblemFunnelOn          = "funnel_on"
	TailscaleProblemUnshareable       = "unshareable"
	TailscaleProblemDevicesAtLoopback = "devices_at_loopback"
	TailscaleProblemUserspace         = "userspace_networking"
	TailscaleProblemInvalidOptions    = "invalid_request"
)

const (
	ShareOff     = "off"
	ShareOn      = "on"
	ShareTrouble = "trouble"
)

type NetworkStatus struct {
	Methods []NetworkMethod `json:"methods"`
}

type NetworkMethod struct {
	ID        string           `json:"id"`
	Label     string           `json:"label"`
	State     string           `json:"state"`
	Problem   *NetworkProblem  `json:"problem,omitempty"`
	Notes     []NetworkProblem `json:"notes"`
	Addresses []NetworkAddress `json:"addresses"`
	Peers     []NetworkPeer    `json:"peers"`
	Share     *NetworkShare    `json:"share,omitempty"`
	Detail    json.RawMessage  `json:"detail,omitempty"`
}

type NetworkShare struct {
	State     string          `json:"state"`
	URL       string          `json:"url,omitempty"`
	Target    string          `json:"target,omitempty"`
	Since     *time.Time      `json:"since,omitempty"`
	CheckedAt *time.Time      `json:"checked_at,omitempty"`
	Problem   *NetworkProblem `json:"problem,omitempty"`
}

type NetworkProblem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

type NetworkAddress struct {
	URL  string `json:"url"`
	Kind string `json:"kind"`
}

type NetworkPeer struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
	Online    bool     `json:"online"`
	OS        string   `json:"os,omitempty"`
}

type LocalDetail struct {
	Listen string `json:"listen"`
	Scheme string `json:"scheme"`
}

type TailscaleDetail struct {
	Program  string           `json:"program,omitempty"`
	Version  string           `json:"version,omitempty"`
	Tailnet  string           `json:"tailnet,omitempty"`
	MagicDNS bool             `json:"magic_dns"`
	HTTPS    bool             `json:"https"`
	LoginURL string           `json:"login_url,omitempty"`
	Self     *TailscaleNode   `json:"self,omitempty"`
	Serve    []TailscaleRoute `json:"serve"`
}

type TailscaleNode struct {
	Name    string   `json:"name"`
	DNSName string   `json:"dns_name,omitempty"`
	IPs     []string `json:"ips"`
	OS      string   `json:"os,omitempty"`
	Online  bool     `json:"online"`
}

type TailscaleRoute struct {
	Port       int    `json:"port"`
	Scheme     string `json:"scheme"`
	Host       string `json:"host,omitempty"`
	Path       string `json:"path,omitempty"`
	Target     string `json:"target,omitempty"`
	Funnel     bool   `json:"funnel"`
	Foreground bool   `json:"foreground"`
}
