package management

const (
	TailscaleRunning       = "running"
	TailscaleNotInstalled  = "not_installed"
	TailscaleNotRunning    = "not_running"
	TailscaleNoAccess      = "no_access"
	TailscaleLoggedOut     = "logged_out"
	TailscaleNeedsApproval = "needs_approval"
	TailscaleStopped       = "stopped"
	TailscaleStarting      = "starting"
	TailscaleUnknown       = "unknown"
)

const (
	TailscaleProblemNotInstalled  = "not_installed"
	TailscaleProblemNotRunning    = "not_running"
	TailscaleProblemNoAccess      = "no_access"
	TailscaleProblemLoggedOut     = "logged_out"
	TailscaleProblemNeedsApproval = "needs_approval"
	TailscaleProblemStopped       = "stopped"
	TailscaleProblemStarting      = "starting"
	TailscaleProblemNeedsOperator = "needs_operator"
	TailscaleProblemMagicDNSOff   = "magic_dns_off"
	TailscaleProblemHTTPSOff      = "https_off"
	TailscaleProblemNoAnswer      = "no_answer"
	TailscaleProblemFailed        = "tailscale_failed"
)

type TailscaleProblem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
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
	Path       string `json:"path,omitempty"`
	Target     string `json:"target,omitempty"`
	Funnel     bool   `json:"funnel"`
	Foreground bool   `json:"foreground"`
}

type TailscaleStatus struct {
	State    string             `json:"state"`
	Problem  *TailscaleProblem  `json:"problem,omitempty"`
	Notes    []TailscaleProblem `json:"notes"`
	Program  string             `json:"program,omitempty"`
	Version  string             `json:"version,omitempty"`
	Tailnet  string             `json:"tailnet,omitempty"`
	MagicDNS bool               `json:"magic_dns"`
	HTTPS    bool               `json:"https"`
	LoginURL string             `json:"login_url,omitempty"`
	Self     *TailscaleNode     `json:"self,omitempty"`
	Peers    []TailscaleNode    `json:"peers"`
	Serve    []TailscaleRoute   `json:"serve"`
}
