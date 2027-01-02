package management

import (
	"encoding/json"
	"net/url"
	"time"
)

// Descriptor is what GET /.well-known/pluxy answers to anyone. Name and Link are set only on a
// core that is a home: Link is "open" while it takes link requests, else "closed".
type Descriptor struct {
	CoreID  string `json:"core_id"`
	Version string `json:"version"`
	Name    string `json:"name,omitempty"`
	Link    string `json:"link,omitempty"`
}

const (
	LinkOpen   = "open"
	LinkClosed = "closed"
)

type DeviceUpdate struct {
	Allowed bool   `json:"allowed"`
	State   string `json:"state"`
	Latest  string `json:"latest,omitempty"`
}

type UpdatePermission struct {
	HomeID string `json:"home_id"`
	Allow  bool   `json:"allow"`
}

// Device is a core linked to this one, its home. Match is the phrase a person approved it by, and
// empty for one that joined with a join code, whose ID is then Code.
type Device struct {
	Group  string        `json:"group,omitempty"`
	Update *DeviceUpdate `json:"update,omitempty"`

	ID       string     `json:"id"`
	Name     string     `json:"name"`
	OS       string     `json:"os,omitempty"`
	Version  string     `json:"version,omitempty"`
	Match    string     `json:"match"`
	Code     string     `json:"code,omitempty"`
	LinkedAt time.Time  `json:"linked_at"`
	Online   bool       `json:"online"`
	Since    *time.Time `json:"since,omitempty"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
	Address  string     `json:"address,omitempty"`

	// MissingProviders are the extensions of the accounts this home lends that the device
	// did not run when it last reported, kept while it is offline; MissingReportedAt is when.
	MissingProviders  []string   `json:"missing_providers,omitempty"`
	MissingReportedAt *time.Time `json:"missing_reported_at,omitempty"`

	// LimitedTo are the only accounts the home lends the device; it is left out for a device that
	// gets every account.
	LimitedTo      *[]string `json:"limited_to,omitempty"`
	ClientKeyIDs   *[]string `json:"client_key_ids,omitempty"`
	AccessRevision string    `json:"access_revision,omitempty"`

	// Providers says how the device gets on with each of MissingProviders. It is left out until the
	// device reports it, which one with an older pluxy never does.
	Providers []MissingProvider `json:"providers,omitempty"`

	Requests *DeviceRequests `json:"requests,omitempty"`

	// Status holds the last report until this home stops or the device is removed.
	// RoutingState is available only for a report from the current connection.
	Status *DeviceStatus `json:"status,omitempty"`

	HeldBack *DeviceHeldBack `json:"held_back,omitempty"`
}

type DeviceHeldBack struct {
	Accounts int `json:"accounts,omitempty"`
	Keys     int `json:"keys,omitempty"`
}

// MissingProvider is an extension that accounts lent by the home need and the device does not run.
type MissingProvider struct {
	ID      string     `json:"id"`
	Title   string     `json:"title,omitempty"`
	State   string     `json:"state"`
	Why     string     `json:"why,omitempty"`
	RetryAt *time.Time `json:"retry_at,omitempty"`

	// Gate is what a person on the device must have seen before it installs a package no key it
	// trusts has verified. It is set only in LinkStatus, once the device has read the package.
	Gate *Gate `json:"gate,omitempty"`
}

// InstallProvidersRequest is the body of POST /link/providers. Allow names the unverified packages a
// person was shown and accepts.
type InstallProvidersRequest struct {
	Allow []ProviderConsent `json:"allow,omitempty"`
}

type ProviderConsent struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

const (
	ProviderQueued      = "queued"
	ProviderInstalling  = "installing"
	ProviderFailed      = "failed"
	ProviderNeedsOK     = "needs_ok"
	ProviderNeedsUpdate = "needs_update"
	ProviderUnavailable = "unavailable"
	ProviderOff         = "off"
	ProviderNotRunning  = "not_running"
)

type DeviceTool struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
}

type DeviceStatus struct {
	Current *bool `json:"current,omitempty"`
	// RoutingCurrent says whether RoutingState describes the latest settings
	// shared with this device. It is absent if the home cannot tell.
	RoutingCurrent *bool           `json:"routing_current,omitempty"`
	RoutingState   string          `json:"routing_state,omitempty"`
	Tools          []DeviceTool    `json:"tools,omitempty"`
	ReportedAt     time.Time       `json:"reported_at"`
	Accounts       []DeviceAccount `json:"accounts"`
	MoreAccounts   int             `json:"more_accounts,omitempty"`
	Packages       []DevicePackage `json:"packages"`
	MorePackages   int             `json:"more_packages,omitempty"`
}

type DeviceAccount struct {
	ID            string `json:"id"`
	HomeAccountID string `json:"home_account_id,omitempty"`
	Name          string `json:"name"`
	Label         string `json:"label,omitempty"`
	Extension     string `json:"extension,omitempty"`
	Source        string `json:"source"`
	State         string `json:"state"`
	Reason        string `json:"reason,omitempty"`
	Disabled      bool   `json:"disabled,omitempty"`
	QuotaOnly     *bool  `json:"quota_only,omitempty"`
}

type DevicePackage struct {
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
	State   string `json:"state"`
	Error   string `json:"error,omitempty"`
}

type DeviceRequests struct {
	LastHour int64 `json:"last_hour"`
	Today    int64 `json:"today"`
}

// ComputerRequest is a request a computer is serving now.
type ComputerRequest struct {
	ID        string    `json:"id"`
	StartedAt time.Time `json:"started_at"`
	Model     string    `json:"model,omitempty"`
	Provider  string    `json:"provider,omitempty"`
	Account   string    `json:"account,omitempty"`
	KeyID     string    `json:"key_id,omitempty"`
	Label     string    `json:"label,omitempty"`
}

// ComputersRunning is the data of an EventComputersRunning event: every request Computer serves
// now. Computer is empty for the pluxy that sends the event.
type ComputersRunning struct {
	Computer string            `json:"computer"`
	Running  []ComputerRequest `json:"running"`
}

// ComputersTraffic is what GET /devices/traffic answers: the requests of the last Hours hours, in
// whole hours from Since, of this pluxy and of each device linked to it.
type ComputersTraffic struct {
	Since     time.Time         `json:"since"`
	Hours     int               `json:"hours"`
	Computers []ComputerTraffic `json:"computers"`
}

type ComputerTraffic struct {
	Computer string            `json:"computer"`
	Name     string            `json:"name,omitempty"`
	Requests int64             `json:"requests"`
	Hourly   []int64           `json:"hourly"`
	Uses     []ComputerUse     `json:"uses"`
	Running  []ComputerRequest `json:"running"`
}

// ComputerUse counts the requests one client key sent to one account from a computer.
type ComputerUse struct {
	Provider string `json:"provider,omitempty"`
	Account  string `json:"account,omitempty"`
	KeyID    string `json:"key_id,omitempty"`
	Label    string `json:"label,omitempty"`
	Requests int64  `json:"requests"`
	Failed   int64  `json:"failed,omitempty"`
}

// HomeComputers is what GET /link/computers answers on a device: its home and the home's other
// devices, as the home last described them. Uses and Running name tools and providers, never an
// account, a key or a model.
type HomeComputers struct {
	Since     time.Time      `json:"since"`
	Hours     int            `json:"hours"`
	Computers []HomeComputer `json:"computers"`
	At        time.Time      `json:"at,omitzero"`

	// Why says why the list is old or empty: HomeComputersAway, HomeComputersLimited or
	// HomeComputersOlder.
	Why string `json:"why,omitempty"`
}

type HomeComputer struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	OS       string          `json:"os,omitempty"`
	Version  string          `json:"version,omitempty"`
	Home     bool            `json:"home,omitempty"`
	Online   bool            `json:"online"`
	Since    *time.Time      `json:"since,omitempty"`
	LastSeen *time.Time      `json:"last_seen,omitempty"`
	LinkedAt time.Time       `json:"linked_at,omitzero"`
	Traffic  ComputerTraffic `json:"traffic"`
}

const (
	HomeComputersAway    = "away"
	HomeComputersLimited = "limited"
	HomeComputersOlder   = "older_home"
)

// LinkRequest is a device asking to link, waiting for a person on the home.
type LinkRequest struct {
	*DeviceLimit
	ID        string    `json:"id"`
	CoreID    string    `json:"core_id"`
	Name      string    `json:"name"`
	OS        string    `json:"os,omitempty"`
	Version   string    `json:"version,omitempty"`
	Match     string    `json:"match"`
	Address   string    `json:"address,omitempty"`
	Replaces  string    `json:"replaces,omitempty"`
	AskedAt   time.Time `json:"asked_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Linking struct {
	Open  bool       `json:"open"`
	Until *time.Time `json:"until,omitempty"`
}

// LinkingClosed is the reply to DELETE /devices/linking.
type LinkingClosed struct {
	Linking
	CodesRevoked int `json:"codes_revoked,omitempty"`
}

// JoinCodePrefix starts every join code. POST /link takes a code in place of a home's address.
const JoinCodePrefix = "pxj_"

const (
	JoinCodeMostComputers = 1000
	JoinCodeLongest       = 30 * 24 * time.Hour
)

// JoinCode is a join code that still links computers, without the code itself: only the reply that
// makes one holds that.
type JoinCode struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Computers int       `json:"computers"`
	Joined    int       `json:"joined"`
	// LimitedTo are the only accounts a computer that joins with the code gets; it is left out for a
	// code that gives every account.
	LimitedTo *[]string `json:"limited_to,omitempty"`
}

// MakeJoinCodeRequest asks for a join code. Computers defaults to 1, and Seconds to 10 minutes, or
// an hour for several computers. Address is one more address computers reach this home at, tried
// before those it works out itself. LimitedTo are the only accounts a computer that joins gets.
// Without it, a computer gets every account, or what it got before. An older pluxy ignores it, and
// its reply then has no limited_to.
type MakeJoinCodeRequest struct {
	Computers int       `json:"computers,omitempty"`
	Seconds   int       `json:"seconds,omitempty"`
	Address   string    `json:"address,omitempty"`
	LimitedTo *[]string `json:"limited_to,omitempty"`
}

// JoinCodeReply holds the code itself in Join. It is a password: whoever has it can link a computer.
type JoinCodeReply struct {
	Code JoinCode `json:"code"`
	Join string   `json:"join"`
}

const RenewalChoices = "If another computer took over, run pluxy home move <join code>. Only if this is the only home, run pluxy home keep."

type ApprovalGroup struct {
	Name         string    `json:"name"`
	Revision     string    `json:"revision"`
	LimitedTo    *[]string `json:"limited_to"`
	ClientKeyIDs *[]string `json:"client_key_ids"`
}

type DevicesReply struct {
	GroupAccessRevisions bool              `json:"group_access_revisions,omitempty"`
	GroupRevisions       map[string]string `json:"group_revisions"`
	ApprovalGroups       []ApprovalGroup   `json:"approval_groups,omitempty"`
	RenewalPause         string            `json:"renewal_pause,omitempty"`
	Linking              Linking           `json:"linking"`
	Devices              []Device          `json:"devices"`
	Requests             []LinkRequest     `json:"requests"`
	Codes                []JoinCode        `json:"codes"`
	Accounts             []LentAccount     `json:"accounts"`
	HomeAddresses

	// SignInsFolder is where this core keeps its sign-ins: a copy of it brings them back with
	// POST /home/take-over.
	SignInsFolder string `json:"sign_ins_folder,omitempty"`
}

const (
	AddressTailnet = "tailnet"
	AddressHome    = "home"
	AddressOther   = "other"
)

const (
	WhyLoopback   = "loopback"
	WhyNoAddress  = "no_address"
	WhyNeedsHTTPS = "needs_https"
)

type HomeAddress struct {
	URL  string `json:"url"`
	Kind string `json:"kind"`
}

type HomeAddresses struct {
	Addresses []HomeAddress   `json:"addresses"`
	Reachable bool            `json:"reachable"`
	Why       string          `json:"why,omitempty"`
	Note      *NetworkProblem `json:"note,omitempty"`
}

type LinkingReply struct {
	Linking
	HomeAddresses
}

type LentAccount struct {
	ID   string `json:"id"`
	Lent bool   `json:"lent"`
	Why  string `json:"why,omitempty"`
}

type OpenLinkingRequest struct {
	Seconds int `json:"seconds,omitempty"`
}

type DeviceReply struct {
	Device Device `json:"device"`
}

type LentKey struct {
	ID        string `json:"id"`
	Extension string `json:"extension"`
	Name      string `json:"name"`
	Why       string `json:"why"`
}

type DeviceRemoved struct {
	Device    Device    `json:"device"`
	Keys      []LentKey `json:"keys"`
	CodeEnded string    `json:"code_ended,omitempty"`
}

// RenameDevice is the body of PATCH /devices/{id} that gives a device another name.
type RenameDevice struct {
	Name string `json:"name"`
}

type DeviceLimit struct {
	LimitedTo *[]string `json:"limited_to"`
}

type DeviceAccess struct {
	DeviceLimit
	AccessRevision string `json:"access_revision,omitempty"`
}

type DeviceGroup struct {
	AccessRevisions map[string]string `json:"access_revisions,omitempty"`
	GroupRevision   *string           `json:"group_revision,omitempty"`
	ClientKeyIDs    *[]string         `json:"client_key_ids,omitempty"`
	AllClientKeys   bool              `json:"all_client_keys,omitempty"`
	Name            string            `json:"name"`
	Devices         []string          `json:"devices"`
	LimitedTo       *[]string         `json:"limited_to"`
}

type GroupResult struct {
	Changed []DeviceLimited `json:"changed"`
}

type DeviceLimited struct {
	Device Device    `json:"device"`
	Keys   []LentKey `json:"keys"`
}

const (
	LinkNone    = "none"
	LinkWaiting = "waiting"
	LinkLinked  = "linked"
)

const (
	ConnectionOnline     = "online"
	ConnectionConnecting = "connecting"
	ConnectionOffline    = "offline"
)

const (
	EndedUnlinkedByHome = "unlinked_by_home"
	EndedUnlinked       = "unlinked"
	EndedDeclined       = "declined"
	EndedExpired        = "expired"
	EndedFailed         = "failed"
)

type LinkHome struct {
	CoreID  string `json:"core_id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Version string `json:"version,omitempty"`
}

// LinkEnded is the last link, or attempt to link, that ended; it is kept across restarts until a home accepts a new link request.
type LinkEnded struct {
	Why     string    `json:"why"`
	At      time.Time `json:"at"`
	Home    *LinkHome `json:"home,omitempty"`
	Message string    `json:"message,omitempty"`

	// MovedTo is the name of the computer that is the home now, when the old home said it moved.
	MovedTo string `json:"moved_to,omitempty"`
}

// LinkAddress is one address of the home this core knows, in the order it prefers them: Kind is as
// in HomeAddress, or empty until the first connection for an address a person gave. Error says why
// the address did not work when this core last looked for its home.
type LinkAddress struct {
	URL   string `json:"url"`
	Kind  string `json:"kind,omitempty"`
	Given bool   `json:"given,omitempty"`
	InUse bool   `json:"in_use,omitempty"`
	Error string `json:"error,omitempty"`
}

// LinkAttempt is this core asking a home to link, from the moment a person asked until the home
// has the request or, with a join code, links it. EndedAt, Code and Error are set once it failed:
// Code is the one POST /link answers with, or LinkAskerLeft. JoinCode says that a join code was given,
// which is never shown. Address is the address given when its host is an IP address; it is empty for a
// host name, as a part of a join code can look like one. It is kept in memory only.
type LinkAttempt struct {
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	JoinCode  bool       `json:"join_code,omitempty"`
	Address   string     `json:"address,omitempty"`
	Code      string     `json:"code,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// The Codes of a LinkAttempt, and of the error of POST /link, when the home could not be reached.
// HomeUnreachable is when this core cannot tell why.
const (
	HomeUnreachable = "home_unreachable"
	HomeNotRunning  = "home_not_running"
	HomeBlocked     = "home_blocked"
	HomeOff         = "home_off"
	HomeElsewhere   = "home_elsewhere"
)

// LinkAskerLeft is the Code of a LinkAttempt whose POST /link closed before the home answered.
const LinkAskerLeft = "asker_left"

const (
	RoutingUnknown      = "unknown"
	RoutingApplying     = "applying"
	RoutingApplied      = "applied"
	RoutingRejected     = "rejected"
	RoutingIncompatible = "incompatible"
	RoutingFailed       = "failed"
)

// RoutingSync describes home routing on this computer during the current link
// since startup. LastAppliedAt excludes settings restored from disk.
type RoutingSync struct {
	State         string     `json:"state"`
	LastAppliedAt *time.Time `json:"last_applied_at,omitempty"`
}

// LinkStatus is this core's link to a home. Home's address is the one last connected through.
// Attempt is set only while State is LinkNone.
type LinkStatus struct {
	RoutingSync       *RoutingSync  `json:"routing_sync,omitempty"`
	SwitchRevision    string        `json:"switch_revision,omitempty"`
	SwitchWithCode    bool          `json:"switch_with_code,omitempty"`
	ReconnectRevision string        `json:"reconnect_revision,omitempty"`
	Update            *DeviceUpdate `json:"update,omitempty"`

	State      string       `json:"state"`
	CoreID     string       `json:"core_id"`
	Name       string       `json:"name"`
	OS         string       `json:"os,omitempty"`
	Home       *LinkHome    `json:"home,omitempty"`
	Match      string       `json:"match,omitempty"`
	ExpiresAt  *time.Time   `json:"expires_at,omitempty"`
	LinkedAt   *time.Time   `json:"linked_at,omitempty"`
	Connection string       `json:"connection,omitempty"`
	Since      *time.Time   `json:"since,omitempty"`
	LastError  string       `json:"last_error,omitempty"`
	Attempt    *LinkAttempt `json:"attempt,omitempty"`
	Ended      *LinkEnded   `json:"ended,omitempty"`

	// Providers are the extensions the home's accounts need and this device does not run.
	Providers []MissingProvider `json:"providers,omitempty"`

	Addresses    []LinkAddress `json:"addresses,omitempty"`
	AccountsHere []AccountHere `json:"accounts_here,omitempty"`
	// AccountsMoved are the IDs, on this core, of the accounts the home confirmed it took from it
	// since this core started. An ID can be another account's since: MoveReceipts tells them apart.
	AccountsMoved []string      `json:"accounts_moved,omitempty"`
	MoveReceipts  []MoveReceipt `json:"move_receipts,omitempty"`

	// UsagePending counts records this computer still holds for its home, including those
	// sent but unconfirmed. Zero does not guarantee the home has a complete history.
	UsagePending *int `json:"usage_pending,omitempty"`
}

// MoveReceipt says that the home with core ID Home confirmed it took the sign-in SignIn, which this
// core held as account ID, with both as Account gave them here.
type MoveReceipt struct {
	ID     string `json:"id"`
	SignIn string `json:"sign_in"`
	Home   string `json:"home"`
}

// AccountHere is an account this core holds itself while it is linked. SignIn is as in Account.
// Going is true while a move to the home is on its way, so its outcome is not known yet; otherwise
// NotMoved says why an account that is not OnlyHere is still here. A core that does not say leaves
// Going out.
type AccountHere struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	SignIn   string `json:"sign_in,omitempty"`
	OnlyHere bool   `json:"only_here"`
	Going    *bool  `json:"going,omitempty"`
	NotMoved string `json:"not_moved,omitempty"`
}

// LinkToHomeRequest links this core. Address is the home's address, or a join code made on it.
type LinkToHomeRequest struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

// UnlinkReply is the link status after unlinking; HomeTold is false when the home could not be
// reached to forget this device, so it still lists it until it is removed there.
type UnlinkReply struct {
	LinkStatus
	HomeTold bool `json:"home_told"`
}

func DevicePath(id string) string { return "/devices/" + url.PathEscape(id) }

func JoinCodePath(id string) string { return "/devices/codes/" + url.PathEscape(id) }

func OwnLinkRequestPath(match string) string {
	return "/link/requests/" + url.PathEscape(match)
}

func LinkRequestPath(id, verb string) string {
	return "/devices/requests/" + url.PathEscape(id) + "/" + verb
}

type MoveToHomeReply struct {
	Account     string   `json:"account"`
	AccountHere string   `json:"account_here,omitempty"`
	Home        LinkHome `json:"home"`
}

type TakeOverRequest struct {
	Accounts []json.RawMessage `json:"accounts"`
}

type TakeOverReply struct {
	RenewalPause   string   `json:"renewal_pause,omitempty"`
	Accounts       []string `json:"accounts"`
	MovesCancelled []string `json:"moves_cancelled,omitempty"`
	Unlinked       bool     `json:"unlinked"`
	HomeTold       bool     `json:"home_told"`
}

// MoveHomeRequest moves the home this core is to the core that made the join code Join. Check only
// looks whether that would work, and changes nothing.
type MoveHomeRequest struct {
	Join  string `json:"join"`
	Check bool   `json:"check,omitempty"`
}

// MoveHomeReply names the new home. SignInsTravel is false when the two computers reach each other
// only without encryption: the sign-ins then stay where they are. Unlinked are the devices this core
// let go of, which link to the new home with a join code of its own.
type MoveHomeReply struct {
	Home          LinkHome `json:"home"`
	SignInsTravel bool     `json:"sign_ins_travel"`
	Moved         bool     `json:"moved"`
	SignIns       []string `json:"sign_ins"`
	Unlinked      []string `json:"unlinked"`
}

// HomesNearby is what GET /link/homes answers: the pluxy homes found on the machines the network
// methods see. Online counts the machines online, Checked those looked at in full, and Unanswered
// those of the checked that answered none of the search's requests in time, so whether they run a
// home is not known; Complete is false when the search stopped at its time limit first or a
// machine did not answer. Note, when set, says why nothing could be looked at (no_network,
// no_machines) or why plain http was left out of the search and no home was found (https_only),
// and how to fix it.
type HomesNearby struct {
	Homes      []HomeNearby    `json:"homes"`
	Online     int             `json:"online"`
	Checked    int             `json:"checked"`
	Unanswered int             `json:"unanswered"`
	Complete   bool            `json:"complete"`
	Note       *NetworkProblem `json:"note,omitempty"`
}

// HomeNearby is one home found: its core id and name as its /.well-known/pluxy gives them, the
// machine it runs on and that machine's OS as the network method names them, the address to link
// to, Link "open" or "closed" as in Descriptor, and the method that found it. DuplicateID is true
// when another machine found answers with the same core id: one of them copies the other, so
// check which is the home before linking.
type HomeNearby struct {
	CoreID      string `json:"core_id"`
	Name        string `json:"name"`
	Machine     string `json:"machine"`
	OS          string `json:"os,omitempty"`
	Address     string `json:"address"`
	Link        string `json:"link"`
	Method      string `json:"method"`
	MethodLabel string `json:"method_label"`
	DuplicateID bool   `json:"duplicate_id"`
}

const (
	HomesNoNetwork  = "no_network"
	HomesNoMachines = "no_machines"
	HomesHTTPSOnly  = "https_only"
)
