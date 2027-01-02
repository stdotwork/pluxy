// Package protocol holds the wire types and framing of the pluxy extension protocol.
package protocol

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/payload"
)

// Version is the protocol version this package implements: the major version, which the
// handshake carries.
const Version = 0

// Minor is the minor version this package implements within Version. An extension reports it in
// describe (Info.ProtocolMinor); core uses what a minor version adds only with an extension that
// reports it. Minor 21 adds what a package is (title, summary, kind) to the manifest and registry
// index, and changes no call.
const Minor = 77

// UsageDetailsMinor adds ChainModel, ReplyNote, PinnedAccount and CostEstimated to UsageRecord.
const UsageDetailsMinor = 77

// KeyEndpointFormatsMinor is the minor version that adds Info.KeyEndpointFormats.
const KeyEndpointFormatsMinor = 76

// UploadMinor is the minor version that adds Reply.Upload to alive frames.
const UploadMinor = 75

// HeadersWithReplyMinor is the minor version that adds Info.HeadersWithReply.
const HeadersWithReplyMinor = 74

// LoginEndMinor is the minor version that adds the login.end frame: core keeps a login's
// connection open after login.done until it has decided, and sends it how the login ended.
const LoginEndMinor = 72

// LoginAccessMinor is the minor version that adds what kind of access a login method gives
// (LoginMethod.Access).
const LoginAccessMinor = 67

// LoginAboutMinor is the minor version that adds what a login method is for (LoginMethod.About)
// and whether most people need it (LoginMethod.More).
const LoginAboutMinor = 71

// MaxLoginAbout is the longest LoginMethod.About core keeps, in bytes; core drops a longer one.
const MaxLoginAbout = 300

// TokenPrefixesMinor is the minor version that adds CredentialShape.TokenPrefixes.
const TokenPrefixesMinor = 68

// PaidMinor is the minor version that adds a quota limit's paid and note.
const PaidMinor = 63

// MaxLimitNote is the longest note a quota limit may carry, in bytes; core drops a longer one.
const MaxLimitNote = 200

// EndpointFormatsMinor is the minor version that adds the endpoint formats a provider serves
// (Info.EndpointFormats).
const EndpointFormatsMinor = 59

// RefreshReasonMinor is the minor version that adds why core renews a credential to a refresh
// call (Call.RefreshReason).
const RefreshReasonMinor = 56

// Why core renews a credential, in a refresh call's RefreshReason: the time core renews it at
// has come (RefreshScheduled), its access token expires within minutes or has expired
// (RefreshExpiry), the upstream refused it (RefreshRejected), or someone asked for a renewal
// (RefreshManual). A renewal already running carries the reason of the trigger that started it.
const (
	RefreshScheduled = "scheduled"
	RefreshExpiry    = "expiry"
	RefreshRejected  = "rejected"
	RefreshManual    = "manual"
)

// ResetMinor is the minor version that adds banked resets: a quota reading's Resets and the
// use_reset operation.
const ResetMinor = 57

// CredentialShapeMinor is the minor version that adds what a provider declares about its
// credentials (Info.Credential).
const CredentialShapeMinor = 54

// EndpointStatusMinor is the minor version that adds status and headers to an endpoint reply's
// response.raw.
const EndpointStatusMinor = 58

// NativeModelsMinor is the minor version that adds a listed model's Native entry.
const NativeModelsMinor = 53

// NativeModelsCodexMinor is the minor version that adds NativeModelsCodex entries.
const NativeModelsCodexMinor = 66

// LeaseMinor is the minor version that adds the lease operation: a credential that makes calls
// on an account and cannot renew or re-create its sign-in.
const LeaseMinor = 52

// DeclaresMinor is the minor version that adds what a provider declares in describe in place of
// core knowing it by its ID: Info's Catalogue, PayloadChannel, ModelLists and KeepsLiteOutput,
// and login methods that take a credential file (LoginMethod.File, the login_file operation).
const DeclaresMinor = 47

// MaxFrame is the largest frame either side may send.
const MaxFrame = 64 << 20

// Environment variables core sets for an extension.
const (
	EnvProtocolVersions = "PLUXY_PROTOCOL_VERSIONS"
	EnvSocket           = "PLUXY_SOCKET"
	EnvExtensionID      = "PLUXY_EXTENSION_ID"
)

// EnvTestLoginHosts, set to 1 in core's environment, lets account settings move an extension's
// login and token endpoints to a test server. Only tests set it. Core passes it on to extensions
// when it is set; an extension honours such settings only when it holds it (sdk.TestLoginHost).
const EnvTestLoginHosts = "PLUXY_TEST_LOGIN_HOSTS"

// EnvTestTimeScale, a whole number above 1 in core's environment, shortens to that fraction the
// waits a test would otherwise sit out: core's extension watchdog grace, the refresh time of a
// package's pieces, and the cache keeper's tick, warm-up interval and hold. Only tests set it.
// Core passes it on to extensions when it is set.
const EnvTestTimeScale = "PLUXY_TEST_TIME_SCALE"

// TimeScale is the number in EnvTestTimeScale, or 1 when it is unset or not a whole number above 1.
func TimeScale() int {
	if n, err := strconv.Atoi(os.Getenv(EnvTestTimeScale)); err == nil && n > 1 {
		return n
	}
	return 1
}

const HandshakeMarker = "pluxy"

const (
	OpDescribe = "describe"
	OpGenerate = "generate"
	OpLogin    = "login"
	OpRefresh  = "refresh"
	// OpSession opens a session (minor version 1): one connection that carries turns, one at a
	// time, on one account.
	OpSession = "session"
	// OpCountTokens counts a request's input tokens (minor version 2), answered with events as
	// generate is: response.start, then finish whose usage holds the count.
	OpCountTokens = "count_tokens"
	// OpModels lists the models an account serves (minor version 3).
	OpModels = "models"
	// OpCheck asks whether an account works, without generating anything (minor version 4).
	OpCheck = "check"
	// OpQuota reads what an account's plan allows and how much of it is used (minor version 5).
	OpQuota = "quota"
	// OpEndpoint serves a client request to a provider endpoint beyond generation, such as
	// Responses compaction (minor version 7), answered with events: response.start, the reply's
	// body in native events, then finish.
	OpEndpoint = "endpoint"
	// OpAttach opens the extension's attach connection (minor version 39): one long-lived
	// connection per program start, which carries the package's settings to the program now and
	// whenever they change.
	OpAttach = "attach"
	// OpLoginFile reads a credential file for a login method that takes one (LoginMethod.File,
	// minor version 47), without signing in or reaching the network: the extension answers with
	// the account a login with the file adds (FileAccount).
	OpLoginFile = "login_file"
	// OpLease turns an account's stored credential into a lease (minor version 52): what calls
	// need and nothing that renews or re-creates the sign-in.
	OpLease = "lease"
	// OpUseReset spends one banked reset of an account (minor version 57). Core sends it only
	// when a person asks through the management API.
	OpUseReset = "use_reset"
)

const (
	TypeCall           = "call"
	TypeDescribeResult = "describe.result"
	// TypeLoginInput is a frame core sends during a login call, after the call frame: what the
	// user entered for the extension's last prompt.
	TypeLoginInput  = "login.input"
	TypeLoginPrompt = "login.prompt"
	TypeLoginDone   = "login.done"
	// TypeLoginEnd is a frame core sends after login.done (minor version 72): how the login ended
	// once core had decided on the grant, in LoginEnd. It is the last frame; core then closes the
	// connection.
	TypeLoginEnd     = "login.end"
	TypeRefreshDone  = "refresh.done"
	TypeSessionReady = "session.ready"
	// TypeSessionTurn is a frame core sends on a session: one request, answered with events.
	TypeSessionTurn = "session.turn"
	// TypeSessionInterrupt is a frame core sends on a session while a turn runs: the client's
	// control message for the running turn, in Raw.
	TypeSessionInterrupt = "session.interrupt"
	TypeModelsResult     = "models.result"
	TypeCheckResult      = "check.result"
	TypeQuotaResult      = "quota.result"
	// TypeDiagnostic is a frame an extension sends before a captured call's terminal event: its
	// upstream exchanges (minor version 13). It is not an event.
	TypeDiagnostic = "diagnostic"
	// TypeAlive is a frame an extension sends during a call or turn whose Alive is set (minor
	// version 23): upstream bytes arrived and the extension had sent core nothing else for a
	// while. It carries nothing else, and core never passes it on.
	TypeAlive = "alive"
	// TypeAttachReady is the extension's answer to an attach call (minor version 39): it has
	// taken the settings and serves the connection.
	TypeAttachReady = "attach.ready"
	// TypeConfigure is a frame core sends on the attach connection when the package's settings
	// change (minor version 39), with all of them in Settings. It has no reply.
	TypeConfigure = "configure"
	// TypeLoginFileResult answers a login_file call (minor version 47).
	TypeLoginFileResult = "login_file.result"
	// TypeLeaseDone answers a lease call (minor version 52).
	TypeLeaseDone = "lease.done"
	// TypeResetResult answers a use_reset call (minor version 57).
	TypeResetResult = "reset.result"
)

const (
	// SessionOpenAIResponses is a Responses WebSocket session: turns are Responses requests and
	// may continue the session's previous response with previous_response_id.
	SessionOpenAIResponses = llm.FormatOpenAIResponses
)

type SessionInfo struct {
	Format string `json:"format"`
}

// Call is the first frame core sends on a connection.
type Call struct {
	Type     string            `json:"type"`
	ID       string            `json:"id"`
	Op       string            `json:"op"`
	Account  *Account          `json:"account,omitempty"`
	Request  *llm.Request      `json:"request,omitempty"`
	Login    *Login            `json:"login,omitempty"`
	Input    map[string]string `json:"input,omitempty"`
	Session  *SessionInfo      `json:"session,omitempty"`
	Raw      json.RawMessage   `json:"raw,omitempty"`
	LoginEnd *LoginEnd         `json:"login_end,omitempty"`
	// Capture asks a generate, count_tokens or endpoint call, or a session.turn, to report its
	// upstream exchanges in a diagnostic frame before its terminal event (minor version 13).
	Capture bool `json:"capture,omitempty"`
	// Payload is the config's payload rules that apply to a generate, count_tokens or endpoint
	// call (minor version 14) or a session.turn (minor version 15), for the extension to apply
	// to each JSON body it sends upstream, and to the message that carries a session turn:
	// core matched their models to the call already, so each model holds only its body
	// conditions (payload.Select). Nil: none.
	Payload *payload.Rules `json:"payload,omitempty"`
	// Alive says core takes alive frames (TypeAlive) on a generate, count_tokens or endpoint
	// call or a session.turn (minor version 23), and ends one on which it has received nothing
	// at all for as long as the account's timeouts let the upstream stay quiet, plus a minute.
	Alive bool `json:"alive,omitempty"`
	// NativeOnly says core left the request's items, tools and origin out of a generate call
	// (minor version 27), to an extension that parses with core's parsers (Info.NativeParser): they are
	// what the parser of the request's native format makes of its native body, which the
	// extension parses itself. The request's other fields are as in any call.
	NativeOnly bool `json:"native_only,omitempty"`
	// Settings are the package's settings, an object by the names of its manifest's config
	// schema, on an attach call (minor version 39). Values the schema marks writeOnly are in it:
	// they are secret.
	Settings json.RawMessage `json:"settings,omitempty"`
	// Generation is the config revision the program was started for, on an attach call (minor
	// version 39).
	Generation uint64 `json:"generation,omitempty"`
	// Command is what a command call runs (minor version 45).
	Command *CommandRun `json:"command,omitempty"`
	// RawParts says core takes raw.part events on a generate call or a session.turn (minor version
	// 49): an event whose raw would not fit one frame may send that raw first in raw.part events,
	// and then go without it.
	RawParts bool `json:"raw_parts,omitempty"`
	// Reset is the reset a use_reset call spends (minor version 57).
	Reset *ResetUse `json:"reset,omitempty"`
	// RefreshReason is why core renews the credential, on a refresh call (minor version 56): one
	// of RefreshScheduled, RefreshExpiry, RefreshRejected and RefreshManual.
	RefreshReason string `json:"refresh_reason,omitempty"`
}

// AttachFrame is a frame on an attach connection after the attach call (minor version 39). Each
// carries a type and, from core, an id; the extension skips a type it does not know.
type AttachFrame struct {
	Type     string          `json:"type"`
	ID       string          `json:"id,omitempty"`
	Settings json.RawMessage `json:"settings,omitempty"`
	Error    *llm.Error      `json:"error,omitempty"`
	// Event is an event frame's event (minor version 42).
	Event *Event `json:"event,omitempty"`
	// Method and Params are a host call's (minor version 42).
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	// Result is a host.result's answer when the call succeeded (minor version 42), and a
	// ui.data.result's PieceReply (minor version 44).
	Result json.RawMessage `json:"result,omitempty"`
	// Piece is the piece a ui.data frame asks for (minor version 44); its Params are PieceParams.
	Piece string `json:"piece,omitempty"`
}

// LoginEnd is how a login ended. State is done (the account is signed in), failed or cancelled.
// For a failed login Code and Message say why, as the management API's login error does: Code
// is same_account when the sign-in is for an account core already has, and different_account
// when it is not for the account being signed in again.
type LoginEnd struct {
	State   string `json:"state"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

type Login struct {
	// Method is one of the login methods the extension's describe lists.
	Method string `json:"method"`
	// Input holds what the user entered when starting the login, by the method's input names
	// (for an api_key login, the key).
	Input map[string]string `json:"input,omitempty"`
}

type Account struct {
	ID         string          `json:"id"`
	Settings   json.RawMessage `json:"settings,omitempty"`
	Credential *Credential     `json:"credential,omitempty"`
	// ProxyURL is the proxy every upstream request of the call goes through (minor version 11):
	// an http, https, socks5 or socks5h URL (ParseProxyURL). Empty: no proxy. Its user name and
	// password are secret.
	ProxyURL string `json:"proxy_url,omitempty"`
	// Headers are extra HTTP headers every upstream request of the call carries (minor version
	// 12), set over the extension's own headers of the same names. Values of headers whose names
	// are about authentication are secret. A header with an empty value (minor version 40) is
	// removed from every upstream request of the call instead, whoever set it.
	Headers map[string]string `json:"headers,omitempty"`
	// Timeouts bounds how long an upstream request waits for response headers, gaps between
	// raw body bytes or completion (minor version 22). Nil fields use core's defaults; 0 turns a
	// limit off.
	Timeouts *Timeouts `json:"timeouts,omitempty"`
}

// Zero turns a limit off.
type Timeouts struct {
	HeaderMS *int64 `json:"header_ms,omitempty"`
	IdleMS   *int64 `json:"idle_ms,omitempty"`
	TotalMS  *int64 `json:"total_ms,omitempty"`
}

// ParseProxyURL parses an account's ProxyURL: an http, https, socks5 or socks5h URL with a
// host and nothing after it but an optional "/". Its error never quotes the URL, which may
// hold a password.
func ParseProxyURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return nil, errors.New("is not a valid URL")
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, errors.New("must use http://, https://, socks5:// or socks5h://")
	}
	if u.Hostname() == "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("must be scheme://[user:password@]host[:port], with nothing after the port")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, errors.New("has a port that is not a number from 1 to 65535")
		}
	}
	return u, nil
}

// Credential kinds core knows. Extensions may use other kinds; core stores them as they are.
const (
	// CredentialAPIKey is a static key in APIKey. Core never refreshes it.
	CredentialAPIKey = "api_key"
	// CredentialOAuth is an OAuth grant: AccessToken, usually RefreshToken and ExpiresAt.
	CredentialOAuth = "oauth"
)

// Credential is the secret a call uses. Every string in it, except Kind, is treated as secret:
// core removes each from what a call sends back, so keep non-secret values out of it.
type Credential struct {
	Kind         string `json:"kind"`
	APIKey       string `json:"api_key,omitempty"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	// ExpiresAt is when AccessToken stops working, in Unix seconds; 0 means it does not
	// expire or the extension does not know.
	ExpiresAt int64 `json:"expires_at,omitempty"`
	// RefreshAt is when core should renew the credential, in Unix seconds. 0: 5 minutes
	// before ExpiresAt.
	RefreshAt int64 `json:"refresh_at,omitempty"`
	// Data holds anything else the provider needs, as a JSON object (an ID token, a
	// service-account key, an account ID). Core stores and passes it on without reading it.
	Data json.RawMessage `json:"data,omitempty"`
}

type Info struct {
	ID       string `json:"id"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
	// ProtocolMinor is the minor version of Protocol the extension implements; 0 when absent.
	ProtocolMinor int      `json:"protocol_minor,omitempty"`
	Operations    []string `json:"operations"`
	// NativeParser says the extension takes native-only generate calls (Call.NativeOnly,
	// minor version 27): it parses a request's items, tools and origin from its native body
	// itself with the format parsers of this version (format.ParserVersion). Core sends
	// native-only calls only when it equals core's own version; 0 or absent: the extension does
	// not parse.
	NativeParser int `json:"native_parser,omitempty"`
	// LoginMethods are the ways login can add an account; present when Operations includes
	// login.
	LoginMethods []LoginMethod `json:"login_methods,omitempty"`
	// Commands are the names of the commands the program runs (minor version 45); present when
	// Operations includes command.
	Commands []string `json:"commands,omitempty"`
	// Catalogue names where core's model catalogue finds the metadata and prices of the
	// extension's models (minor version 47); nil: nowhere.
	Catalogue *Catalogue `json:"catalogue,omitempty"`
	// PayloadChannel is the protocol name payload rules match the extension's calls by (minor
	// version 47); empty: the last part of its ID.
	PayloadChannel string `json:"payload_channel,omitempty"`
	// ModelLists are the native formats of client model lists the extension writes (minor
	// version 47), such as codex.models: core sends a client's request for one to the first
	// account of an extension that lists its format.
	ModelLists []string `json:"model_lists,omitempty"`
	// KeepsLiteOutput says a Responses-lite turn the extension serves keeps the output of its
	// final event as the extension sent it (minor version 47); otherwise core fills an empty
	// output from the turn's finished items.
	KeepsLiteOutput bool `json:"keeps_lite_output,omitempty"`
	// HeadersWithReply says the upstream may send its response headers only with the first part of a
	// streamed reply, after the model has thought (minor version 74): core then waits longer for
	// them before it tries another account.
	HeadersWithReply bool `json:"headers_with_reply,omitempty"`
	// Credential says which values of the extension's credentials are not secret and what its
	// upstream's keys start with (minor version 54); nil: every value is secret and no key has a
	// public prefix.
	Credential *CredentialShape `json:"credential,omitempty"`
	// EndpointFormats are the native formats of the endpoint calls the extension serves (minor
	// version 59), such as openai.images.generations: core sends an endpoint call only to
	// accounts of extensions that list its format, or that list none.
	EndpointFormats []string `json:"endpoint_formats,omitempty"`
	// KeyEndpointFormats are those of EndpointFormats that only an account with an API key
	// serves (minor version 76): core sends such a call past the provider's sign-ins.
	KeyEndpointFormats []string `json:"key_endpoint_formats,omitempty"`
}

// CredentialShape is what a provider declares about its credentials (minor version 54).
type CredentialShape struct {
	// Public names top-level members of a credential's data whose values are not secret, such as
	// an account ID or a base URL. Only a string, number, boolean or null value becomes public; an
	// object or array stays secret, and so does a value whose name is secret (SecretName) unless it
	// is an absolute URL. A public absolute URL keeps its user name, password and secret query or
	// fragment values of 8 bytes or more secret. A name that is empty, longer than MaxIdentityKey
	// bytes, or api_key, access_token or refresh_token declares nothing.
	Public []string `json:"public,omitempty"`
	// KeyPrefixes are the public prefixes of the keys and tokens the provider's upstream issues,
	// such as "sk-proj-": a piece of a secret counts only when it holds a byte after the longest
	// prefix the secret starts with, and only when at least 16 bytes follow that prefix. A prefix
	// that is empty, longer than 32 bytes or holds a byte other than an ASCII letter, a digit,
	// "-", "_" or "." declares nothing.
	KeyPrefixes []string `json:"key_prefixes,omitempty"`
	// TokenPrefixes are the public prefixes of the tokens of a sign-in that a person may have stored
	// as an api_key credential (minor version 68), such as "sk-ant-oat" for Claude's setup tokens: core
	// reads a stored api_key credential whose key starts with one as the oauth credential a login
	// would have stored for that token (the token as access_token, nothing to renew). The stored
	// credential is not changed, and one with data (a key bound to an address) stays a key. A
	// prefix that is empty, longer than 32 bytes or holds a byte other than an ASCII letter, a
	// digit, "-", "_" or "." declares nothing.
	TokenPrefixes []string `json:"token_prefixes,omitempty"`
}

// Catalogue names models.dev providers (minor version 47) by their keys in
// https://models.dev/api.json.
type Catalogue struct {
	// Providers are searched in order for an account's models.
	Providers []string `json:"providers,omitempty"`
	// When replaces Providers for an account whose settings hold a member: the first entry
	// whose Setting is a top-level member of the account's settings, other than null, wins.
	When []CatalogueWhen `json:"when,omitempty"`
	// Any says the extension's accounts may serve any provider's models: core searches every
	// provider its catalogue keeps, and prices none of them.
	Any bool `json:"any,omitempty"`
}

type CatalogueWhen struct {
	Setting   string   `json:"setting"`
	Providers []string `json:"providers"`
}

const (
	// LoginAPIKey: the user enters a key; the extension checks it and returns a credential.
	LoginAPIKey = "api_key"
	// LoginBrowser: the user opens a URL and signs in; the extension gets the result on its own
	// callback or as a pasted redirect URL (OAuth authorization code with PKCE, RFC 7636).
	LoginBrowser = "browser"
	// LoginDevice: the user enters a code on another device while the extension polls (OAuth
	// device authorization grant, RFC 8628).
	LoginDevice = "device"
)

// The kinds of access a login method gives (LoginMethod.Access): AccessSubscription is a
// plan the person pays for by the month, AccessKey a key whose use is paid per request.
const (
	AccessSubscription = "subscription"
	AccessKey          = "key"
)

// ValidAccess reports whether access is one of the kinds of access a login method may declare.
func ValidAccess(access string) bool {
	return access == AccessSubscription || access == AccessKey
}

type LoginMethod struct {
	// Method names it in a login call. Kind says how it works.
	Method string       `json:"method"`
	Kind   string       `json:"kind"`
	Label  string       `json:"label,omitempty"`
	Inputs []LoginInput `json:"inputs,omitempty"`
	// Access says whether the account the method adds is a subscription or a pay-per-use key
	// (minor version 67), whichever way the person enters it: a token pasted like a key can
	// still be a subscription's. Empty: the method does not say.
	Access string `json:"access,omitempty"`
	// File, when set, says the method also takes a credential file (minor version 47).
	File *LoginFile `json:"file,omitempty"`
	// About says, for people, what the method is for and how it differs from the extension's
	// other methods, in one or two sentences (minor version 71). Empty: the method does not say.
	About string `json:"about,omitempty"`
	// More marks a method most people never need, such as one for a setup they already have
	// elsewhere (minor version 71): the panel lists it under the other ways to add an account.
	More bool `json:"more,omitempty"`
}

// LoginFile is how a login method takes a credential file: core reads the file with a
// login_file call, then logs in with the method.
type LoginFile struct {
	// Import names the management route that takes the file: "vertex" is POST /vertex/import.
	Import string `json:"import"`
	// Input is the method's input that gets the file's content.
	Input string `json:"input"`
	// Options are the method's other inputs, taken from the route's form fields or query
	// parameters of the same names.
	Options []string `json:"options,omitempty"`
}

// FileAccount answers a login_file call: the account a login with the file adds.
type FileAccount struct {
	// ID is the account's ID. When an account by that ID belongs to the extension, core calls
	// login_file again with that account and, unless the extension refuses it, signs it in again.
	ID string `json:"id"`
	// Settings are a new account's settings; they never hold a secret.
	Settings json.RawMessage `json:"settings,omitempty"`
	// Label names a new account for people.
	Label string `json:"label,omitempty"`
	// Reply holds what core's reply to the import adds, by name; not secret.
	Reply map[string]string `json:"reply,omitempty"`
	// AuthCode is the code of core's reply when the login is refused (an error with code auth):
	// a 400 whose message starts with the code's words. Empty: the login's own error.
	AuthCode string `json:"auth_code,omitempty"`
}

type LoginInput struct {
	Name  string `json:"name"`
	Label string `json:"label,omitempty"`
	// Secret marks a value that must be hidden as it is typed and never shown again.
	Secret   bool `json:"secret,omitempty"`
	Optional bool `json:"optional,omitempty"`
}

const (
	PromptBrowser = "browser"
	PromptDevice  = "device"
	PromptInput   = "input"
)

type Prompt struct {
	// Kind is browser (open URL), device (open VerificationURI and enter UserCode) or input
	// (enter Inputs).
	Kind    string `json:"kind"`
	Message string `json:"message,omitempty"`
	URL     string `json:"url,omitempty"`
	// For device prompts (RFC 8628 section 3.2).
	UserCode                string `json:"user_code,omitempty"`
	VerificationURI         string `json:"verification_uri,omitempty"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	// ExpiresIn is how long the prompt stays valid, in seconds.
	ExpiresIn int64 `json:"expires_in,omitempty"`
	// Inputs the user may send back with login.input.
	Inputs []LoginInput `json:"inputs,omitempty"`
}

type Grant struct {
	Credential *Credential `json:"credential"`
	// Settings supplies non-secret defaults for a new account (minor version 9). Explicit
	// caller properties win; a login to an existing account adds only the settings it lacks.
	Settings json.RawMessage `json:"settings,omitempty"`
	// Label names the account for people, for example the e-mail address it belongs to. Not
	// secret; login only.
	Label string `json:"label,omitempty"`
	// Identity names the upstream account the credential signs in to, by the fields the
	// provider knows it by (for example "email", "account_id", "organization_id") (minor
	// version 5). Not secret; login only. At most MaxIdentityFields fields.
	Identity map[string]string `json:"identity,omitempty"`
}

const (
	MaxIdentityFields = 16
	MaxIdentityKey    = 64
	MaxIdentityValue  = 512
)

// MaxGrantSettings bounds a login grant's encoded settings object to 8 KiB.
const MaxGrantSettings = MaxIdentityFields * MaxIdentityValue

// ModelList sources (ModelList.From, minor version 18; ModelListFromCatalogue is core's
// model catalogue in merged lists).
const (
	ModelListFromAccount   = "account"
	ModelListFromCatalogue = "catalogue"
	ModelListFromExtension = "extension"
)

type ModelList struct {
	// Models are the account's models, by the names its upstream knows them by. Empty when the
	// extension has no list for the account (it serves whatever model a client names).
	Models []Model `json:"models"`
	// OwnedBy names who provides the account's models, for a model list's owned_by: for models
	// the account's configuration names itself, and for those in Models that name none.
	OwnedBy string `json:"owned_by,omitempty"`
	// From says where the list came from (minor version 18): "account" (read from the provider
	// using the account's credential), "extension" (the extension's built-in list), or omitted.
	From string `json:"from,omitempty"`
	// NativeFormat names the model list format of the upstream that a client's requests in that
	// API reach untranslated (minor version 53): NativeModelsAnthropic when Anthropic Messages
	// requests pass through. Core then answers such a client's model list only from each model's
	// Native entry, building nothing of that format from the other fields.
	NativeFormat string `json:"native_format,omitempty"`
}

// Only ID is required; every other field is shown where a client's model list has a place for it.
type Model struct {
	ID string `json:"id"`
	// Name is the model's resource name in Gemini's model list (for example
	// "models/gemini-2.5-pro"); default ID.
	Name        string `json:"name,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	// Created is when the model was released, in Unix seconds.
	Created int64  `json:"created,omitempty"`
	OwnedBy string `json:"owned_by,omitempty"`
	// ContextLength is the model's context window in tokens, and MaxCompletionTokens its
	// longest reply.
	ContextLength       int `json:"context_length,omitempty"`
	MaxCompletionTokens int `json:"max_completion_tokens,omitempty"`
	// InputTokenLimit and OutputTokenLimit are Gemini's names for the same limits, where the
	// provider gives them apart; Gemini lists fall back to ContextLength and
	// MaxCompletionTokens.
	InputTokenLimit  int `json:"input_token_limit,omitempty"`
	OutputTokenLimit int `json:"output_token_limit,omitempty"`
	// GenerationMethods, InputModalities and OutputModalities are as Gemini's model list
	// names them (generateContent; TEXT, IMAGE, ...).
	GenerationMethods []string `json:"generation_methods,omitempty"`
	InputModalities   []string `json:"input_modalities,omitempty"`
	OutputModalities  []string `json:"output_modalities,omitempty"`
	// Capabilities is what the model supports and when it was deprecated (minor version 24).
	Capabilities *ModelCapabilities `json:"capabilities,omitempty"`
	// Native is the model's entry as the upstream's own model list gives it (minor version 53).
	// Core answers a client that asks for a model list in Native.Format from it.
	Native *NativeModel `json:"native,omitempty"`
}

// NativeModelsAnthropic is the format of an entry of Anthropic's model list (GET /v1/models).
const NativeModelsAnthropic = "anthropic.models"

// NativeModelsCodex is the format of an entry of the Codex backend's model list (GET /models
// with a client_version), the model catalog the Codex CLI reads.
const NativeModelsCodex = "codex.models"

// MaxNativeModel is the size of the largest NativeModelsAnthropic entry core keeps, in bytes.
const MaxNativeModel = 16 << 10

// MaxNativeModelCodex is the size of the largest NativeModelsCodex entry core keeps, in bytes. A
// Codex entry carries the model's system prompt.
const MaxNativeModelCodex = 256 << 10

// NativeModel is one entry of an upstream's model list in that list's own format; Entry is a JSON
// object.
type NativeModel struct {
	Format string          `json:"format"`
	Entry  json.RawMessage `json:"entry"`
}

// Valid reports whether core keeps the entry: its format is NativeModelsAnthropic or
// NativeModelsCodex and Entry is a JSON object within that format's size limit (MaxNativeModel or
// MaxNativeModelCodex).
func (n *NativeModel) Valid() bool {
	if n == nil {
		return false
	}
	var limit int
	switch n.Format {
	case NativeModelsAnthropic:
		limit = MaxNativeModel
	case NativeModelsCodex:
		limit = MaxNativeModelCodex
	default:
		return false
	}
	if len(n.Entry) > limit {
		return false
	}
	var entry map[string]json.RawMessage
	return json.Unmarshal(n.Entry, &entry) == nil && entry != nil
}

type ModelCapabilities struct {
	Tools            bool     `json:"tools"`
	StructuredOutput bool     `json:"structured_output"`
	Vision           bool     `json:"vision"`
	PDF              bool     `json:"pdf"`
	Reasoning        bool     `json:"reasoning"`
	ReasoningLevels  []string `json:"reasoning_levels,omitempty"`
	// DeprecatedAt is when the model was deprecated, in Unix seconds; 0 when not deprecated.
	DeprecatedAt int64 `json:"deprecated_at,omitempty"`
}

type CheckResult struct {
	// Detail says what was checked, for people. Not secret.
	Detail string `json:"detail,omitempty"`
}

type Quota = llm.Quota

const MaxQuotaLimits = 1000

// PlanTiers are the values of Quota.PlanTier, highest first: a subscription by its monthly price
// in US dollars, "api" for pay-per-use keys, and "free".
var PlanTiers = []string{"500", "200", "api", "100", "80", "50", "30", "20", "15", "10", "8", "5", "3", "free"}

type QuotaLimit = llm.QuotaLimit

type QuotaReset = llm.QuotaReset

const (
	MaxQuotaResets    = 100
	MaxResetIDBytes   = 256
	MaxResetMessage   = 300
	minResetRequestID = 8
	maxResetRequestID = 64
)

const (
	ResetUsed        = "used"
	ResetAlreadyUsed = "already_used"
	ResetNotNeeded   = "not_needed"
	ResetUnavailable = "unavailable"
)

// ResetUse is what a use_reset call spends (minor version 57). RequestID is the idempotency key
// the extension sends to the provider: the same RequestID again never spends a second reset.
type ResetUse struct {
	ID        string `json:"id"`
	RequestID string `json:"request_id"`
}

// ResetResult answers a use_reset call (minor version 57). Outcome is one of ResetUsed,
// ResetAlreadyUsed, ResetNotNeeded and ResetUnavailable.
type ResetResult struct {
	Outcome string `json:"outcome"`
	Message string `json:"message,omitempty"`
}

func ValidResetOutcome(outcome string) bool {
	switch outcome {
	case ResetUsed, ResetAlreadyUsed, ResetNotNeeded, ResetUnavailable:
		return true
	}
	return false
}

// NewResetRequestID returns a new random request ID for a use_reset call: a UUID version 4.
func NewResetRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func ValidResetRequestID(id string) bool {
	if len(id) < minResetRequestID || len(id) > maxResetRequestID {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// Diagnostic is what a captured call reports about its upstream exchanges (minor version 13),
// for core's request log. Secrets are removed from it before it is sent.
type Diagnostic struct {
	// Upstream holds the call's exchanges in the order their requests were sent: at most
	// MaxDiagnosticExchanges, the first and the last when the call made more.
	Upstream        []UpstreamExchange `json:"upstream,omitempty"`
	UpstreamLeftOut int                `json:"upstream_left_out,omitempty"`
}

const MaxDiagnosticExchanges = 2

// Bounds on a captured body: one longer than CapturedHead+CapturedEnd bytes keeps its first
// CapturedHead bytes in Body and its last CapturedEnd bytes in BodyEnd.
const (
	CapturedHead = 32 << 10
	CapturedEnd  = 96 << 10
)

// CapturedHeaderBytes bounds the header lines of one captured request or response: each line
// counts its name, its value and 3 bytes (the ": " and the line end). Lines are taken in name
// order; one that does not fit is left out and counted in HeadersLeftOut.
const CapturedHeaderBytes = 16 << 10

type UpstreamExchange struct {
	Request UpstreamRequest `json:"request"`
	// Response is absent when none came; Error then says why.
	Response *UpstreamResponse `json:"response,omitempty"`
	Error    string            `json:"error,omitempty"`
}

type UpstreamRequest struct {
	// TimeMs is when it was sent, in Unix milliseconds.
	TimeMs int64  `json:"time_ms,omitempty"`
	Method string `json:"method"`
	// URL is the whole URL, without user name and password, secret query values redacted.
	URL            string              `json:"url"`
	Headers        map[string][]string `json:"headers,omitempty"`
	HeadersLeftOut int                 `json:"headers_left_out,omitempty"`
	CapturedBody
}

type UpstreamResponse struct {
	// TimeMs is when its headers arrived, in Unix milliseconds.
	TimeMs         int64               `json:"time_ms,omitempty"`
	Status         int                 `json:"status"`
	Headers        map[string][]string `json:"headers,omitempty"`
	HeadersLeftOut int                 `json:"headers_left_out,omitempty"`
	CapturedBody
}

type CapturedBody struct {
	// Body is all of the body, or its first CapturedHead bytes when it is longer than
	// CapturedHead+CapturedEnd.
	Body string `json:"body,omitempty"`
	// BodyEnd is the body's last CapturedEnd bytes when Body holds only its start.
	BodyEnd string `json:"body_end,omitempty"`
	// BodySize is the body's full length in bytes; for a response, as much as had been read.
	BodySize int64 `json:"body_size,omitempty"`
	// BodyStopped is true when the body was not read to its end (minor version 17): the reader
	// stopped, a read failed, or the frame was sent first.
	BodyStopped bool `json:"body_stopped,omitempty"`
}

type Reply struct {
	llm.Event
	Info       *Info        `json:"info,omitempty"`
	Prompt     *Prompt      `json:"prompt,omitempty"`
	Grant      *Grant       `json:"grant,omitempty"`
	Models     *ModelList   `json:"models,omitempty"`
	Check      *CheckResult `json:"check,omitempty"`
	File       *FileAccount `json:"file,omitempty"`
	Quota      *Quota       `json:"quota,omitempty"`
	Diagnostic *Diagnostic  `json:"diagnostic,omitempty"`
	// ResetResult is a reset.result's answer (minor version 57).
	ResetResult *ResetResult `json:"reset_result,omitempty"`
	// Upload is how far the request's body has gone upstream, on an alive frame (minor version 75).
	Upload *Upload `json:"upload,omitempty"`
}

// Upload counts the bytes of one upstream request body as they are sent, so compressed when the
// body is. Sent equals Size once all of it has gone out.
type Upload struct {
	Sent int64 `json:"sent"`
	Size int64 `json:"size"`
}

// ErrFrameTooLarge is returned for a frame longer than MaxFrame.
var ErrFrameTooLarge = errors.New("protocol: frame too large")

// WriteFrame writes v as one frame. It returns ErrFrameTooLarge, having written nothing, when v
// encodes to more than MaxFrame bytes.
func WriteFrame(w io.Writer, v any) error {
	switch c := v.(type) {
	case Call:
		if done, err := writeSplicedCall(w, &c); done {
			return err
		}
	case *Call:
		if c != nil {
			if done, err := writeSplicedCall(w, c); done {
				return err
			}
		}
	}
	buf := getBuffer()
	defer putBuffer(buf)
	buf.Write(make([]byte, 4))
	b, err := encodeFrame(buf, v)
	if err != nil {
		return err
	}
	n := len(b) - 4
	if n > MaxFrame {
		return ErrFrameTooLarge
	}
	binary.BigEndian.PutUint32(b, uint32(n))
	_, err = w.Write(b)
	return err
}

func encodeFrame(buf *bytes.Buffer, v any) ([]byte, error) {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	return b[:len(b)-1], nil
}

const spliceMin = 4 << 10

const objectsAroundNativeBody = 3

const maxPooled = 4 * MaxPiece

var spliceMark = []byte(`"` + rand.Text() + `"`)

var framePool = sync.Pool{New: func() any { return new(bytes.Buffer) }}

func getBuffer() *bytes.Buffer {
	b := framePool.Get().(*bytes.Buffer)
	b.Reset()
	return b
}

func putBuffer(b *bytes.Buffer) {
	if b.Cap() <= maxPooled {
		framePool.Put(b)
	}
}

func writeSplicedCall(w io.Writer, c *Call) (done bool, err error) {
	if c.Request == nil || c.Request.Native == nil || len(c.Request.Native.Body) < spliceMin {
		return false, nil
	}
	body := c.Request.Native.Body
	call, req, native := *c, *c.Request, *c.Request.Native
	native.Body = spliceMark
	req.Native = &native
	call.Request = &req
	head := getBuffer()
	defer putBuffer(head)
	frame, err := encodeFrame(head, call)
	if err != nil {
		return false, nil
	}
	at := bytes.Index(frame, spliceMark)
	if at < 0 || bytes.Contains(frame[at+len(spliceMark):], spliceMark) {
		return false, nil
	}
	out := getBuffer()
	defer putBuffer(out)
	out.Grow(4 + len(frame) + len(body))
	b := append(out.AvailableBuffer(), 0, 0, 0, 0)
	b = append(b, frame[:at]...)
	b, ok := jsonscan.AppendCompact(b, body, objectsAroundNativeBody)
	if !ok {
		return false, nil
	}
	b = append(b, frame[at+len(spliceMark):]...)
	n := len(b) - 4
	if n > MaxFrame {
		return true, ErrFrameTooLarge
	}
	binary.BigEndian.PutUint32(b, uint32(n))
	_, err = w.Write(b)
	return true, err
}

// ReadFrame reads one frame into v. It returns io.EOF only when the stream ends cleanly between
// frames.
func ReadFrame(r io.Reader, v any) error { return ReadFrameLimit(r, v, MaxFrame) }

// ReadFrameLimit reads one frame into v as ReadFrame does, and returns ErrFrameTooLarge without
// reading the frame's body when it is longer than limit bytes.
func ReadFrameLimit(r io.Reader, v any, limit int) error {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		if err == io.ErrUnexpectedEOF {
			return fmt.Errorf("protocol: truncated frame header: %w", err)
		}
		return err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n > MaxFrame || int64(n) > int64(limit) {
		return ErrFrameTooLarge
	}
	body, err := readBody(r, int(n))
	if err != nil {
		return fmt.Errorf("protocol: truncated frame: %w", err)
	}
	if c, ok := v.(*Call); ok && c != nil && len(body) >= spliceMin {
		return jsonscan.StdError(jsonscan.Unmarshal(body, c))
	}
	return json.Unmarshal(body, v)
}

const readChunk = 1 << 20

func readBody(r io.Reader, n int) ([]byte, error) {
	buf := make([]byte, chunkFor(0, n))
	for filled := 0; filled < n; {
		if filled == len(buf) {
			buf = growTo(buf, n)
		}
		m, err := io.ReadFull(r, buf[filled:])
		filled += m
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
	return buf, nil
}

func HandshakeLine(version int, socket string) string {
	return fmt.Sprintf("%s|%d|unix|%s\n", HandshakeMarker, version, socket)
}

func ParseHandshake(line string) (version int, network, address string, err error) {
	parts := strings.SplitN(strings.TrimRight(line, "\r\n"), "|", 4)
	if len(parts) != 4 || parts[0] != HandshakeMarker {
		return 0, "", "", fmt.Errorf("protocol: not a handshake line: %q", line)
	}
	version, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, "", "", fmt.Errorf("protocol: bad version in handshake line: %q", line)
	}
	if parts[2] != "unix" || parts[3] == "" {
		return 0, "", "", fmt.Errorf("protocol: unsupported network in handshake line: %q", line)
	}
	return version, parts[2], parts[3], nil
}

func ParseVersions(s string) ([]int, error) {
	var out []int
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		v, err := strconv.Atoi(f)
		if err != nil {
			return nil, fmt.Errorf("protocol: bad version %q", f)
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, errors.New("protocol: no versions")
	}
	return out, nil
}
