// Package sdk implements the extension side of the pluxy extension protocol for Go extensions:
// the handshake, framing, cancellation and shutdown. An extension supplies a Generate handler,
// Login and Refresh handlers if it signs in to accounts, a Session handler if it holds
// sessions, a Models handler if it lists its accounts' models, a Quota handler if it reads their
// quota, a Configure handler if it takes its package's settings, a Hooks map if it runs its
// package's hooks, Strategies and VirtualModels maps if it runs its package's routing strategies
// and virtual models, a Pieces map if it gives the data of its package's UI pieces, and calls Serve
// from main.
package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/sdk/format"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/protocol/nativeonly"
)

type Call struct {
	ID      string
	Account protocol.Account
	Request llm.Request
}

// Handler answers a generate call by writing events to out. It ends with out.Finish or by
// returning an error: an *llm.Error is sent as it is, any other error as code internal.
// ctx is cancelled when core cancels the call.
type Handler func(ctx context.Context, call Call, out *Stream) error

type LoginCall struct {
	ID string
	// Account is the account being signed in to: its ID and settings, never a credential.
	Account protocol.Account
	// Method is one of Extension.LoginMethods, by its Method.
	Method string
	Input  map[string]string
}

// LoginHandler signs in to an account and returns its credential. It may prompt the user and
// wait for their input through s. ctx is cancelled when core cancels the login. An *llm.Error
// is sent as it is (code auth when the user or provider refused), any other error as code
// internal. An error is retryable only when the request never reached the provider: use
// TrackSend to tell. A 5xx answer, and a request that failed after it was sent, are not.
type LoginHandler func(ctx context.Context, call LoginCall, s *LoginSession) (*protocol.Grant, error)

type RefreshCall struct {
	ID      string
	Account protocol.Account
	// Reason is why core renews the credential: protocol.RefreshScheduled, RefreshExpiry,
	// RefreshRejected or RefreshManual. Empty from a core below minor version 56.
	Reason string
}

// RefreshHandler renews a credential and returns the new one, whole: core replaces the stored
// credential with it. A refusal of the grant itself (for example OAuth invalid_grant) is code
// auth with scope credential and not retryable: the account then needs a new login. Any other
// failure is retryable only when the request never reached the token endpoint (use TrackSend to
// tell), or when the endpoint rate limited it (429). A 5xx answer, and a request that failed after
// it was sent, are not retryable: the endpoint may have run the request.
type RefreshHandler func(ctx context.Context, call RefreshCall) (*protocol.Credential, error)

type LeaseCall struct {
	ID string
	// Account holds the stored credential, whole.
	Account protocol.Account
}

// LeaseHandler returns a lease of call.Account's credential (protocol minor version 52): a
// credential of the same kind that every other operation can make calls with, built only from the
// fields calls need (CallOnly builds one), never with a refresh token, a refresh_at, or anything
// else that renews or re-creates the sign-in. It answers without reaching the provider, unless the
// provider can mint a token for calls (a service account's access token); it never starts a
// sign-in or spends a refresh token. A credential that cannot be leased is code unsupported with
// scope credential; a failed mint is reported as RefreshHandler's failures are. The SDK refuses a
// lease that protocol.LeaseProblem finds fault with, as code internal.
type LeaseHandler func(ctx context.Context, call LeaseCall) (*protocol.Credential, error)

type UseResetCall struct {
	ID      string
	Account protocol.Account
	Reset   protocol.ResetUse
}

// UseResetHandler spends the banked reset call.Reset names on call.Account (protocol minor
// version 57), with call.Reset.RequestID as the provider's idempotency key: the same request ID
// again never spends a second reset. Return the outcome the provider reported; an outcome that
// is not one of protocol.ResetUsed, ResetAlreadyUsed, ResetNotNeeded and ResetUnavailable is sent
// as code internal. An *llm.Error is sent as it is, any other error as code internal; an error
// after the request was sent means the outcome is unknown and must not be retried by the handler.
type UseResetHandler func(ctx context.Context, call UseResetCall) (protocol.ResetResult, error)

type ModelsCall struct {
	ID      string
	Account protocol.Account
}

// ModelsHandler lists the models an account serves, by their upstream names, and who provides
// them (protocol minor version 3). Return an empty list for an account the extension has no
// list for. An *llm.Error is sent as it is, any other error as code internal.
type ModelsHandler func(ctx context.Context, call ModelsCall) (*protocol.ModelList, error)

type LoginFileCall struct {
	ID string
	// Account is the extension's account whose ID the file's account has, with its settings and
	// its credential's kind only, when core asks again about an account that exists; nil before.
	Account *protocol.Account
	// Method is one of Extension.LoginMethods whose File is set.
	Method string
	// Input holds the file's content under the method's File.Input, and the options a person gave
	// by their names.
	Input map[string]string
}

// LoginFileHandler reads a credential file for a login method that takes one (protocol minor
// version 47), without signing in or reaching the network, and returns the account a login with
// it adds. Refuse a file with code invalid_request: its ProviderCode is the code of core's reply,
// and a Status of 409 makes it a conflict. An *llm.Error is sent as it is, any other error as
// code internal.
type LoginFileHandler func(ctx context.Context, call LoginFileCall) (*protocol.FileAccount, error)

type CheckCall struct {
	ID      string
	Account protocol.Account
}

// CheckHandler checks whether an account works without generating anything (protocol minor
// version 4): at most one upstream call, and only one that costs the account nothing, such as its
// model list or the provider's token check. Return the result for an account that works and an
// *llm.Error for one that does not: code auth for a refused key, unavailable for an upstream that
// cannot be reached, upstream for an upstream failure, and unsupported for an account that cannot
// be checked without a generation. Any other error is sent as code internal.
type CheckHandler func(ctx context.Context, call CheckCall) (*protocol.CheckResult, error)

type QuotaCall struct {
	ID      string
	Account protocol.Account
}

// QuotaHandler reads what an account's plan allows and how much of it is used, from the
// provider's own usage endpoint, as the provider's own client does (protocol minor version 5).
// An account that has no quota to report (for example an API key on a provider with no usage
// endpoint) is code unsupported with scope credential. An *llm.Error is sent as it is, any other
// error as code internal.
type QuotaHandler func(ctx context.Context, call QuotaCall) (*protocol.Quota, error)

type SessionCall struct {
	ID      string
	Account protocol.Account
	// Format is the kind of session (protocol.SessionOpenAIResponses).
	Format string
}

// SessionHandler opens a session and returns what answers its turns. It may connect to the
// upstream now or at the first turn. ctx lasts as long as the session. Returning an error
// refuses the session: an *llm.Error is sent as it is (code unsupported with scope credential
// for an account that takes no sessions: core then sends its requests as generate calls), any
// other error as code internal.
type SessionHandler func(ctx context.Context, call SessionCall) (Session, error)

// Session answers the turns of one session, one at a time.
type Session interface {
	// Turn answers one turn as a Handler answers a generate call. call.Account is the
	// session's account, with the newest credential core holds. ctx is cancelled when core
	// cancels the turn, which also ends the session.
	Turn(ctx context.Context, call Call, out *Stream) error
	// Interrupt passes the client's control message for the running turn upstream. It is
	// called from another goroutine while Turn runs, from the turn's first event on, once for
	// each session.interrupt that arrives before the turn's terminal event has been written, in
	// the order core sent them; an interrupt that arrives with no turn running is ignored. Once
	// Turn has returned the SDK takes no more interrupts for that turn: those still waiting target
	// a response that has ended and are dropped, and only a call already taken may still start.
	// The next turn and Close wait up to 10 seconds for a call in progress; past that the SDK ends
	// the session and calls Close while the call runs, so Close must make Interrupt return.
	// Interrupts wait for the call before them; more than 16 MiB of them waiting ends the
	// session.
	Interrupt(raw json.RawMessage)
	// Close ends the session, once, after the last turn has returned: close the upstream
	// connection here.
	Close()
}

type Extension struct {
	ID       string
	Version  string
	Generate Handler
	// LoginMethods are the ways Login can sign in; required with Login.
	LoginMethods []protocol.LoginMethod
	Login        LoginHandler
	Refresh      RefreshHandler
	// Lease, when set, answers lease calls (protocol minor version 52).
	Lease LeaseHandler
	// UseReset, when set, spends a banked reset (protocol minor version 57).
	UseReset UseResetHandler
	// Session, when set, holds sessions (protocol minor version 1).
	Session SessionHandler
	// CountTokens, when set, counts a request's input tokens (protocol minor version 2). It
	// answers as Generate does, with out.Start and then out.Finish whose usage holds
	// InputTokens (the count) and Raw (the upstream's count reply); an account that cannot
	// count returns code unsupported with scope credential, retryable.
	CountTokens Handler
	// Models, when set, lists an account's models (protocol minor version 3).
	Models ModelsHandler
	// LoginFile, when set, reads the credential files of the login methods whose File is set
	// (protocol minor version 47).
	LoginFile LoginFileHandler
	// Catalogue, PayloadChannel, ModelLists and KeepsLiteOutput are reported in describe
	// (protocol minor version 47), as protocol.Info says.
	Catalogue       *protocol.Catalogue
	PayloadChannel  string
	ModelLists      []string
	KeepsLiteOutput bool
	// HeadersWithReply is reported in describe (protocol.Info).
	HeadersWithReply bool
	// Credential, reported in describe (protocol minor version 54), names the members of the
	// extension's credential data that are not secret and the public prefixes of its upstream's
	// keys. The SDK's own redaction of a call's credential, UpstreamText, LoginText and NewRedactor
	// follow it as core does; nil: every value is secret and no key has a public prefix.
	Credential *protocol.CredentialShape
	// EndpointFormats, reported in describe (protocol minor version 59), are the native formats
	// of the endpoint calls Endpoint serves; empty: core sends it every endpoint call.
	EndpointFormats []string
	// KeyEndpointFormats, reported in describe (protocol minor version 76), are those of
	// EndpointFormats that only an account with an API key serves.
	KeyEndpointFormats []string
	// StoredResponses reports whether an account continues a stored OpenAI response. A Responses
	// request, compaction or input token count that names previous_response_id reaches Generate,
	// CountTokens or Endpoint only for an account it reports true for; for any other the SDK
	// answers openairesponses.PreviousResponseNotKept, a retryable error scoped to the credential,
	// so routing tries another account and a client no account can serve is told to resend its
	// whole conversation. Nil: no account does.
	StoredResponses func(protocol.Account) bool
	// SendsNative lists the native formats whose generate requests Generate sends upstream as
	// they came, reading none of Request.Items, Tools or Origin. For a native-only call in one of
	// them the SDK leaves those three unparsed, so the handler gets them empty.
	SendsNative []string
	// Check, when set, checks an account without generating anything (protocol minor version
	// 4). Core calls it when it starts, and when a reload or a login adds or changes an account.
	Check CheckHandler
	// Quota, when set, reads an account's quota (protocol minor version 5). Login, when set,
	// should also report each grant's Identity (minor version 5).
	Quota QuotaHandler
	// Endpoint, when set, serves endpoint calls (protocol minor version 7): client requests to a
	// provider endpoint beyond generation, named by call.Request.Native.Format (such as
	// llm.FormatOpenAIResponsesCompact). It answers with out.StartBody (or out.StartReply, which
	// also sets the reply's status and Content-Disposition), out.Body for each piece
	// of the reply's body, and out.Finish; an account or endpoint it does not serve returns code
	// unsupported with scope credential, retryable.
	Endpoint Handler
	// Configure, when set, takes the package's settings (protocol minor version 39): one JSON
	// object by the names of the manifest's config schema, with defaults filled in and the values
	// the schema marks writeOnly included, which are secret. Core calls it once when the program
	// starts, before any call but describe, and again with all of the settings each time they
	// change, one call at a time, in order. An error from the first call refuses the program: core
	// reports its message and does not use the program. An error from a later call is logged, and
	// closes the connection that carries the settings: core then restarts the program, which gets
	// the settings again in its first call. ctx ends when that connection closes, as it does when
	// core stops the program or a new version replaces it. HostFrom(ctx) returns the connection's
	// Host; its calls fail with code unavailable in the first call, which runs before core has
	// attach.ready.
	Configure func(ctx context.Context, settings json.RawMessage) error
	// Hooks, when not empty, runs the hooks the package's manifest declares in contributes.hooks
	// (protocol minor version 41), by their ids. Core opens hook connections to the program and
	// sends calls over them one at a time; a call for an id not in Hooks closes its connection.
	Hooks map[string]HookHandler
	// Strategies, when not empty, runs the routing strategies the package's manifest declares in
	// contributes.routing.strategies (protocol minor version 44), by their ids. Core sends route
	// calls on the hook connections, one at a time with the hooks' calls. A call for an id not in
	// Strategies is answered with an error, and the connection stays open.
	Strategies map[string]StrategyHandler
	// VirtualModels, when not empty, runs the routers of the virtual models the package's manifest
	// declares in contributes.routing.models (protocol minor version 44), by their ids, and is
	// served as Strategies is.
	VirtualModels map[string]VirtualModelHandler
	// Events, when set, receives the events core publishes of the types the package lists in
	// contributes.events (protocol minor version 42): one call at a time, in the order core sent
	// them, on a goroutine of its own, so a handler that waits on a host call (HostFrom(ctx)) does
	// not stop the attach connection from reading. At most 1024 events wait for the handler; core
	// sends more only while the handler is slow, and the SDK drops those that do not fit and adds
	// their number to the Lost of the next event it queues. ctx ends when the attach connection
	// closes. A panic in the handler is logged, and the next event is delivered.
	Events func(ctx context.Context, ev protocol.Event)
	// Attached, when set, runs once, on a goroutine of its own, after the SDK has sent
	// attach.ready (protocol minor version 42), for reads at startup and for background loops;
	// host calls work from then on. ctx ends when the attach connection closes, as it does when
	// core stops the program or a new version replaces it. A panic is logged.
	Attached func(ctx context.Context, h *Host)
	// Pieces, when not empty, gives the data of the pieces the package's manifest declares in
	// contributes.pieces with source program (protocol minor version 44), by their ids. Core asks
	// for a piece's data with a ui.data frame on the attach connection, and the SDK runs its
	// handler on a goroutine of its own, so several run at once and none stops the connection from
	// reading. It answers with the data and the shape data.PieceShape() names; a piece not in
	// Pieces is answered with code llm.CodeNotFound, and a handler that returns an error or panics
	// with that error (an *llm.Error as it is, any other with code llm.CodeInternal and its text).
	Pieces map[string]PieceHandler
	// Commands, when not empty, runs the commands the package's manifest declares in
	// contributes.commands (protocol minor version 46), by their names. Core opens one connection
	// for each run; a call for a name not in Commands is answered with an unsupported error.
	Commands map[string]CommandHandler
}

func (ext Extension) attaches() bool {
	return ext.Configure != nil || ext.Events != nil || ext.Attached != nil || len(ext.Pieces) > 0
}

func (ext Extension) operations() []string {
	var ops []string
	if ext.Generate != nil {
		ops = append(ops, protocol.OpGenerate)
	}
	if ext.Login != nil {
		ops = append(ops, protocol.OpLogin)
	}
	if ext.Refresh != nil {
		ops = append(ops, protocol.OpRefresh)
	}
	if ext.Lease != nil {
		ops = append(ops, protocol.OpLease)
	}
	if ext.UseReset != nil {
		ops = append(ops, protocol.OpUseReset)
	}
	if ext.Session != nil {
		ops = append(ops, protocol.OpSession)
	}
	if ext.CountTokens != nil {
		ops = append(ops, protocol.OpCountTokens)
	}
	if ext.Quota != nil {
		ops = append(ops, protocol.OpQuota)
	}
	if ext.Models != nil {
		ops = append(ops, protocol.OpModels)
	}
	if ext.Check != nil {
		ops = append(ops, protocol.OpCheck)
	}
	if ext.LoginFile != nil {
		ops = append(ops, protocol.OpLoginFile)
	}
	if ext.Endpoint != nil {
		ops = append(ops, protocol.OpEndpoint)
	}
	if ext.attaches() {
		ops = append(ops, protocol.OpAttach)
	}
	if len(ext.Hooks) > 0 || ext.routes() {
		ops = append(ops, protocol.OpHook)
	}
	if ext.routes() {
		ops = append(ops, protocol.OpRoute)
	}
	if len(ext.Commands) > 0 {
		ops = append(ops, protocol.OpCommand)
	}
	return ops
}

// ServePackage runs a packaged extension with the ID and version from pluxy-extension.json
// in the working directory core sets for the program.
func ServePackage(ext Extension) error {
	b, err := private.ReadFile("pluxy-extension.json")
	if err != nil {
		return err
	}
	var m struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("pluxy-extension.json: %w", err)
	}
	if m.ID == "" || m.Version == "" {
		return errors.New("pluxy-extension.json needs an id and version")
	}
	ext.ID, ext.Version = m.ID, m.Version
	return Serve(ext)
}

// Serve runs the extension until core closes its stdin. It returns an error when the program was
// not started by pluxy, the protocol versions do not match, or the socket cannot be served.
func Serve(ext Extension) error {
	credentialShape.Store(ext.Credential)
	return serve(ext, os.Stdin, os.Stdout)
}

func serve(ext Extension, stdin io.Reader, stdout io.Writer) error {
	offered := os.Getenv(protocol.EnvProtocolVersions)
	if offered == "" {
		return errors.New("this program is a pluxy extension; pluxy starts it")
	}
	versions, err := protocol.ParseVersions(offered)
	if err != nil {
		return err
	}
	if !slices.Contains(versions, protocol.Version) {
		return fmt.Errorf("core offers protocol versions %v; this extension speaks %d", versions, protocol.Version)
	}
	socket := os.Getenv(protocol.EnvSocket)
	if socket == "" {
		return fmt.Errorf("%s is not set", protocol.EnvSocket)
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	s := &server{ext: ext, conns: map[net.Conn]*callState{}}
	if _, err := io.WriteString(stdout, protocol.HandshakeLine(protocol.Version, socket)); err != nil {
		ln.Close()
		return err
	}
	go func() {
		_, _ = io.Copy(io.Discard, stdin)
		ln.Close()
	}()
	for {
		accepted, err := ln.Accept()
		if err != nil {
			break
		}
		conn := recheckReads(accepted)
		if !s.track(conn) {
			conn.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(conn)
		}()
	}
	s.shutdown()
	s.wg.Wait()
	return nil
}

const shutdownGrace = time.Second

type server struct {
	ext   Extension
	wg    sync.WaitGroup
	mu    sync.Mutex
	conns map[net.Conn]*callState
	done  bool
}

type callState struct{ cancel context.CancelFunc }

func (s *server) track(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return false
	}
	s.conns[conn] = nil
	return true
}

func (s *server) shutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = true
	for conn, st := range s.conns {
		if st == nil {
			conn.Close()
			continue
		}
		st.cancel()
		_ = conn.SetDeadline(time.Now().Add(shutdownGrace))
	}
}

func (s *server) handle(conn net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		conn.Close()
	}()
	var call protocol.Call
	if err := protocol.ReadFrame(conn, &call); err != nil {
		return
	}
	if call.Op != protocol.OpDescribe {
		if err := refuseUpstream(call); err != nil {
			_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: err}})
			return
		}
	}
	switch call.Op {
	case protocol.OpDescribe:
		_ = protocol.WriteFrame(conn, protocol.Reply{
			Event: llm.Event{Type: protocol.TypeDescribeResult},
			Info: &protocol.Info{
				ID: s.ext.ID, Version: s.ext.Version, Protocol: protocol.Version, ProtocolMinor: protocol.Minor,
				Operations: s.ext.operations(), LoginMethods: s.ext.LoginMethods, NativeParser: format.ParserVersion,
				Commands: s.ext.commandNames(), Catalogue: s.ext.Catalogue, PayloadChannel: s.ext.PayloadChannel,
				ModelLists: s.ext.ModelLists, KeepsLiteOutput: s.ext.KeepsLiteOutput, HeadersWithReply: s.ext.HeadersWithReply, Credential: s.ext.Credential,
				EndpointFormats: s.ext.EndpointFormats, KeyEndpointFormats: s.ext.KeyEndpointFormats,
			},
		})
	case protocol.OpGenerate:
		s.generate(conn, call, s.ext.Generate, "this extension does not generate")
	case protocol.OpCountTokens:
		s.generate(conn, call, s.ext.CountTokens, "this extension does not count tokens")
	case protocol.OpEndpoint:
		s.generate(conn, call, s.ext.Endpoint, "this extension serves no endpoints")
	case protocol.OpLogin:
		s.login(conn, call)
	case protocol.OpRefresh:
		s.refresh(conn, call)
	case protocol.OpLease:
		s.lease(conn, call)
	case protocol.OpUseReset:
		s.useReset(conn, call)
	case protocol.OpSession:
		s.session(conn, call)
	case protocol.OpModels:
		s.models(conn, call)
	case protocol.OpCheck:
		s.check(conn, call)
	case protocol.OpLoginFile:
		s.loginFile(conn, call)
	case protocol.OpQuota:
		s.quota(conn, call)
	case protocol.OpAttach:
		s.attach(conn, call)
	case protocol.OpCommand:
		s.command(conn, call)
	case protocol.OpHook:
		if len(s.ext.Hooks) == 0 && !s.ext.routes() {
			unknownOp(conn, call.Op)
			return
		}
		s.hook(conn)
	default:
		unknownOp(conn, call.Op)
	}
}

func unknownOp(conn net.Conn, op string) {
	_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{
		Code: llm.CodeUnsupported, Message: fmt.Sprintf("unknown operation %q", op), Scope: llm.ScopeRequest,
	}}})
}

const endedCallGrace = 150 * time.Millisecond

func (s *server) generate(conn net.Conn, call protocol.Call, h Handler, none string) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	ctx, capture := withUpstreamInfo(ctx, call)
	red := newRedaction(s.secretCredential(call.Account))
	ctx = withRedaction(ctx, red)

	out := &Stream{w: conn, capture: capture, red: red, rawParts: call.RawParts}
	returned := ctx.Done()
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		if out.ending.Load() {
			select {
			case <-returned:
			case <-time.After(endedCallGrace):
			}
		}
		cancel()
	}()

	if call.Alive {
		out.startAlive()
		sink := &aliveSink{}
		sink.set(out)
		defer sink.set(nil)
		ctx = withAlive(ctx, sink)
	}
	c := Call{ID: call.ID}
	if call.Account != nil {
		c.Account = *call.Account
	}
	if call.Request != nil {
		c.Request = *call.Request
	}
	var err error
	if h == nil {
		err = &llm.Error{Code: llm.CodeUnsupported, Message: none, Scope: llm.ScopeRequest}
	} else if !s.continuesStored(c) {
		err = openairesponses.PreviousResponseNotKept()
	} else if call.NativeOnly && !s.sendsNative(c.Request) {
		if perr := nativeonly.Parse(&c.Request); perr != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: "the request's native body does not parse: " + perr.Error()}
		} else {
			err = runHandler(ctx, h, c, out)
		}
	} else {
		err = runHandler(ctx, h, c, out)
	}
	if out.ended() {
		return
	}
	if err == nil {
		err = &llm.Error{Code: llm.CodeInternal, Message: "the extension returned without finishing the reply"}
	}
	err = previousNotHere(c, err)
	_ = out.send(llm.Event{Type: llm.EventError, Error: out.retrySafeTimeout(ctx, asError(ctx, err))})
}

func (s *server) session(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	ctx, _ = withUpstreamInfo(ctx, call)
	sessionRed := newRedaction(s.secretCredential(call.Account))
	ctx = withRedaction(ctx, sessionRed)
	refuse := func(err error) {
		_ = protocol.WriteFrame(conn, protocol.Reply{Event: errorEvent(ctx, retrySafeTimeout(ctx, asError(ctx, err)))})
	}
	if s.ext.Session == nil {
		refuse(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeRequest, Message: "this extension holds no sessions"})
		return
	}
	grace := interruptGrace
	open := &openTurn{}
	turns := make(chan *sessionTurn, 1)
	go func() {
		defer cancel()
		for {
			var f protocol.Call
			if err := protocol.ReadFrame(conn, &f); err != nil {
				return
			}
			switch f.Type {
			case protocol.TypeSessionTurn:
				t, ok := open.accept(f)
				if !ok {
					return
				}
				select {
				case turns <- t:
				case <-ctx.Done():
					return
				}
			case protocol.TypeSessionInterrupt:
				if t := open.current(); t != nil && !t.queue(f.Raw) {
					return
				}
			default:
				return
			}
		}
	}()

	sink := &aliveSink{}
	ctx = withAlive(ctx, sink)
	sc := SessionCall{ID: call.ID}
	if call.Account != nil {
		sc.Account = *call.Account
	}
	if call.Session != nil {
		sc.Format = call.Session.Format
	}
	sess, err := openSession(ctx, s.ext.Session, sc)
	if err != nil {
		refuse(err)
		return
	}
	defer sess.Close()
	if err := protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeSessionReady}}); err != nil {
		return
	}

	for {
		var t *sessionTurn
		select {
		case <-ctx.Done():
			return
		case t = <-turns:
		}
		f := t.frame
		c := Call{ID: call.ID}
		if f.Account != nil {
			c.Account = *f.Account
		}
		if f.Request != nil {
			c.Request = *f.Request
		}
		red := sessionRed.fork(s.secretCredential(f.Account))
		out := &Stream{w: conn, red: red, turn: t, rawParts: f.RawParts}
		if err := refuseUpstream(f); err != nil {
			close(t.returned)
			if out.send(llm.Event{Type: llm.EventError, Error: err}) != nil {
				return
			}
			continue
		}
		turnCtx, capture := withUpstreamInfo(ctx, f)
		turnCtx = withRedaction(turnCtx, red)
		out.capture = capture
		if f.Alive {
			out.startAlive()
			sink.set(out)
		}
		stop := deliverInterrupts(ctx, cancel, grace, sess, t)
		err := runTurn(turnCtx, sess, c, out)
		stop()
		sink.set(nil)
		if out.isBroken() {
			return
		}
		if !out.done() {
			if err == nil {
				err = &llm.Error{Code: llm.CodeInternal, Message: "the extension returned without finishing the turn"}
			}
			if out.send(llm.Event{Type: llm.EventError, Error: out.retrySafeTimeout(turnCtx, asError(turnCtx, err))}) != nil {
				return
			}
		}
		select {
		case <-t.written:
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
	}
}

const (
	maxWaitingInterrupt = 16 << 20
	interruptCost       = 64
)

type sessionTurn struct {
	frame    protocol.Call
	open     *openTurn
	began    chan struct{}
	written  chan struct{}
	returned chan struct{}
	begun    bool
	finished bool

	mu      sync.Mutex
	waiting []json.RawMessage
	size    int
	wake    chan struct{}

	calling chan struct{}
	over    atomic.Bool
}

func (t *sessionTurn) writing(ev llm.Event) {
	if !t.begun {
		t.begun = true
		close(t.began)
	}
	if ev.Terminal() {
		t.open.terminalStarted(t)
	}
}

func (t *sessionTurn) terminalWritten() {
	if t.finished {
		return
	}
	t.finished = true
	t.open.terminalWritten(t)
	close(t.written)
}

func (t *sessionTurn) queue(raw json.RawMessage) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	cost := len(raw) + interruptCost
	if t.size+cost > maxWaitingInterrupt {
		return false
	}
	t.waiting = append(t.waiting, raw)
	t.size += cost
	select {
	case t.wake <- struct{}{}:
	default:
	}
	return true
}

func (t *sessionTurn) take() (json.RawMessage, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.waiting) == 0 {
		return nil, false
	}
	raw := t.waiting[0]
	t.waiting[0] = nil
	t.waiting = t.waiting[1:]
	t.size -= len(raw) + interruptCost
	return raw, true
}

type openTurn struct {
	mu      sync.Mutex
	running *sessionTurn
	writing bool
	next    *sessionTurn
}

func (o *openTurn) accept(f protocol.Call) (*sessionTurn, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	t := &sessionTurn{frame: f, open: o, began: make(chan struct{}), written: make(chan struct{}), returned: make(chan struct{}),
		wake: make(chan struct{}, 1), calling: make(chan struct{}, 1)}
	switch {
	case o.running == nil:
		o.running = t
	case o.writing && o.next == nil:
		o.next = t
	default:
		return nil, false
	}
	return t, true
}

func (o *openTurn) current() *sessionTurn {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.next != nil {
		return o.next
	}
	return o.running
}

func (o *openTurn) terminalStarted(t *sessionTurn) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.running == t {
		o.writing = true
	}
}

func (o *openTurn) terminalWritten(t *sessionTurn) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.running == t {
		o.running, o.next, o.writing = o.next, nil, false
	}
}

var interruptGrace = 10 * time.Second

func deliverInterrupts(ctx context.Context, endSession context.CancelFunc, grace time.Duration, sess Session, t *sessionTurn) (stop func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-t.began:
		case <-t.returned:
			return
		case <-ctx.Done():
			return
		}
		for {
			raw, ok := t.take()
			if !ok {
				select {
				case <-t.wake:
					continue
				case <-t.returned:
					return
				case <-ctx.Done():
					return
				}
			}
			t.calling <- struct{}{}
			if t.over.Load() || ctx.Err() != nil {
				<-t.calling
				return
			}
			sess.Interrupt(raw)
			<-t.calling
		}
	}()
	return func() {
		t.over.Store(true)
		outlasted := time.NewTimer(grace)
		defer outlasted.Stop()
		select {
		case t.calling <- struct{}{}:
			<-t.calling
		case <-outlasted.C:
			endSession()
		case <-ctx.Done():
		}
		close(t.returned)
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
}

func openSession(ctx context.Context, h SessionHandler, c SessionCall) (sess Session, err error) {
	defer func() {
		if r := recover(); r != nil {
			sess, err = nil, &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	sess, err = h(ctx, c)
	if err == nil && sess == nil {
		err = &llm.Error{Code: llm.CodeInternal, Message: "the session handler returned no session"}
	}
	return sess, err
}

func runTurn(ctx context.Context, sess Session, c Call, out *Stream) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return sess.Turn(ctx, c, out)
}

func previousNotHere(c Call, err error) error {
	var e *llm.Error
	n := c.Request.Native
	if n == nil || !errors.As(err, &e) || e.Code == llm.CodeUnsupported || openairesponses.PreviousResponseID(n.Body) == "" || !openairesponses.NamesPreviousResponse(e) {
		return err
	}
	e.Code, e.Scope, e.Retryable = llm.CodeUnsupported, llm.ScopeCredential, true
	return e
}

func (s *server) continuesStored(c Call) bool {
	n := c.Request.Native
	if n == nil {
		return true
	}
	switch n.Format {
	case llm.FormatOpenAIResponses, llm.FormatOpenAIResponsesCompact, llm.FormatOpenAIResponsesInputTokens:
	default:
		return true
	}
	if openairesponses.PreviousResponseID(n.Body) == "" {
		return true
	}
	return s.ext.StoredResponses != nil && s.ext.StoredResponses(c.Account)
}

func (s *server) sendsNative(req llm.Request) bool {
	return req.Native != nil && slices.Contains(s.ext.SendsNative, req.Native.Format)
}

func (s *server) secretCredential(a *protocol.Account) *protocol.Credential {
	if a == nil {
		return nil
	}
	return s.ext.Credential.WithoutPublic(a.Credential)
}

func asError(ctx context.Context, err error) *llm.Error {
	var le *llm.Error
	if errors.As(err, &le) {
		return le
	}
	code := llm.CodeInternal
	if ctx.Err() != nil {
		code = llm.CodeCancelled
	}
	return &llm.Error{Code: code, Message: err.Error()}
}

func (s *server) begin(conn net.Conn) (ctx context.Context, cancel context.CancelFunc, ok bool) {
	ctx, cancel = context.WithCancel(context.Background())
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		cancel()
		return nil, nil, false
	}
	s.conns[conn] = &callState{cancel: cancel}
	return ctx, cancel, true
}

func (s *server) login(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	ctx, _ = withUpstreamInfo(ctx, call)
	ctx = withRedaction(ctx, newRedaction(nil))
	sess := &LoginSession{inputs: make(chan map[string]string, 1), w: conn, ended: make(chan protocol.LoginEnd, 1), closed: make(chan struct{})}
	go func() {
		defer cancel()
		defer close(sess.closed)
		for {
			var f protocol.Call
			if err := protocol.ReadFrame(conn, &f); err != nil {
				return
			}
			if f.Type == protocol.TypeLoginEnd && f.LoginEnd != nil {
				select {
				case sess.ended <- *f.LoginEnd:
				default:
				}
				continue
			}
			if f.Type != protocol.TypeLoginInput {
				continue
			}
			select {
			case sess.inputs <- f.Input:
			case <-ctx.Done():
				return
			}
		}
	}()
	c := LoginCall{ID: call.ID}
	if call.Account != nil {
		c.Account = *call.Account
		c.Account.Credential = nil
	}
	if call.Login != nil {
		c.Method, c.Input = call.Login.Method, call.Login.Input
	}
	var grant *protocol.Grant
	var err error
	switch {
	case s.ext.Login == nil:
		err = &llm.Error{Code: llm.CodeUnsupported, Message: "this extension does not log in", Scope: llm.ScopeRequest}
	case !slices.ContainsFunc(s.ext.LoginMethods, func(m protocol.LoginMethod) bool { return m.Method == c.Method }):
		err = &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("unknown login method %q", c.Method), Scope: llm.ScopeRequest}
	default:
		grant, err = runLogin(ctx, s.ext.Login, c, sess)
	}
	if err == nil && (grant == nil || grant.Credential == nil || grant.Credential.Kind == "") {
		err = &llm.Error{Code: llm.CodeInternal, Message: "the extension's login returned no credential"}
	}
	if err != nil {
		ev := errorEvent(ctx, err)
		_ = sess.write(protocol.Reply{Event: ev})
		sess.failLogin(ev.Error)
		return
	}
	_ = sess.write(protocol.Reply{Event: llm.Event{Type: protocol.TypeLoginDone}, Grant: grant})
	sess.finish()
}

func runLogin(ctx context.Context, h LoginHandler, c LoginCall, s *LoginSession) (g *protocol.Grant, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return h(ctx, c, s)
}

func (s *server) refresh(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	ctx, _ = withUpstreamInfo(ctx, call)
	ctx = withRedaction(ctx, newRedaction(s.secretCredential(call.Account)))
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		cancel()
	}()
	c := RefreshCall{ID: call.ID, Reason: call.RefreshReason}
	if call.Account != nil {
		c.Account = *call.Account
	}
	var cred *protocol.Credential
	var err error
	if s.ext.Refresh == nil {
		err = &llm.Error{Code: llm.CodeUnsupported, Message: "this extension does not refresh credentials", Scope: llm.ScopeRequest}
	} else {
		cred, err = runRefresh(ctx, s.ext.Refresh, c)
	}
	if err == nil && (cred == nil || cred.Kind == "") {
		err = &llm.Error{Code: llm.CodeInternal, Message: "the extension's refresh returned no credential"}
	}
	reply := protocol.Reply{Event: llm.Event{Type: protocol.TypeRefreshDone}, Grant: &protocol.Grant{Credential: cred}}
	if err != nil {
		reply = protocol.Reply{Event: errorEvent(ctx, err)}
	}
	writeResult(conn, reply)
}

func (s *server) lease(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	ctx, _ = withUpstreamInfo(ctx, call)
	ctx = withRedaction(ctx, newRedaction(s.secretCredential(call.Account)))
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		cancel()
	}()
	c := LeaseCall{ID: call.ID}
	if call.Account != nil {
		c.Account = *call.Account
	}
	var cred *protocol.Credential
	var err error
	if s.ext.Lease == nil {
		err = &llm.Error{Code: llm.CodeUnsupported, Message: "this extension does not lease credentials", Scope: llm.ScopeRequest}
	} else {
		cred, err = runLease(ctx, s.ext.Lease, c)
	}
	if err == nil {
		if problem := protocol.LeaseProblem(c.Account.Credential, cred); problem != "" {
			err = &llm.Error{Code: llm.CodeInternal, Message: "the extension's lease " + problem}
		}
	}
	reply := protocol.Reply{Event: llm.Event{Type: protocol.TypeLeaseDone}, Grant: &protocol.Grant{Credential: cred}}
	if err != nil {
		reply = protocol.Reply{Event: errorEvent(ctx, err)}
	}
	writeResult(conn, reply)
}

func (s *server) useReset(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	ctx, _ = withUpstreamInfo(ctx, call)
	ctx = withRedaction(ctx, newRedaction(s.secretCredential(call.Account)))
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		cancel()
	}()
	c := UseResetCall{ID: call.ID}
	if call.Account != nil {
		c.Account = *call.Account
	}
	if call.Reset != nil {
		c.Reset = *call.Reset
	}
	var res protocol.ResetResult
	var err error
	switch {
	case s.ext.UseReset == nil:
		err = &llm.Error{Code: llm.CodeUnsupported, Message: "this extension does not use resets", Scope: llm.ScopeRequest}
	case call.Reset == nil || call.Reset.ID == "" || !protocol.ValidResetRequestID(call.Reset.RequestID):
		err = &llm.Error{Code: llm.CodeInvalidRequest, Message: "the use_reset call has no reset id or a bad request id", Scope: llm.ScopeRequest}
	default:
		res, err = runUseReset(ctx, s.ext.UseReset, c)
	}
	if err == nil && !protocol.ValidResetOutcome(res.Outcome) {
		err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension's reset outcome %q is not one of used, already_used, not_needed and unavailable", res.Outcome)}
	}
	reply := protocol.Reply{Event: llm.Event{Type: protocol.TypeResetResult}, ResetResult: &res}
	if err != nil {
		reply = protocol.Reply{Event: errorEvent(ctx, err)}
	}
	writeResult(conn, reply)
}

func runUseReset(ctx context.Context, h UseResetHandler, c UseResetCall) (res protocol.ResetResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return h(ctx, c)
}

func runLease(ctx context.Context, h LeaseHandler, c LeaseCall) (cred *protocol.Credential, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return h(ctx, c)
}

func (s *server) models(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	ctx, _ = withUpstreamInfo(ctx, call)
	ctx = withRedaction(ctx, newRedaction(s.secretCredential(call.Account)))
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		cancel()
	}()
	c := ModelsCall{ID: call.ID}
	if call.Account != nil {
		c.Account = *call.Account
	}
	var list *protocol.ModelList
	var err error
	if s.ext.Models == nil {
		err = &llm.Error{Code: llm.CodeUnsupported, Message: "this extension does not list models", Scope: llm.ScopeRequest}
	} else {
		list, err = runModels(ctx, s.ext.Models, c)
	}
	if err == nil && list == nil {
		list = &protocol.ModelList{}
	}
	if err == nil && list.Models == nil {
		list.Models = []protocol.Model{}
	}
	reply := protocol.Reply{Event: llm.Event{Type: protocol.TypeModelsResult}, Models: list}
	if err != nil {
		reply = protocol.Reply{Event: errorEvent(ctx, err)}
	}
	writeResult(conn, reply)
}

func (s *server) check(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	ctx, _ = withUpstreamInfo(ctx, call)
	ctx = withRedaction(ctx, newRedaction(s.secretCredential(call.Account)))
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		cancel()
	}()
	c := CheckCall{ID: call.ID}
	if call.Account != nil {
		c.Account = *call.Account
	}
	var res *protocol.CheckResult
	var err error
	if s.ext.Check == nil {
		err = &llm.Error{Code: llm.CodeUnsupported, Message: "this extension does not check accounts", Scope: llm.ScopeRequest}
	} else {
		res, err = runCheck(ctx, s.ext.Check, c)
	}
	if err == nil && res == nil {
		res = &protocol.CheckResult{}
	}
	reply := protocol.Reply{Event: llm.Event{Type: protocol.TypeCheckResult}, Check: res}
	if err != nil {
		reply = protocol.Reply{Event: errorEvent(ctx, err)}
	}
	writeResult(conn, reply)
}

func (s *server) loginFile(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		cancel()
	}()
	c := LoginFileCall{ID: call.ID, Account: call.Account}
	if call.Login != nil {
		c.Method, c.Input = call.Login.Method, call.Login.Input
	}
	var res *protocol.FileAccount
	var err error
	if s.ext.LoginFile == nil {
		err = &llm.Error{Code: llm.CodeUnsupported, Message: "this extension reads no credential files", Scope: llm.ScopeRequest}
	} else {
		res, err = runLoginFile(ctx, s.ext.LoginFile, c)
	}
	if err == nil && res == nil {
		err = &llm.Error{Code: llm.CodeInternal, Message: "the extension read the file into no account"}
	}
	reply := protocol.Reply{Event: llm.Event{Type: protocol.TypeLoginFileResult}, File: res}
	if err != nil {
		reply = protocol.Reply{Event: errorEvent(ctx, err)}
	}
	writeResult(conn, reply)
}

func runLoginFile(ctx context.Context, h LoginFileHandler, c LoginFileCall) (res *protocol.FileAccount, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return h(ctx, c)
}

func runCheck(ctx context.Context, h CheckHandler, c CheckCall) (res *protocol.CheckResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return h(ctx, c)
}

func (s *server) quota(conn net.Conn, call protocol.Call) {
	ctx, cancel, ok := s.begin(conn)
	if !ok {
		return
	}
	defer cancel()
	ctx, _ = withUpstreamInfo(ctx, call)
	ctx = withRedaction(ctx, newRedaction(s.secretCredential(call.Account)))
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		cancel()
	}()
	c := QuotaCall{ID: call.ID}
	if call.Account != nil {
		c.Account = *call.Account
	}
	var q *protocol.Quota
	var err error
	if s.ext.Quota == nil {
		err = &llm.Error{Code: llm.CodeUnsupported, Message: "this extension does not report quota", Scope: llm.ScopeRequest}
	} else {
		q, err = runQuota(ctx, s.ext.Quota, c)
	}
	if err == nil && q == nil {
		err = &llm.Error{Code: llm.CodeInternal, Message: "the extension reported no quota"}
	}
	if err == nil && q.Limits == nil {
		q.Limits = []protocol.QuotaLimit{}
	}
	reply := protocol.Reply{Event: llm.Event{Type: protocol.TypeQuotaResult}, Quota: q}
	if err != nil {
		reply = protocol.Reply{Event: errorEvent(ctx, err)}
	}
	writeResult(conn, reply)
}

func runQuota(ctx context.Context, h QuotaHandler, c QuotaCall) (q *protocol.Quota, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return h(ctx, c)
}

func runModels(ctx context.Context, h ModelsHandler, c ModelsCall) (list *protocol.ModelList, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return h(ctx, c)
}

func runRefresh(ctx context.Context, h RefreshHandler, c RefreshCall) (cred *protocol.Credential, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return h(ctx, c)
}

type LoginSession struct {
	inputs   chan map[string]string
	mu       sync.Mutex
	w        io.Writer
	broken   bool
	tooLarge *llm.Error
	ended    chan protocol.LoginEnd
	closed   chan struct{}
	onEnd    []func(*protocol.LoginEnd)
}

const loginEndWait = 10 * time.Second

// OnEnd registers f to run once the login is over: with how core says it ended once core has
// decided on the grant, or with nil when core sent no outcome (an older core or no answer in time); a login that
// ended on an error before a grant gets that error as the outcome. A login with a hook keeps its connection to core open
// after login.done until then, so the hook can still tell the person the outcome. Hooks run in
// the order registered, on the goroutine that serves the login.
func (s *LoginSession) OnEnd(f func(*protocol.LoginEnd)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onEnd = append(s.onEnd, f)
}

func (s *LoginSession) finish() {
	s.mu.Lock()
	hooks := s.onEnd
	s.mu.Unlock()
	if len(hooks) == 0 {
		return
	}
	var end *protocol.LoginEnd
	timer := time.NewTimer(loginEndWait)
	defer timer.Stop()
	select {
	case e := <-s.ended:
		end = &e
	case <-s.closed:
		select {
		case e := <-s.ended:
			end = &e
		default:
		}
	case <-timer.C:
	}
	for _, f := range hooks {
		f(end)
	}
}

func (s *LoginSession) failLogin(e *llm.Error) {
	s.mu.Lock()
	hooks := s.onEnd
	s.onEnd = nil
	s.mu.Unlock()
	end := &protocol.LoginEnd{State: "failed", Code: e.Code, Message: LoginText(e.Message)}
	if e.Code == llm.CodeCancelled {
		end.State = "cancelled"
	}
	for _, f := range hooks {
		f(end)
	}
}

// Prompt tells the user what to do next. A later prompt replaces an earlier one.
func (s *LoginSession) Prompt(p protocol.Prompt) error {
	return s.write(protocol.Reply{Event: llm.Event{Type: protocol.TypeLoginPrompt}, Prompt: &p})
}

// Input waits for what the user enters in answer to a prompt that has Inputs. It returns
// ctx's error when ctx ends first.
func (s *LoginSession) Input(ctx context.Context) (map[string]string, error) {
	select {
	case in := <-s.inputs:
		return in, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *LoginSession) write(r protocol.Reply) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.broken:
		return errors.New("sdk: connection to core is closed")
	case s.tooLarge != nil:
		return s.tooLarge
	}
	err := protocol.WriteFrame(s.w, r)
	if errors.Is(err, protocol.ErrFrameTooLarge) {
		s.tooLarge = tooLarge(r, "frame")
		err = protocol.WriteFrame(s.w, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: s.tooLarge}})
		if err == nil {
			return s.tooLarge
		}
	}
	if err != nil {
		s.broken = true
	}
	return err
}

func runHandler(ctx context.Context, h Handler, c Call, out *Stream) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	return h(ctx, c, out)
}

// Stream writes the events of one reply. Its methods return an error when the event would break
// the protocol's ordering rules or the connection to core is gone; the handler should then
// return.
type Stream struct {
	mu        sync.Mutex
	w         io.Writer
	seq       llm.Sequence
	broken    bool
	alive     bool
	began     bool
	heard     bool
	last      time.Time
	uploadAt  time.Time
	uploading bool
	capture   *captureLog
	red       *redaction
	body      *protocol.BodyRedactor
	bodyGen   int
	turn      *sessionTurn
	rawParts  bool
	quota     *protocol.Quota
	quotaAt   time.Time
	ending    atomic.Bool
}

// Quota reports the serving account's quota as this reply showed it, such as from the upstream's
// rate-limit headers (protocol minor version 51). The SDK sends it on the reply's next
// response.start, finish or error event, including the error a handler returns. A later call before
// that event adds to the report: its limits replace those of the same ID, and its plan fields, when
// set, the report's. Report only the limits the reply showed, with the IDs and labels the
// extension's quota operation gives them: core replaces those limits in its last reading of the
// account and keeps the others. Call it as soon as the upstream shows the quota, such as when its
// headers arrive, before reading the body: the SDK sends the time of the first call since the last
// report as account_quota_at, and core keeps a quota block that started after that time.
func (s *Stream) Quota(q *protocol.Quota) {
	if q == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.quota == nil {
		s.quotaAt = time.Now()
	}
	s.quota = addQuota(s.quota, q)
}

func addQuota(held, q *protocol.Quota) *protocol.Quota {
	out := protocol.Quota{Limits: []protocol.QuotaLimit{}}
	if held != nil {
		out = *held
		out.Limits = slices.Clone(held.Limits)
	}
	if q.Plan != "" {
		out.Plan = q.Plan
	}
	if q.PlanTier != "" {
		out.PlanTier = q.PlanTier
	}
	if q.PlanEndsAt != 0 {
		out.PlanEndsAt = q.PlanEndsAt
	}
	for _, l := range q.Limits {
		if i := slices.IndexFunc(out.Limits, func(o protocol.QuotaLimit) bool { return o.ID == l.ID }); i >= 0 {
			out.Limits[i] = l
		} else {
			out.Limits = append(out.Limits, l)
		}
	}
	return &out
}

func (s *Stream) Send(ev llm.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.seq.Check(ev); err != nil {
		return fmt.Errorf("sdk: %w", err)
	}
	return s.write(ev)
}

func (s *Stream) send(ev llm.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.seq.Check(ev); err != nil {
		return err
	}
	return s.write(ev)
}

func (s *Stream) ended() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.broken || s.seq.Done()
}

func retrySafeTimeout(ctx context.Context, e *llm.Error) *llm.Error {
	record := timeoutRecordFrom(ctx)
	if e == nil || e.Code == llm.CodeCancelled {
		return e
	}
	if record.lostAnswer() && e.Code == llm.CodeUnavailable && !e.Retryable && e.ProviderCode == "" {
		lost := *e
		lost.ProviderCode = llm.ProviderConnectionLost
		lost.Message = llm.ConnectionLostWhy + strings.TrimPrefix(e.Message, "upstream unreachable: ")
		return &lost
	}
	if !record.wasCut() {
		return e
	}
	marked := *e
	marked.Code, marked.Status, marked.Scope, marked.Retryable = llm.CodeExtensionTimeout, http.StatusGatewayTimeout, llm.ScopeEndpoint, true
	marked.ProviderCode = ""
	return &marked
}

func (s *Stream) retrySafeTimeout(ctx context.Context, e *llm.Error) *llm.Error {
	s.mu.Lock()
	began := s.began
	s.mu.Unlock()
	if began {
		return e
	}
	return retrySafeTimeout(ctx, e)
}

func (s *Stream) isBroken() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.broken
}

func (s *Stream) done() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq.Done()
}

func (s *Stream) write(ev llm.Event) error {
	if s.broken {
		return errors.New("sdk: connection to core is closed")
	}
	if ev.Terminal() {
		s.ending.Store(true)
	}
	if s.turn != nil {
		s.turn.writing(ev)
		if ev.Terminal() {
			defer s.turn.terminalWritten()
		}
	}
	if ev.Type == llm.EventFinish && s.body != nil {
		if rest := s.redactBody("") + s.body.Flush(); rest != "" {
			raw, err := json.Marshal(rest)
			if err != nil {
				return err
			}
			if err := s.writeFrame(protocol.Reply{Event: s.red.event(llm.Event{Type: llm.EventNative, Raw: raw})}); err != nil {
				return err
			}
		}
	}
	if ev.Terminal() && s.capture != nil {
		if d := s.capture.take(); d != nil {
			if err := s.writeFrame(protocol.Reply{Event: llm.Event{Type: protocol.TypeDiagnostic}, Diagnostic: d}); err != nil {
				return err
			}
		}
	}
	if s.quota != nil && ev.AccountQuota == nil && (ev.Type == llm.EventResponseStart || ev.Terminal()) {
		ev.AccountQuota, ev.AccountQuotaAt, s.quota = s.quota, s.quotaAt.UnixMilli(), nil
	}
	now := aliveClock()
	if err := s.writeEvent(s.red.event(ev)); err != nil {
		return err
	}
	s.last = now
	s.began = s.began || ev.Type != llm.EventError
	s.heard = true
	return nil
}

func (s *Stream) writeFrame(reply protocol.Reply) error {
	err := protocol.WriteFrame(s.w, reply)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, protocol.ErrFrameTooLarge):
		return s.writeTooLarge(reply)
	default:
		s.broken = true
		return err
	}
}

func (s *Stream) writeTooLarge(reply protocol.Reply) error {
	noun := "event"
	if reply.Type == protocol.TypeDiagnostic {
		noun = "frame"
	}
	e := tooLarge(reply, noun)
	ev := llm.Event{Type: llm.EventError, Error: e}
	_ = s.seq.Check(ev)
	if err := s.write(ev); err != nil {
		return err
	}
	return e
}

func writeResult(w io.Writer, reply protocol.Reply) {
	if err := protocol.WriteFrame(w, reply); errors.Is(err, protocol.ErrFrameTooLarge) {
		_ = protocol.WriteFrame(w, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: tooLarge(reply, "frame")}})
	}
}

func tooLarge(reply protocol.Reply, noun string) *llm.Error {
	return &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension's %s %s takes %d bytes, over the %d-byte frame limit",
		reply.Type, noun, frameSize(reply), protocol.MaxFrame)}
}

type byteCount int

func (n *byteCount) Write(p []byte) (int, error) {
	*n += byteCount(len(p))
	return len(p), nil
}

func frameSize(v any) int {
	var n byteCount
	enc := json.NewEncoder(&n)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return int(n) - 1
}

func (s *Stream) Start(info llm.ResponseInfo) error {
	return s.Send(llm.Event{Type: llm.EventResponseStart, Response: &info})
}

func (s *Stream) StartItem(item llm.ItemStart) (int, error) {
	s.mu.Lock()
	i := s.seq.NextIndex()
	s.mu.Unlock()
	return i, s.Send(llm.Event{Type: llm.EventItemStart, Index: i, Item: &item})
}

func (s *Stream) Text(index int, delta string) error {
	return s.Send(llm.Event{Type: llm.EventTextDelta, Index: index, Delta: delta})
}

func (s *Stream) Reasoning(index int, delta string) error {
	return s.Send(llm.Event{Type: llm.EventReasoningDelta, Index: index, Delta: delta})
}

func (s *Stream) ToolInput(index int, delta string) error {
	return s.Send(llm.Event{Type: llm.EventToolInputDelta, Index: index, Delta: delta})
}

func (s *Stream) EndItem(index int) error {
	return s.Send(llm.Event{Type: llm.EventItemEnd, Index: index})
}

// StartBody starts the reply to an endpoint call: response.start with the reply's format (the
// call's endpoint format) and the body's content type. The body follows with Body.
func (s *Stream) StartBody(format, contentType string) error {
	return s.StartReply(format, llm.EndpointReply{ContentType: contentType})
}

// StartReply is StartBody with the reply's status and headers as well.
func (s *Stream) StartReply(format string, reply llm.EndpointReply) error {
	if !llm.EndpointReplyStatusOK(reply.Status) {
		return fmt.Errorf("sdk: endpoint reply status %d is not 200, 201, 202 or 204", reply.Status)
	}
	if len(reply.Headers) > 0 {
		lower := make(map[string]string, len(reply.Headers))
		for name, value := range reply.Headers {
			key := strings.ToLower(name)
			if _, set := lower[key]; !set || key == name {
				lower[key] = value
			}
		}
		reply.Headers = lower
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	return s.Start(llm.ResponseInfo{Format: format, Raw: raw})
}

// Body sends the next piece of an endpoint call's reply body, which is text: bytes that are not
// UTF-8 arrive as U+FFFD. A piece longer than protocol.MaxPiece goes as several.
func (s *Stream) Body(chunk string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		n := pieceLen(chunk, protocol.MaxPiece)
		if err := s.bodyPiece(chunk[:n]); err != nil {
			return err
		}
		chunk = chunk[n:]
		if len(chunk) == 0 {
			return nil
		}
	}
}

func (s *Stream) bodyPiece(chunk string) error {
	raw, err := json.Marshal(s.redactBody(chunk))
	if err != nil {
		return err
	}
	ev := llm.Event{Type: llm.EventNative, Raw: raw}
	if err := s.seq.Check(ev); err != nil {
		return fmt.Errorf("sdk: %w", err)
	}
	return s.write(ev)
}

func (s *Stream) redactBody(chunk string) string {
	r, gen := s.red.snapshot()
	lead := ""
	if s.body == nil || s.bodyGen != gen {
		if s.body != nil {
			lead = s.body.Flush()
		}
		s.body, s.bodyGen = r.Body(), gen
	}
	return lead + s.body.Write(chunk)
}

// BodyWriter returns a writer that sends what is written to it as body pieces (Body), each as
// soon as it is written, keeping a UTF-8 character that a write cuts in two for the next piece.
// Call its Close after the last write, before Finish, to send what it holds.
func (s *Stream) BodyWriter() *BodyWriter { return &BodyWriter{s: s} }

type BodyWriter struct {
	s    *Stream
	tail []byte
}

func (w *BodyWriter) Write(p []byte) (int, error) {
	b := append(w.tail, p...)
	cut := len(b)
	for i := len(b) - 1; i >= 0 && i >= len(b)-3; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				cut = i
			}
			break
		}
	}
	w.tail = append([]byte(nil), b[cut:]...)
	if cut > 0 {
		if err := w.s.Body(string(b[:cut])); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (w *BodyWriter) Close() error {
	if len(w.tail) == 0 {
		return nil
	}
	t := w.tail
	w.tail = nil
	return w.s.Body(string(t))
}

func (s *Stream) Finish(f llm.Finish, usage *llm.Usage) error {
	return s.Send(llm.Event{Type: llm.EventFinish, Finish: &f, Usage: usage})
}
