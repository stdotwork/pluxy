// Package conformance is the extension conformance kit, version 0. It starts a provider extension
// exactly as core does and checks it against the extension protocol: the handshake, streamed and
// unstreamed replies, that a tool result with media and an error flag and a tool choice naming the
// tools the model may call are accepted and the call still finishes, cancellation, a crash,
// shutdown and structured errors; for an extension that signs in to accounts, login, credential
// refresh and, when it lists lease, its leases; for one that lists models, its model list; and,
// when its fixture arranges a quiet upstream, its alive frames; for one that takes settings, its
// attach connection; and for a package that declares hooks, each hook: a representative call on a
// hook connection, an answer its phase and mode allow, and a second call on the same connection. A
// package whose manifest declares hooks or pieces and no provider is checked on its handshake,
// attach connection, hooks and pieces only, and needs no fixture. For a package that declares
// routing strategies or virtual models, each router: a representative route call on a hook
// connection, an answer made of what the call allows (an order of the accounts it was given, or one
// to eight model names and state within the limit) within its budget, and a second call on the same
// connection. For a package that declares pieces its program gives the data of, each piece's data,
// in its shape and limits, and a not_found answer for a piece it does not declare. The kit never
// calls use_reset, which spends something; it checks that an extension listing it reports protocol
// minor 57 or more and that the resets of its quota reading have distinct ids.
//
// The kit cannot know how to make an extension's upstream behave, so the extension's test gives
// it a fixture: for each Scenario, the account that makes the extension act it out.
package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

// Scenario names an upstream behaviour the fixture must arrange.
type Scenario string

const (
	// ScenarioText: the upstream replies ReplyText and stops normally (finish reason stop),
	// reporting InputTokens and OutputTokens. When the request is streamed, the reply must reach
	// the extension in at least two pieces. A check call on its account must succeed (or report
	// code unsupported), so the upstream must also answer what the extension checks with.
	ScenarioText Scenario = "text"
	// ScenarioHang: the upstream starts a reply with some text and then sends nothing more until
	// the request is cancelled.
	ScenarioHang Scenario = "hang"
	// ScenarioRateLimited: the upstream refuses the request because of a rate limit and says to
	// try again in 20 seconds. The extension must report code rate_limit, retryable, scope
	// credential (or model, for a provider that limits each model on its own), retry_after_ms
	// 20000.
	ScenarioRateLimited Scenario = "rate_limited"
	// ScenarioAuthFailed: the upstream refuses the credential. The extension must report code
	// auth, retryable, scope credential; a check call on its account must report code auth (or
	// unsupported).
	ScenarioAuthFailed Scenario = "auth_failed"
	// ScenarioAccountClosed: the upstream refuses the request because the account is closed,
	// suspended or deactivated. The extension must report code account_closed, retryable, scope
	// credential.
	ScenarioAccountClosed Scenario = "account_closed"
	// ScenarioQuiet: the upstream starts a streamed reply with some text, then until the request
	// is cancelled sends only bytes that carry nothing the extension passes on (such as SSE
	// comments or pings), at least every 2 seconds. The alive check cancels once an alive frame
	// arrives, about 10 seconds after the quiet starts. An extension that reports protocol 0.23
	// must send core alive frames meanwhile. Only used when Target.Quiet is set.
	ScenarioQuiet Scenario = "quiet"
)

// What ScenarioText must produce.
const (
	ReplyText    = "Hello from the conformance kit."
	InputTokens  = 11
	OutputTokens = 7
)

// LoginScenario names a login or refresh behaviour the fixture must arrange.
type LoginScenario string

const (
	// LoginApproved: the user completes the login. The extension must end it with login.done
	// and a credential.
	LoginApproved LoginScenario = "login_approved"
	// LoginDenied: the user or the provider refuses the login (for an api_key login: the key is
	// refused). The extension must end it with code auth.
	LoginDenied LoginScenario = "login_denied"
	// LoginAbandoned: the user never completes the login. The kit cancels it after its first
	// prompt; the extension must stop (with UpstreamCancelled set, the provider must see it
	// stop) and keep serving. Only for browser and device logins.
	LoginAbandoned LoginScenario = "login_abandoned"
	// RefreshRenewed: the provider renews the credential. The extension must return a
	// credential of the same kind that differs from the one sent.
	RefreshRenewed LoginScenario = "refresh_renewed"
	// RefreshRejected: the provider refuses the grant itself (OAuth invalid_grant). The
	// extension must report code auth, scope credential, not retryable.
	RefreshRejected LoginScenario = "refresh_rejected"
	// RefreshUnavailable: the provider's token endpoint answers, but with a server failure
	// (5xx). The extension must report an error that is not code auth and not retryable.
	RefreshUnavailable LoginScenario = "refresh_unavailable"
)

type LoginSetup struct {
	// Account is passed with the call: for a login, its ID and settings; for a refresh, also
	// the credential to renew.
	Account protocol.Account
	Input   map[string]string
	// GrantSettings, when set, is the non-secret settings object an approved login must return.
	GrantSettings json.RawMessage
	// Act plays the user for each prompt of an approved or denied login. It returns the input
	// to send back (login.input), or nil when it acted another way, for example by approving
	// a device code at the fake provider. Nil Act answers nothing.
	Act func(t *testing.T, p protocol.Prompt) map[string]string
	// UpstreamCancelled, if not nil, closes when the provider sees an abandoned login stop.
	UpstreamCancelled <-chan struct{}
}

type Setup struct {
	Account protocol.Account
	// UpstreamCancelled, if not nil, closes when the upstream sees the request cancelled. Only
	// used for ScenarioHang; with it the kit checks that cancellation reaches the upstream.
	UpstreamCancelled <-chan struct{}
}

type Target struct {
	// Manifest is the path of the extension's manifest; its program must be built.
	Manifest string
	// Prepare returns the setup for a scenario. It is called once per check. Required for a
	// provider; a quota reader is asked only for ScenarioText and ScenarioAuthFailed, the accounts
	// its models, check and quota calls use.
	Prepare func(t *testing.T, s Scenario) Setup
	// PrepareLogin returns the setup for a login scenario and login method (empty for refresh
	// scenarios). Required when the extension's describe lists login or refresh; called once
	// per check.
	PrepareLogin func(t *testing.T, s LoginScenario, method string) LoginSetup
	// PrepareLease returns the account for the lease check (protocol minor version 52): its
	// credential is a whole sign-in as login stores it (with its refresh token, for one that has
	// one), and the account makes the upstream act out ScenarioText. The check leases it and requires a lease that
	// protocol.LeaseProblem finds nothing wrong with, a refresh of the lease that fails, and a
	// generate call with the lease in place of the credential that answers ReplyText (for a quota
	// reader, a quota call with the lease that succeeds). Required when the extension's describe
	// lists lease.
	PrepareLease func(t *testing.T) Setup
	// PrepareAccountClosed returns the setup for ScenarioAccountClosed when the extension maps
	// closed-account replies. Optional: extensions that do not supply it skip that check.
	PrepareAccountClosed func(t *testing.T) Setup
	// LoginFiles gives, by login method, the inputs of a login_file call with a good credential
	// file (protocol minor version 47): the file's content under the method's file.input, and any
	// options. The login check then requires a login_file.result with an ID for it. Optional: a
	// method without an entry is checked only with a file that is not a credential file.
	LoginFiles map[string]map[string]string
	// Quiet says Prepare arranges ScenarioQuiet; the alive check runs only then.
	Quiet bool
	// Settings are settings objects the extension takes, for one that lists attach (protocol
	// minor version 39): every check starts it with the first, and the attach check sends the
	// rest in order, each in a configure frame. Empty: one empty object.
	Settings []json.RawMessage
	// Configured, when set, returns the settings object the extension took last, as the
	// fixture can read it; the attach check then waits for the last of Settings to arrive.
	Configured func(t *testing.T) json.RawMessage
	// Closed, when set, reports whether the extension has seen core close its attach connection,
	// as the fixture can read it (with the Go SDK: the context Configure got has ended). The
	// attach check's close check waits for it while a drained extension still serves its calls,
	// and is skipped without it.
	Closed func(t *testing.T) bool
	// Events are events of the types the manifest lists in contributes.events, for a package
	// that listens (protocol minor version 42): one of each type is enough. The events check
	// sends them to the program through a fake core, with ids and times of its own, as core
	// does, and checks the program handles each, keeps working through a burst of more events than
	// the SDK queues, an event of a type it does not list, and permission_denied answers to its
	// host calls, and makes the calls in Calls. The check needs Events, and Handled or Calls.
	Events []protocol.Event
	// Handled returns the ids of the events the program has handled, as the fixture can read it.
	// Without it the check sees an event handled when the program makes one of the calls in
	// Calls after the event was sent.
	Handled func(t *testing.T) []uint64
	// Calls are the host methods the program calls on every event in Events (used when Handled
	// is not set), and the calls the check expects to see from it while it handles them.
	Calls []string
	// Answer gives the results of the program's host calls besides state.*, which the fake core
	// keeps itself. Without it every such call is answered with an empty object.
	Answer func(method string, params json.RawMessage) (json.RawMessage, *llm.Error)
}

const wait = 10 * time.Second

// BuildExtension builds the Go package pkg into a temporary folder, at the path the manifest
// names for this platform, copies the manifest beside it and returns the copy's path.
func BuildExtension(t *testing.T, manifest, pkg string) string {
	t.Helper()
	m, err := host.LoadManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	prog, ok := m.Programs[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		t.Fatalf("manifest has no program for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	dir := t.TempDir()
	cmd := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(dir, filepath.FromSlash(prog)), pkg)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building %s: %v\n%s", pkg, err, out)
	}
	b, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(dir, host.ManifestFile)
	if err := os.WriteFile(copyPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return copyPath
}

// Run runs every check as a subtest of t. It starts the extension with protocol.EnvTestLoginHosts
// set to 1. A quota reader, a provider whose describe lists quota and not generate, gets every check
// but those that send it requests.
func Run(t *testing.T, target Target) {
	t.Helper()
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	m, err := host.LoadManifest(target.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{target: target, manifest: m}
	t.Run("handshake", k.handshake)
	if k.provider() && k.readsOnlyQuota(t) {
		t.Run("login", k.login)
		t.Run("refresh", k.refresh)
		t.Run("lease", k.lease)
		t.Run("models", k.models)
		t.Run("check", k.check)
		t.Run("quota", k.quota)
		t.Run("attach", k.attach)
		t.Run("hooks", k.hooks)
		t.Run("routes", k.routes)
		t.Run("events", k.events)
		t.Run("pieces", k.pieces)
		return
	}
	if !k.provider() {
		t.Run("attach", k.attach)
		t.Run("hooks", k.hooks)
		t.Run("routes", k.routes)
		t.Run("events", k.events)
		t.Run("commands", k.commands)
		t.Run("pieces", k.pieces)
		return
	}
	t.Run("stream", func(t *testing.T) { k.text(t, true) })
	t.Run("no_stream", func(t *testing.T) { k.text(t, false) })
	t.Run("tool_result", k.toolResult)
	t.Run("allowed_tools", k.allowedTools)
	t.Run("service_tier", k.serviceTier)
	t.Run("web_search", k.webSearch)
	t.Run("code_execution", k.codeExecution)
	t.Run("cancel", k.cancel)
	t.Run("errors/rate_limited", func(t *testing.T) {
		k.wantError(t, ScenarioRateLimited, llm.Error{Code: llm.CodeRateLimit, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: 20000}, llm.ScopeModel)
	})
	t.Run("errors/auth_failed", func(t *testing.T) {
		k.wantError(t, ScenarioAuthFailed, llm.Error{Code: llm.CodeAuth, Retryable: true, Scope: llm.ScopeCredential})
	})
	if target.PrepareAccountClosed != nil {
		t.Run("errors/account_closed", k.accountClosed)
	}
	t.Run("crash", k.crash)
	t.Run("shutdown", k.shutdown)
	t.Run("login", k.login)
	t.Run("refresh", k.refresh)
	t.Run("lease", k.lease)
	t.Run("models", k.models)
	t.Run("check", k.check)
	t.Run("quota", k.quota)
	t.Run("alive", k.alive)
	t.Run("attach", k.attach)
	t.Run("hooks", k.hooks)
	t.Run("routes", k.routes)
	t.Run("events", k.events)
	t.Run("commands", k.commands)
	t.Run("pieces", k.pieces)
}

type kit struct {
	target   Target
	manifest *host.Manifest
}

func (k *kit) provider() bool { return slices.Contains(k.manifest.Kinds(), host.KindProvider) }

func (k *kit) readsOnlyQuota(t *testing.T) bool {
	t.Helper()
	ext, err := host.Start(k.target.Manifest, k.options(t))
	if err != nil {
		t.Fatalf("starting the extension: %v", err)
	}
	defer ext.Stop()
	return host.ReadsOnlyQuota(ext.Info())
}

func (k *kit) options(t *testing.T) host.Options {
	return host.Options{Log: logWriter{t}, Settings: func(*host.Manifest) (host.Settings, error) {
		if len(k.target.Settings) == 0 {
			return host.Settings{}, nil
		}
		return host.Settings{Values: k.target.Settings[0]}, nil
	}}
}

type logWriter struct{ t testing.TB }

func (w logWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

func (k *kit) start(t *testing.T) *host.Extension {
	t.Helper()
	ext, err := host.Start(k.target.Manifest, k.options(t))
	if err != nil {
		t.Fatalf("starting the extension: %v", err)
	}
	t.Cleanup(ext.Stop)
	return ext
}

func request(stream bool) llm.Request {
	return llm.Request{
		Model:  "conformance-model",
		Stream: stream,
		Items: []llm.Item{
			{Type: llm.ItemTypeMessage, Role: llm.RoleSystem, Content: []llm.Part{{Type: llm.PartText, Text: "You are a test."}}},
			{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Say hello."}}},
		},
	}
}

func next(t testing.TB, s *host.Stream, d time.Duration) llm.Event {
	t.Helper()
	ch := make(chan llm.Event, 1)
	go func() { ch <- s.Next() }()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(d):
		s.Close()
		t.Fatalf("no event within %s", d)
		return llm.Event{}
	}
}

func collect(t testing.TB, s *host.Stream) []llm.Event {
	t.Helper()
	var evs []llm.Event
	for {
		ev := next(t, s, wait)
		evs = append(evs, ev)
		if ev.Terminal() {
			if err := checkReplyCitations(evs); err != nil {
				t.Errorf("reply citations: %v", err)
			}
			if err := checkReplyCodeExecutions(evs); err != nil {
				t.Errorf("reply code_executions: %v", err)
			}
			if err := checkReplyOutputMedia(evs); err != nil {
				t.Errorf("reply media: %v", err)
			}
			if err := checkReplyCandidates(evs); err != nil {
				t.Errorf("reply candidates: %v", err)
			}
			if err := checkReplyRateLimitHeaders(evs); err != nil {
				t.Errorf("reply rate-limit headers: %v", err)
			}
			return evs
		}
	}
}

func checkReplyCandidates(evs []llm.Event) error {
	mediaTotal := 0
	for i, ev := range evs {
		if ev.Type == llm.EventMedia && ev.Media != nil {
			mediaTotal += len(ev.Media.Data)
		}
		if ev.Type != llm.EventCandidate {
			if ev.Candidate != nil {
				return fmt.Errorf("event[%d] (%s) carries candidate; only candidate events may", i, ev.Type)
			}
			continue
		}
		if err := llm.ValidCandidateEvent(ev.Candidate); err != nil {
			return fmt.Errorf("event[%d] candidate: %v", i, err)
		}
		if ev.Candidate.Kind == llm.CandidateMedia && ev.Candidate.Media != nil {
			mediaTotal += len(ev.Candidate.Media.Data)
			if mediaTotal > llm.MaxOutputMediaReplyBytes {
				return fmt.Errorf("event[%d] candidate media pushes reply total past %d bytes", i, llm.MaxOutputMediaReplyBytes)
			}
		}
	}
	return nil
}

func checkReplyOutputMedia(evs []llm.Event) error {
	total := 0
	for i, ev := range evs {
		if ev.Type != llm.EventMedia {
			if ev.Media != nil {
				return fmt.Errorf("event[%d] (%s) carries media; only media events may", i, ev.Type)
			}
			continue
		}
		if err := llm.ValidOutputMedia(ev.Media); err != nil {
			return fmt.Errorf("event[%d] media: %v", i, err)
		}
		total += len(ev.Media.Data)
		if total > llm.MaxOutputMediaReplyBytes {
			return fmt.Errorf("event[%d] media pushes reply total past %d bytes", i, llm.MaxOutputMediaReplyBytes)
		}
	}
	return nil
}

func checkReplyRateLimitHeaders(evs []llm.Event) error {
	for i, ev := range evs {
		if ev.Response != nil && len(ev.Response.Headers) > 0 {
			if ev.Type != llm.EventResponseStart {
				return fmt.Errorf("event[%d] (%s) carries response.headers; only response.start may", i, ev.Type)
			}
			if err := llm.ValidRateLimitHeaders(ev.Response.Headers); err != nil {
				return fmt.Errorf("event[%d] response.headers: %v", i, err)
			}
		}
		if ev.Error != nil && len(ev.Error.Headers) > 0 {
			if ev.Type != llm.EventError {
				return fmt.Errorf("event[%d] (%s) carries error.headers; only error may", i, ev.Type)
			}
			if err := llm.ValidRateLimitHeaders(ev.Error.Headers); err != nil {
				return fmt.Errorf("event[%d] error.headers: %v", i, err)
			}
		}
	}
	return nil
}

func checkReplyCodeExecutions(evs []llm.Event) error {
	for i, ev := range evs {
		if len(ev.CodeExecutions) == 0 {
			continue
		}
		if ev.Type != llm.EventFinish {
			return fmt.Errorf("event[%d] (%s) carries code_executions; only finish may", i, ev.Type)
		}
		for j, ce := range ev.CodeExecutions {
			if ce.Code == "" && ce.Output == "" && !ce.Failed && !ce.FilesOmitted {
				return fmt.Errorf("event[%d] code_executions[%d] is empty", i, j)
			}
		}
	}
	return nil
}

func checkReplyCitations(evs []llm.Event) error {
	kinds := map[int]string{}
	textRunes := map[int]int{}
	var searches llm.CiteBudget
	queries := map[string]bool{}
	for i, ev := range evs {
		switch ev.Type {
		case llm.EventItemStart:
			if ev.Item != nil {
				kinds[ev.Index] = ev.Item.Kind
			}
		case llm.EventTextDelta:
			textRunes[ev.Index] += utf8.RuneCountInString(ev.Delta)
		}
		if len(ev.Citations) > 0 {
			if ev.Type != llm.EventItemEnd || kinds[ev.Index] != llm.ItemMessage {
				return fmt.Errorf("event[%d] (%s, item kind %q) carries citations; only message item.end may", i, ev.Type, kinds[ev.Index])
			}
			maxRunes := textRunes[ev.Index]
			for j, c := range ev.Citations {
				if !llm.ValidCitationURL(c.URL) {
					return fmt.Errorf("event[%d] citations[%d] has invalid url %q", i, j, c.URL)
				}
				if (c.StartIndex == nil) != (c.EndIndex == nil) {
					return fmt.Errorf("event[%d] citations[%d] has half-set range (%v, %v)", i, j, c.StartIndex, c.EndIndex)
				}
				if c.StartIndex != nil && (*c.StartIndex < 0 || *c.EndIndex < *c.StartIndex || *c.EndIndex > maxRunes) {
					return fmt.Errorf("event[%d] citations[%d] range [%d, %d) out of bounds for %d runes", i, j, *c.StartIndex, *c.EndIndex, maxRunes)
				}
			}
		}
		if len(ev.Sources) > 0 {
			if ev.Type != llm.EventFinish {
				return fmt.Errorf("event[%d] (%s) carries sources; only finish may", i, ev.Type)
			}
			for j, src := range ev.Sources {
				if !llm.ValidCitationURL(src.URL) {
					return fmt.Errorf("event[%d] sources[%d] has invalid url %q", i, j, src.URL)
				}
				if !searches.AddSource(src) {
					return fmt.Errorf("event[%d] sources[%d] pushes sources and search_queries past %d bytes", i, j, llm.MaxCitationBytes)
				}
			}
		}
		if len(ev.SearchQueries) > 0 {
			if ev.Type != llm.EventFinish {
				return fmt.Errorf("event[%d] (%s) carries search_queries; only finish may", i, ev.Type)
			}
			for j, q := range ev.SearchQueries {
				if q == "" || q != strings.TrimSpace(q) {
					return fmt.Errorf("event[%d] search_queries[%d] is empty or not trimmed", i, j)
				}
				if queries[q] {
					return fmt.Errorf("event[%d] search_queries[%d] repeats an earlier query", i, j)
				}
				queries[q] = true
				if !searches.AddQuery(q) {
					return fmt.Errorf("event[%d] search_queries[%d] pushes sources and search_queries past %d bytes", i, j, llm.MaxCitationBytes)
				}
			}
		}
	}
	return nil
}

func (k *kit) handshake(t *testing.T) {
	t.Run("describe", func(t *testing.T) {
		info := k.start(t).Info()
		if info.ID != k.manifest.ID || info.Version != k.manifest.Version {
			t.Errorf("describe says %s %s; manifest says %s %s", info.ID, info.Version, k.manifest.ID, k.manifest.Version)
		}
		if info.Protocol != protocol.Version {
			t.Errorf("describe says protocol %d, want %d", info.Protocol, protocol.Version)
		}
		if k.provider() && !slices.Contains(info.Operations, protocol.OpGenerate) && !host.ReadsOnlyQuota(info) {
			t.Errorf("operations %v include neither %q nor, for a quota reader, %q", info.Operations, protocol.OpGenerate, protocol.OpQuota)
		}
		if err := declarationsError(info); err != nil {
			t.Error(err)
		}
	})
	t.Run("refuses_to_run_outside_pluxy", func(t *testing.T) {
		k.wantRefusal(t, nil)
	})
	t.Run("refuses_unknown_protocol", func(t *testing.T) {
		k.wantRefusal(t, []string{
			protocol.EnvProtocolVersions + "=999",
			protocol.EnvSocket + "=" + filepath.Join(t.TempDir(), "ext.sock"),
		})
	})
}

func (k *kit) wantRefusal(t *testing.T, env []string) {
	t.Helper()
	prog, err := k.manifest.Program()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, prog)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || ctx.Err() != nil {
		t.Fatalf("want a non-zero exit, got %v (stderr: %q)", err, stderr.String())
	}
	if strings.HasPrefix(stdout.String(), protocol.HandshakeMarker+"|") {
		t.Errorf("printed a handshake line: %q", stdout.String())
	}
	if stderr.Len() == 0 {
		t.Error("exited without saying why on stderr")
	}
}

func (k *kit) text(t *testing.T, stream bool) {
	ext := k.start(t)
	setup := k.target.Prepare(t, ScenarioText)
	s := ext.Generate(context.Background(), setup.Account, request(stream))
	defer s.Close()
	evs := collect(t, s)
	last := evs[len(evs)-1]
	if last.Type != llm.EventFinish {
		t.Fatalf("ended with %s: %v", last.Type, last.Error)
	}
	var text strings.Builder
	deltas := 0
	for _, ev := range evs {
		if ev.Type == llm.EventTextDelta {
			text.WriteString(ev.Delta)
			deltas++
		}
	}
	if text.String() != ReplyText {
		t.Errorf("text = %q, want %q", text.String(), ReplyText)
	}
	if stream && deltas < 2 {
		t.Errorf("streamed reply came as %d text delta(s); the upstream sent it in pieces, so pass them on as they arrive", deltas)
	}
	if last.Finish.Reason != llm.FinishStop {
		t.Errorf("finish reason = %q, want %q", last.Finish.Reason, llm.FinishStop)
	}
	u := last.Usage
	if u == nil || u.InputTokens == nil || *u.InputTokens != InputTokens || u.OutputTokens == nil || *u.OutputTokens != OutputTokens {
		t.Errorf("usage = %s, want input %d and output %d", jsonString(u), InputTokens, OutputTokens)
	}
}

func (k *kit) toolResult(t *testing.T) {
	ext := k.start(t)
	setup := k.target.Prepare(t, ScenarioText)
	req := request(true)
	req.Items = append(req.Items,
		llm.Item{Type: llm.ItemTypeToolCall, CallID: "call_shot", Name: "screenshot", Arguments: "{}"},
		llm.Item{Type: llm.ItemTypeToolResult, CallID: "call_shot", Output: "Saved.", IsError: true,
			Content: []llm.Part{
				{Type: llm.PartText, Text: "Saved."},
				{Type: llm.PartImage, URL: "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="},
			}})
	s := ext.Generate(context.Background(), setup.Account, req)
	defer s.Close()
	evs := collect(t, s)
	last := evs[len(evs)-1]
	if last.Type != llm.EventFinish {
		t.Fatalf("ended with %s: %v", last.Type, last.Error)
	}
	var text strings.Builder
	for _, ev := range evs {
		if ev.Type == llm.EventTextDelta {
			text.WriteString(ev.Delta)
		}
	}
	if text.String() != ReplyText {
		t.Errorf("text = %q, want %q", text.String(), ReplyText)
	}
}

func (k *kit) allowedTools(t *testing.T) {
	ext := k.start(t)
	setup := k.target.Prepare(t, ScenarioText)
	req := request(true)
	req.Tools = []llm.Tool{
		{Name: "get_weather", Parameters: json.RawMessage(`{"type":"object"}`)},
		{Name: "get_time", Parameters: json.RawMessage(`{"type":"object"}`)},
	}
	req.Options.ToolChoice = &llm.ToolChoice{Mode: llm.ToolChoiceRequired, Allowed: []string{"get_weather", "get_time"}}
	s := ext.Generate(context.Background(), setup.Account, req)
	defer s.Close()
	evs := collect(t, s)
	last := evs[len(evs)-1]
	if last.Type != llm.EventFinish {
		t.Fatalf("ended with %s: %v", last.Type, last.Error)
	}
	var text strings.Builder
	for _, ev := range evs {
		if ev.Type == llm.EventTextDelta {
			text.WriteString(ev.Delta)
		}
	}
	if text.String() != ReplyText {
		t.Errorf("text = %q, want %q", text.String(), ReplyText)
	}
}

func (k *kit) serviceTier(t *testing.T) {
	ext := k.start(t)
	for _, tier := range []string{llm.ServiceTierAuto, llm.ServiceTierDefault, llm.ServiceTierFlex, llm.ServiceTierPriority,
		llm.ServiceTierScale, llm.ServiceTierUltrafast, "fast", "no-such-tier"} {
		t.Run(tier, func(t *testing.T) {
			setup := k.target.Prepare(t, ScenarioText)
			req := request(true)
			req.Options.ServiceTier = tier
			req.Options.Verbosity = "low"
			s := ext.Generate(context.Background(), setup.Account, req)
			defer s.Close()
			evs := collect(t, s)
			last := evs[len(evs)-1]
			if last.Type != llm.EventFinish {
				t.Fatalf("ended with %s: %v", last.Type, last.Error)
			}
			var text strings.Builder
			for _, ev := range evs {
				if ev.Type == llm.EventTextDelta {
					text.WriteString(ev.Delta)
				}
			}
			if text.String() != ReplyText {
				t.Errorf("text = %q, want %q", text.String(), ReplyText)
			}
		})
	}
}

func (k *kit) webSearch(t *testing.T) {
	ext := k.start(t)
	setup := k.target.Prepare(t, ScenarioText)
	req := request(true)
	maxUses := 2
	req.Tools = []llm.Tool{{
		Type: llm.ToolWebSearch,
		Name: "web_search",
		WebSearch: &llm.WebSearchTool{
			MaxUses:        &maxUses,
			AllowedDomains: []string{"example.com"},
			UserLocation:   &llm.UserLocation{Type: "approximate", Country: "US"},
		},
		Origin: &llm.Origin{
			Format: llm.FormatAnthropicMessages,
			Path:   "tools[0]",
			Raw:    json.RawMessage(`{"type":"web_search_20250305","name":"web_search","max_uses":2,"allowed_domains":["example.com"],"user_location":{"type":"approximate","country":"US"}}`),
		},
	}}
	s := ext.Generate(context.Background(), setup.Account, req)
	defer s.Close()
	evs := collect(t, s)
	last := evs[len(evs)-1]
	if last.Type != llm.EventFinish {
		t.Fatalf("ended with %s: %v", last.Type, last.Error)
	}
	var text strings.Builder
	for _, ev := range evs {
		if ev.Type == llm.EventTextDelta {
			text.WriteString(ev.Delta)
		}
	}
	if text.String() != ReplyText {
		t.Errorf("text = %q, want %q", text.String(), ReplyText)
	}
}

func (k *kit) codeExecution(t *testing.T) {
	ext := k.start(t)
	setup := k.target.Prepare(t, ScenarioText)
	req := request(true)
	req.Tools = []llm.Tool{{
		Type: llm.ToolCodeExecution,
		Name: "code_execution",
		Origin: &llm.Origin{
			Format: llm.FormatAnthropicMessages,
			Path:   "tools[0]",
			Raw:    json.RawMessage(`{"type":"code_execution_20250825","name":"code_execution"}`),
		},
	}}
	req.Options.ToolChoice = &llm.ToolChoice{Mode: llm.ToolChoiceCodeExecution, Name: "code_execution"}
	s := ext.Generate(context.Background(), setup.Account, req)
	defer s.Close()
	evs := collect(t, s)
	last := evs[len(evs)-1]
	if last.Type != llm.EventFinish {
		t.Fatalf("ended with %s: %v", last.Type, last.Error)
	}
	var text strings.Builder
	for _, ev := range evs {
		if ev.Type == llm.EventTextDelta {
			text.WriteString(ev.Delta)
		}
	}
	if text.String() != ReplyText {
		t.Errorf("text = %q, want %q", text.String(), ReplyText)
	}
}

func (k *kit) startHang(t *testing.T, ext *host.Extension, ctx context.Context) (*host.Stream, Setup) {
	t.Helper()
	setup := k.target.Prepare(t, ScenarioHang)
	s := ext.Generate(ctx, setup.Account, request(true))
	for {
		ev := next(t, s, wait)
		if ev.Terminal() {
			t.Fatalf("hanging reply ended with %s: %v", ev.Type, ev.Error)
		}
		if ev.Type == llm.EventTextDelta {
			return s, setup
		}
	}
}

func (k *kit) cancel(t *testing.T) {
	ext := k.start(t)
	ctx, cancel := context.WithCancel(context.Background())
	s, setup := k.startHang(t, ext, ctx)
	cancel()
	if ev := next(t, s, wait); ev.Type != llm.EventError || ev.Error.Code != llm.CodeCancelled {
		t.Errorf("after cancelling, got %s %s, want error %s", ev.Type, jsonString(ev.Error), llm.CodeCancelled)
	}
	if setup.UpstreamCancelled != nil {
		select {
		case <-setup.UpstreamCancelled:
		case <-time.After(wait):
			t.Fatal("the upstream request was not cancelled")
		}
	}
	setup = k.target.Prepare(t, ScenarioText)
	s2 := ext.Generate(context.Background(), setup.Account, request(true))
	defer s2.Close()
	if evs := collect(t, s2); evs[len(evs)-1].Type != llm.EventFinish {
		t.Errorf("call after a cancelled one ended with %s", jsonString(evs[len(evs)-1]))
	}
}

func (k *kit) wantError(t *testing.T, s Scenario, want llm.Error, otherScopes ...string) {
	ext := k.start(t)
	setup := k.target.Prepare(t, s)
	st := ext.Generate(context.Background(), setup.Account, request(true))
	defer st.Close()
	evs := collect(t, st)
	got := evs[len(evs)-1]
	if got.Type != llm.EventError {
		t.Fatalf("ended with %s, want an error", got.Type)
	}
	e := got.Error
	scopeOK := e.Scope == want.Scope || slices.Contains(otherScopes, e.Scope)
	if e.Code != want.Code || e.Retryable != want.Retryable || !scopeOK || e.RetryAfterMS != want.RetryAfterMS {
		t.Errorf("error = code %q retryable %v scope %q retry_after_ms %d; want code %q retryable %v scope %q retry_after_ms %d",
			e.Code, e.Retryable, e.Scope, e.RetryAfterMS, want.Code, want.Retryable, want.Scope, want.RetryAfterMS)
	}
	if e.Message == "" {
		t.Error("error has no message")
	}
}

func (k *kit) accountClosed(t *testing.T) {
	ext := k.start(t)
	if err := accountClosedMinorError(ext.Info()); err != nil {
		t.Error(err)
	}
	setup := k.target.PrepareAccountClosed(t)
	st := ext.Generate(context.Background(), setup.Account, request(true))
	defer st.Close()
	evs := collect(t, st)
	got := evs[len(evs)-1]
	if got.Type != llm.EventError {
		t.Fatalf("ended with %s, want an error", got.Type)
	}
	e := got.Error
	if e.Code != llm.CodeAccountClosed || !e.Retryable || e.Scope != llm.ScopeCredential {
		t.Errorf("error = code %q retryable %v scope %q; want code %q retryable true scope %q",
			e.Code, e.Retryable, e.Scope, llm.CodeAccountClosed, llm.ScopeCredential)
	}
	if e.Message == "" {
		t.Error("error has no message")
	}
}

func (k *kit) crash(t *testing.T) {
	ext := k.start(t)
	s, _ := k.startHang(t, ext, context.Background())
	defer s.Close()
	ext.Kill()
	if ev := next(t, s, wait); ev.Type != llm.EventError || ev.Error.Code != llm.CodeExtensionCrashed {
		t.Errorf("after the crash, got %s, want error %s", jsonString(ev), llm.CodeExtensionCrashed)
	}
	if ev := next(t, s, wait); ev.Type != llm.EventError || ev.Error.Code != llm.CodeExtensionCrashed {
		t.Errorf("the stream did not keep its single terminal outcome: got %s", jsonString(ev))
	}
	select {
	case <-ext.Exited():
	case <-time.After(wait):
		t.Fatal("the program did not exit after being killed")
	}
	setup := k.target.Prepare(t, ScenarioText)
	s2 := ext.Generate(context.Background(), setup.Account, request(true))
	defer s2.Close()
	if ev := next(t, s2, wait); ev.Type != llm.EventError || ev.Error.Code != llm.CodeExtensionUnavailable {
		t.Errorf("a call after the crash got %s, want error %s", jsonString(ev), llm.CodeExtensionUnavailable)
	}
}

func (k *kit) shutdown(t *testing.T) {
	opts := k.options(t)
	opts.StopTimeout = wait
	ext, err := host.Start(k.target.Manifest, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	s, _ := k.startHang(t, ext, context.Background())
	defer s.Close()
	start := time.Now()
	ext.Stop()
	if err := ext.ExitError(); err != nil {
		t.Errorf("after stdin closed, the program exited with %v (after %s), want a clean exit", err, time.Since(start).Round(time.Millisecond))
	}
	if ev := next(t, s, wait); ev.Type != llm.EventError {
		t.Errorf("the running call got %s at shutdown, want an error", jsonString(ev))
	}
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (k *kit) login(t *testing.T) {
	info := k.start(t).Info()
	if !slices.Contains(info.Operations, protocol.OpLogin) {
		t.Run("unsupported", func(t *testing.T) {
			ext := k.start(t)
			l := ext.Login(context.Background(), protocol.Account{ID: "conformance"}, protocol.Login{Method: protocol.LoginAPIKey})
			defer l.Close()
			if r := nextLogin(t, l); r.Type != llm.EventError || r.Error.Code != llm.CodeUnsupported {
				t.Errorf("login on an extension that does not list it got %s, want error %s", jsonString(r), llm.CodeUnsupported)
			}
		})
		return
	}
	if k.target.PrepareLogin == nil {
		t.Fatal("describe lists login, but the target has no PrepareLogin")
	}
	if len(info.LoginMethods) == 0 {
		t.Fatal("describe lists login but no login_methods")
	}
	seen := map[string]bool{}
	for _, m := range info.LoginMethods {
		if m.Method == "" || seen[m.Method] {
			t.Errorf("login method %s: method must be set and unique", jsonString(m))
		}
		seen[m.Method] = true
		switch m.Kind {
		case protocol.LoginAPIKey, protocol.LoginBrowser, protocol.LoginDevice:
		default:
			t.Errorf("login method %q has unknown kind %q", m.Method, m.Kind)
			continue
		}
		if m.Access != "" && !protocol.ValidAccess(m.Access) {
			t.Errorf("login method %q has unknown access %q, want %q or %q", m.Method, m.Access, protocol.AccessSubscription, protocol.AccessKey)
		}
		t.Run(m.Method+"/approved", func(t *testing.T) { k.loginOutcome(t, m, LoginApproved) })
		t.Run(m.Method+"/denied", func(t *testing.T) { k.loginOutcome(t, m, LoginDenied) })
		if m.File != nil {
			t.Run(m.Method+"/login_file", func(t *testing.T) {
				for _, err := range checkLoginFile(k.start(t), m, k.target.LoginFiles[m.Method]) {
					t.Error(err)
				}
			})
		}
		if m.Kind != protocol.LoginAPIKey {
			t.Run(m.Method+"/abandoned", func(t *testing.T) { k.loginAbandoned(t, m) })
		}
	}
	t.Run("unknown_method", func(t *testing.T) {
		ext := k.start(t)
		l := ext.Login(context.Background(), protocol.Account{ID: "conformance"}, protocol.Login{Method: "no-such-method"})
		defer l.Close()
		if r := nextLogin(t, l); r.Type != llm.EventError || r.Error.Code != llm.CodeUnsupported {
			t.Errorf("login with an unknown method got %s, want error %s", jsonString(r), llm.CodeUnsupported)
		}
	})
}

func nextLogin(t *testing.T, l *host.LoginCall) protocol.Reply {
	t.Helper()
	ch := make(chan protocol.Reply, 1)
	go func() { ch <- l.Next() }()
	select {
	case r := <-ch:
		return r
	case <-time.After(wait):
		l.Close()
		t.Fatalf("no login frame within %s", wait)
		return protocol.Reply{}
	}
}

func checkPrompt(t *testing.T, p *protocol.Prompt) {
	t.Helper()
	switch p.Kind {
	case protocol.PromptBrowser:
		if p.URL == "" {
			t.Errorf("browser prompt has no url: %s", jsonString(p))
		}
	case protocol.PromptDevice:
		if p.UserCode == "" || p.VerificationURI == "" {
			t.Errorf("device prompt needs user_code and verification_uri: %s", jsonString(p))
		}
	case protocol.PromptInput:
		if len(p.Inputs) == 0 {
			t.Errorf("input prompt asks for no inputs: %s", jsonString(p))
		}
	default:
		t.Errorf("prompt has unknown kind %q", p.Kind)
	}
}

func (k *kit) loginOutcome(t *testing.T, m protocol.LoginMethod, s LoginScenario) {
	ext := k.start(t)
	setup := k.target.PrepareLogin(t, s, m.Method)
	l := ext.Login(context.Background(), setup.Account, protocol.Login{Method: m.Method, Input: setup.Input})
	defer l.Close()
	for {
		r := nextLogin(t, l)
		switch r.Type {
		case protocol.TypeLoginPrompt:
			checkPrompt(t, r.Prompt)
			if setup.Act == nil {
				continue
			}
			if in := setup.Act(t, *r.Prompt); in != nil {
				if err := l.Send(in); err != nil {
					t.Fatalf("sending login input: %v", err)
				}
			}
			continue
		case protocol.TypeLoginDone:
			if s != LoginApproved {
				t.Fatalf("a %s login succeeded", s)
			}
			if c := r.Grant.Credential; c.Kind == "" {
				t.Error("login.done credential has no kind")
			}
			if len(r.Grant.Settings) > 0 {
				var settings map[string]json.RawMessage
				if err := json.Unmarshal(r.Grant.Settings, &settings); err != nil || settings == nil {
					t.Error("login.done settings must be an object")
				}
			}
			if setup.GrantSettings != nil {
				var want, got any
				_ = json.Unmarshal(setup.GrantSettings, &want)
				_ = json.Unmarshal(r.Grant.Settings, &got)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("login.done settings = %s, want %s", r.Grant.Settings, setup.GrantSettings)
				}
			}
		case llm.EventError:
			if s == LoginApproved {
				t.Fatalf("approved login failed: %s", jsonString(r.Error))
			}
			if r.Error.Code != llm.CodeAuth || r.Error.Message == "" {
				t.Errorf("denied login ended with %s, want code %s and a message", jsonString(r.Error), llm.CodeAuth)
			}
		default:
			t.Fatalf("unexpected login frame %s", jsonString(r))
		}
		return
	}
}

func (k *kit) loginAbandoned(t *testing.T, m protocol.LoginMethod) {
	ext := k.start(t)
	setup := k.target.PrepareLogin(t, LoginAbandoned, m.Method)
	ctx, cancel := context.WithCancel(context.Background())
	l := ext.Login(ctx, setup.Account, protocol.Login{Method: m.Method, Input: setup.Input})
	defer l.Close()
	r := nextLogin(t, l)
	if r.Type != protocol.TypeLoginPrompt {
		t.Fatalf("a %s login's first frame was %s, want a prompt", m.Kind, jsonString(r))
	}
	checkPrompt(t, r.Prompt)
	cancel()
	if setup.UpstreamCancelled != nil {
		select {
		case <-setup.UpstreamCancelled:
		case <-time.After(wait):
			t.Fatal("the provider did not see the abandoned login stop")
		}
	}
	text := k.target.Prepare(t, ScenarioText)
	s := ext.Generate(context.Background(), text.Account, request(false))
	defer s.Close()
	if evs := collect(t, s); evs[len(evs)-1].Type != llm.EventFinish {
		t.Errorf("call after an abandoned login ended with %s", jsonString(evs[len(evs)-1]))
	}
}

func (k *kit) refresh(t *testing.T) {
	info := k.start(t).Info()
	if !slices.Contains(info.Operations, protocol.OpRefresh) {
		t.Run("unsupported", func(t *testing.T) {
			_, e := k.start(t).Refresh(context.Background(), protocol.Account{ID: "conformance",
				Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "conformance-refresh-token"}}, protocol.RefreshScheduled)
			if e == nil || e.Code != llm.CodeUnsupported {
				t.Errorf("refresh on an extension that does not list it got %s, want error %s", jsonString(e), llm.CodeUnsupported)
			}
		})
		return
	}
	if k.target.PrepareLogin == nil {
		t.Fatal("describe lists refresh, but the target has no PrepareLogin")
	}
	run := func(t *testing.T, s LoginScenario) (sent, got *protocol.Credential, e *llm.Error) {
		ext := k.start(t)
		setup := k.target.PrepareLogin(t, s, "")
		if setup.Account.Credential == nil {
			t.Fatal("the refresh setup has no credential")
		}
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		got, e = ext.Refresh(ctx, setup.Account, protocol.RefreshScheduled)
		return setup.Account.Credential, got, e
	}
	t.Run("renewed", func(t *testing.T) {
		sent, got, e := run(t, RefreshRenewed)
		if e != nil {
			t.Fatalf("refresh failed: %s", jsonString(e))
		}
		if got.Kind != sent.Kind {
			t.Errorf("refresh returned kind %q for a %q credential", got.Kind, sent.Kind)
		}
		if jsonString(got) == jsonString(sent) {
			t.Error("refresh returned the credential it was sent")
		}
	})
	t.Run("rejected", func(t *testing.T) {
		_, _, e := run(t, RefreshRejected)
		if e == nil || e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Retryable {
			t.Errorf("rejected grant got %s, want code %s, scope %s, not retryable", jsonString(e), llm.CodeAuth, llm.ScopeCredential)
		}
	})
	t.Run("unavailable", func(t *testing.T) {
		_, _, e := run(t, RefreshUnavailable)
		if e == nil || e.Code == llm.CodeAuth || e.Retryable {
			t.Errorf("server failure on refresh got %s, want an error that is not code %s and not retryable", jsonString(e), llm.CodeAuth)
		}
	})
}

func (k *kit) lease(t *testing.T) {
	info := k.start(t).Info()
	if !host.Leases(info) {
		if slices.Contains(info.Operations, protocol.OpLease) {
			t.Fatalf("describe lists lease, but reports protocol minor %d, below %d", info.ProtocolMinor, protocol.LeaseMinor)
		}
		t.Run("unsupported", func(t *testing.T) {
			_, e := k.start(t).Lease(context.Background(), protocol.Account{ID: "conformance",
				Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "conformance-access-token", RefreshToken: "conformance-refresh-token"}})
			if e == nil || e.Code != llm.CodeUnsupported {
				t.Errorf("lease on an extension that does not list it got %s, want error %s", jsonString(e), llm.CodeUnsupported)
			}
		})
		return
	}
	if k.target.PrepareLease == nil {
		t.Fatal("describe lists lease, but the target has no PrepareLease")
	}
	ext := k.start(t)
	setup := k.target.PrepareLease(t)
	stored := setup.Account.Credential
	if stored == nil {
		t.Fatal("the lease setup has no credential")
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	lease, e := ext.Lease(ctx, setup.Account)
	if e != nil {
		t.Fatalf("lease failed: %s", jsonString(e))
	}
	if problem := protocol.LeaseProblem(stored, lease); problem != "" {
		t.Fatalf("the lease %s", problem)
	}
	leased := setup.Account
	leased.Credential = lease
	t.Run("cannot_refresh", func(t *testing.T) {
		got, e := ext.Refresh(ctx, leased, protocol.RefreshScheduled)
		if e == nil {
			t.Errorf("a refresh of the lease returned %s; a lease must hold nothing that renews the sign-in", jsonString(got))
		}
	})
	if host.ReadsOnlyQuota(ext.Info()) {
		t.Run("reads_quota", func(t *testing.T) {
			if _, e := ext.Quota(ctx, leased); e != nil {
				t.Errorf("a quota call with the lease failed: %s", jsonString(e))
			}
		})
		return
	}
	t.Run("generates", func(t *testing.T) {
		s := ext.Generate(context.Background(), leased, request(false))
		defer s.Close()
		evs := collect(t, s)
		last := evs[len(evs)-1]
		if last.Type != llm.EventFinish {
			t.Fatalf("a generate call with the lease ended with %s: %v", last.Type, last.Error)
		}
		var text strings.Builder
		for _, ev := range evs {
			if ev.Type == llm.EventTextDelta {
				text.WriteString(ev.Delta)
			}
		}
		if text.String() != ReplyText {
			t.Errorf("text = %q, want %q", text.String(), ReplyText)
		}
	})
}

func (k *kit) models(t *testing.T) {
	ext := k.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	account := k.target.Prepare(t, ScenarioText).Account
	list, e := ext.Models(ctx, account)
	if !host.ListsModels(ext.Info()) {
		if e == nil || e.Code != llm.CodeUnsupported {
			t.Errorf("models on an extension that does not list it got %s, want error %s", jsonString(e), llm.CodeUnsupported)
		}
		return
	}
	if e != nil {
		t.Fatalf("models failed: %s", jsonString(e))
	}
	seen := map[string]bool{}
	for i, m := range list.Models {
		if m.ID == "" || seen[m.ID] {
			t.Errorf("models[%d] has an empty or repeated id %q", i, m.ID)
		}
		seen[m.ID] = true
		if err := checkModelCapabilities(m); err != nil {
			t.Errorf("models[%d] (%s): %v", i, m.ID, err)
		}
	}
}

var canonicalReasoningLevels = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

func checkModelCapabilities(m protocol.Model) error {
	c := m.Capabilities
	if c == nil {
		return nil
	}
	if c.DeprecatedAt < 0 {
		return fmt.Errorf("negative deprecated_at %d", c.DeprecatedAt)
	}
	if len(c.ReasoningLevels) > 0 && !c.Reasoning {
		return fmt.Errorf("reasoning_levels %v present with reasoning=false", c.ReasoningLevels)
	}
	seen := map[string]bool{}
	for _, lvl := range c.ReasoningLevels {
		if !slices.Contains(canonicalReasoningLevels, lvl) {
			return fmt.Errorf("unknown reasoning level %q", lvl)
		}
		if seen[lvl] {
			return fmt.Errorf("duplicate reasoning level %q", lvl)
		}
		seen[lvl] = true
	}
	return nil
}

func (k *kit) check(t *testing.T) {
	ext := k.start(t)
	run := func(s Scenario) (*protocol.CheckResult, *llm.Error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		return ext.Check(ctx, k.target.Prepare(t, s).Account)
	}
	res, e := run(ScenarioText)
	if !host.ChecksAccounts(ext.Info()) {
		if e == nil || e.Code != llm.CodeUnsupported {
			t.Errorf("check on an extension that does not list it got %s, want error %s", jsonString(e), llm.CodeUnsupported)
		}
		return
	}
	unsupported := e != nil && e.Code == llm.CodeUnsupported
	if e != nil && !unsupported {
		t.Errorf("check of a working account got %s, want a result or error %s", jsonString(e), llm.CodeUnsupported)
	} else if e == nil && res == nil {
		t.Error("check of a working account returned neither a result nor an error")
	}
	_, e = run(ScenarioAuthFailed)
	switch {
	case unsupported:
		if e == nil || e.Code != llm.CodeUnsupported {
			t.Errorf("check of a refused account got %s, want error %s as for the working one", jsonString(e), llm.CodeUnsupported)
		}
	case e == nil || e.Code != llm.CodeAuth:
		t.Errorf("check of a refused account got %s, want error %s", jsonString(e), llm.CodeAuth)
	}
}

func (k *kit) quota(t *testing.T) {
	ext := k.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if info := ext.Info(); slices.Contains(info.Operations, protocol.OpUseReset) && !host.UsesResets(info) {
		t.Errorf("describe lists use_reset, but reports protocol minor %d, below %d", info.ProtocolMinor, protocol.ResetMinor)
	}
	account := k.target.Prepare(t, ScenarioText).Account
	q, e := ext.Quota(ctx, account)
	if !host.ReportsQuota(ext.Info()) {
		if e == nil || e.Code != llm.CodeUnsupported {
			t.Errorf("quota on an extension that does not list it got %s, want error %s", jsonString(e), llm.CodeUnsupported)
		}
		return
	}
	if e != nil {
		if e.Code == "" || e.Message == "" {
			t.Errorf("quota failed with an error without a code or message: %s", jsonString(e))
		}
		return
	}
	seen := map[string]bool{}
	for i, l := range q.Limits {
		if l.ID == "" || seen[l.ID] {
			t.Errorf("limits[%d] has an empty or repeated id %q", i, l.ID)
		}
		seen[l.ID] = true
		if l.UsedPercent != nil && (*l.UsedPercent < 0 || *l.UsedPercent > 100) {
			t.Errorf("limits[%d] (%s) used_percent %v is not from 0 to 100", i, l.ID, *l.UsedPercent)
		}
		if l.Feature && len(l.Models) > 0 {
			t.Errorf("limits[%d] (%s) is a feature's limit and lists models %v; a feature's limit lists none", i, l.ID, l.Models)
		}
	}
	seen = map[string]bool{}
	for i, r := range q.Resets {
		if r.ID == "" || seen[r.ID] {
			t.Errorf("resets[%d] has an empty or repeated id %q", i, r.ID)
		}
		seen[r.ID] = true
	}
}

const aliveWait = 20 * time.Second

func accountClosedMinorError(info protocol.Info) error {
	if info.ProtocolMinor >= host.AccountClosedMinor {
		return nil
	}
	return fmt.Errorf("the extension reports protocol 0.%d; account_closed needs at least 0.%d", info.ProtocolMinor, host.AccountClosedMinor)
}

func aliveMinorError(info protocol.Info, quiet bool) error {
	if !quiet || info.ProtocolMinor >= host.AliveMinor {
		return nil
	}
	return fmt.Errorf("the extension reports protocol 0.%d; a quiet target must report at least 0.%d for alive frames", info.ProtocolMinor, host.AliveMinor)
}

func (k *kit) alive(t *testing.T) {
	ext := k.start(t)
	if !k.target.Quiet {
		t.Skip("the fixture does not arrange ScenarioQuiet (Target.Quiet)")
	}
	if err := aliveMinorError(ext.Info(), k.target.Quiet); err != nil {
		t.Fatal(err)
	}
	setup := k.target.Prepare(t, ScenarioQuiet)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := ext.Generate(ctx, setup.Account, request(true))
	defer s.Close()
	text := make(chan struct{})
	events := make(chan llm.Event, 64)
	go func() {
		defer close(events)
		sawText := false
		for {
			ev := s.Next()
			if ev.Type == llm.EventTextDelta && !sawText {
				sawText = true
				close(text)
			}
			events <- ev
			if ev.Terminal() {
				return
			}
		}
	}()
	select {
	case <-text:
	case <-time.After(wait):
		t.Fatal("the quiet reply sent no text")
	}
	deadline := time.Now().Add(aliveWait)
	for s.Alives() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("no alive frame within %s of quiet upstream bytes", aliveWait)
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	var last llm.Event
	for ev := range events {
		last = ev
	}
	if last.Type != llm.EventError || last.Error.Code != llm.CodeCancelled {
		t.Errorf("after cancelling, the quiet reply ended with %s, want error %s", jsonString(last), llm.CodeCancelled)
	}
}

func (k *kit) attach(t *testing.T) {
	if info := k.start(t).Info(); !host.Attaches(info) {
		t.Skipf("the extension does not list %s with protocol 0.%d or later", protocol.OpAttach, host.AttachMinor)
	}
	prepare, generates := k.prepareAttached, k.generatesAttached
	t.Run("ready", func(t *testing.T) {
		g := prepare(t)
		if st := g.Status(); st.State != host.StateActive {
			t.Errorf("after attach.ready: %+v; want active", st)
		}
	})
	t.Run("configure", func(t *testing.T) {
		g := prepare(t)
		rest := k.target.Settings
		if len(rest) > 0 {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			rest = []json.RawMessage{json.RawMessage(`{}`), json.RawMessage(`{}`)}
		}
		for _, s := range rest {
			g.Configure(host.Settings{Values: s})
		}
		if k.target.Configured != nil {
			want := compactJSON(rest[len(rest)-1])
			deadline := time.Now().Add(wait)
			for got := compactJSON(k.target.Configured(t)); got != want; got = compactJSON(k.target.Configured(t)) {
				if time.Now().After(deadline) {
					t.Fatalf("the extension took %s last; want %s, the last settings sent", got, want)
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		generates(t, g)
		if st := g.Status(); st.State != host.StateActive || st.Restarts != 0 || st.LastError != "" {
			t.Errorf("after configure frames: %+v; want it still active, with no restart", st)
		}
	})
	t.Run("close", k.attachClose)
}

func (k *kit) prepareAttached(t *testing.T) *host.Managed {
	t.Helper()
	start := time.Now()
	g, err := host.Prepare(k.target.Manifest, 1, host.DefaultPolicy(), k.options(t))
	if err != nil {
		t.Fatalf("starting the extension with its attach connection: %v", err)
	}
	t.Cleanup(g.Stop)
	if took := time.Since(start); took > wait {
		t.Errorf("the start with attach took %s", took)
	}
	return g
}

func (k *kit) generatesAttached(t *testing.T, g *host.Managed) {
	t.Helper()
	if !k.provider() {
		k.servesAttached(t, g)
		return
	}
	setup := k.target.Prepare(t, ScenarioText)
	if host.ReadsOnlyQuota(g.Info()) {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		if _, e := g.Quota(ctx, setup.Account); e != nil && (e.Code == "" || e.Message == "") {
			t.Errorf("a quota read failed with an error without a code or message: %s", jsonString(e))
		}
		return
	}
	s := g.Generate(context.Background(), setup.Account, request(false))
	defer s.Close()
	evs := collect(t, s)
	if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
		t.Errorf("a call ended with %s", jsonString(last))
	}
}

func (k *kit) attachClose(t *testing.T) {
	if k.target.Closed == nil {
		t.Skip("the fixture does not report whether the extension saw core close its attach connection (Target.Closed)")
	}
	g := k.prepareAttached(t)
	if !g.Acquire() {
		t.Fatal("no lease on a new generation")
	}
	done := make(chan struct{})
	g.Drain(func() { close(done) })
	k.generatesAttached(t, g)
	if st := g.Status(); st.State != host.StateDraining || st.LastError != "" {
		t.Errorf("after core closed the attach connection: %+v; want it draining, with no error", st)
	}
	deadline := time.Now().Add(wait)
	for !k.target.Closed(t) {
		if time.Now().After(deadline) {
			t.Fatalf("the extension did not see its attach connection close within %s of the drain", wait)
		}
		time.Sleep(20 * time.Millisecond)
	}
	g.Release()
	select {
	case <-done:
	case <-time.After(2 * wait):
		t.Fatal("the drained extension did not stop")
	}
}

func compactJSON(b json.RawMessage) string {
	var out bytes.Buffer
	if json.Compact(&out, b) != nil {
		return string(b)
	}
	return out.String()
}
