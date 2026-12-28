package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/hooks"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/scrub"
	"github.com/stdotwork/pluxy/sdk/format"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/payload"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/protocol/nativeonly"
)

const waitDelay = time.Second

const maxHandshakeLine = 4096

type Options struct {
	Versions        []int
	StartTimeout    time.Duration
	StopTimeout     time.Duration
	Log             io.Writer
	ProxyURL        func() string
	Timeouts        func() *protocol.Timeouts
	Payload         func() *payload.Rules
	SettingsSecrets func(settings []byte) []string
	HideConfigKeys  func(llm.Event) llm.Event
	Settings        func(m *Manifest) (Settings, error)
	StateChanged    func()
	Host            HostCalls
	ReplyQuota      func(extension, account string, q *protocol.Quota, read time.Time)

	generation uint64

	controlLimit  time.Duration
	loginLimit    time.Duration
	hostCallLimit time.Duration
	uiDataLimit   time.Duration

	beforeHandshakeWait func(deadline time.Time)
	beforeProgramStart  func()
}

type Extension struct {
	manifest *Manifest
	info     protocol.Info
	opts     Options
	proc     *childProcess
	stdin    io.WriteCloser
	socket   string
	dir      string
	exited   chan struct{}
	waitErr  error
	ended    atomic.Bool
	cutOff   chan struct{}
	cutOnce  sync.Once
	calls    atomic.Uint64
	stopOnce sync.Once
	held     held
	out      output
	redact   redactors
	attach   *attachment
	hooks    *hookPool
	failOnce sync.Once
	failure  atomic.Pointer[string]

	startTook time.Duration

	secretsMemo settingsSecretsMemo
}

type held struct {
	mu       sync.Mutex
	by       map[string][]heldCredential
	out      map[string][]heldCredential
	settings map[string][]heldCredential
	pins     int
	replaced []*protocol.Credential
	overflow bool
	redact   *protocol.Redactor
	gen      atomic.Uint64
	pkgRev   atomic.Uint64
	pkgLate  *lateRedactor
}

const maxReplaced = 256

type heldCredential struct {
	key string
	c   *protocol.Credential
}

func (h *held) add(owner string, c *protocol.Credential) { h.record(&h.by, owner, c, 2) }

func (h *held) addOutbound(account string, c *protocol.Credential) { h.record(&h.out, account, c, 2) }

func (h *held) addSettings(account string, c *protocol.Credential) bool {
	return h.record(&h.settings, account, c, 0)
}

func (h *held) record(m *map[string][]heldCredential, owner string, c *protocol.Credential, n int) bool {
	if c == nil {
		return false
	}
	b, _ := json.Marshal(c)
	h.mu.Lock()
	defer h.mu.Unlock()
	list := (*m)[owner]
	if n == 0 && slices.ContainsFunc(list, func(hc heldCredential) bool { return hc.key == string(b) }) ||
		len(list) > 0 && list[len(list)-1].key == string(b) {
		return false
	}
	if *m == nil {
		*m = map[string][]heldCredential{}
	}
	cc := *c
	list = append(list, heldCredential{string(b), &cc})
	if n > 0 && len(list) > n {
		if h.pins > 0 && !h.overflow {
			for _, hc := range list[:len(list)-n] {
				h.replaced = append(h.replaced, hc.c)
			}
			if len(h.replaced) > maxReplaced {
				h.replaced, h.overflow = nil, true
			}
		}
		list = list[len(list)-n:]
	}
	(*m)[owner] = list
	h.rebuild()
	return true
}

func (h *held) rebuild() {
	all := slices.Clone(h.replaced)
	for _, by := range []map[string][]heldCredential{h.by, h.out, h.settings} {
		for _, l := range by {
			for _, hc := range l {
				all = append(all, hc.c)
			}
		}
	}
	h.redact = protocol.NewRedactor(all...)
	h.gen.Add(1)
}

func (h *held) pin() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pins++
}

func (h *held) unpin() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pins--; h.pins == 0 {
		h.overflow = false
		if h.replaced != nil {
			h.replaced = nil
			h.rebuild()
		}
	}
}

func (h *held) redactor() (*protocol.Redactor, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.redact, h.overflow
}

func (e *Extension) holdAccount(a protocol.Account) ([]*protocol.Credential, uint64) {
	rev := e.held.pkgRev.Load()
	c := e.secretOnly(a.Credential)
	e.held.add(a.ID, c)
	return append([]*protocol.Credential{c, e.holdSettings(a)}, e.held.packageSecrets()...), rev
}

func (e *Extension) holdSettings(a protocol.Account) *protocol.Credential {
	if e.opts.SettingsSecrets == nil || len(a.Settings) == 0 {
		return nil
	}
	c := secretsCredential(e.settingsSecrets(a))
	e.held.addSettings(a.ID, c)
	return c
}

type settingsSecretsMemo struct {
	mu sync.Mutex
	by map[string]memoSettingsSecrets
}

type memoSettingsSecrets struct {
	settings []byte
	secrets  []string
}

func (e *Extension) settingsSecrets(a protocol.Account) []string {
	if a.ID == "" {
		return e.opts.SettingsSecrets(a.Settings)
	}
	e.secretsMemo.mu.Lock()
	m, ok := e.secretsMemo.by[a.ID]
	e.secretsMemo.mu.Unlock()
	if ok && bytes.Equal(m.settings, a.Settings) {
		return m.secrets
	}
	m = memoSettingsSecrets{settings: slices.Clone(a.Settings), secrets: e.opts.SettingsSecrets(a.Settings)}
	e.secretsMemo.mu.Lock()
	if e.secretsMemo.by == nil {
		e.secretsMemo.by = map[string]memoSettingsSecrets{}
	}
	e.secretsMemo.by[a.ID] = m
	e.secretsMemo.mu.Unlock()
	return m.secrets
}

type redactors struct {
	mu sync.Mutex
	by map[string]keyedRedactor
}

type keyedRedactor struct {
	creds []*protocol.Credential
	r     *protocol.Redactor
}

func (k keyedRedactor) holds(cs []*protocol.Credential) bool {
	return slices.EqualFunc(k.creds, cs, func(a, b *protocol.Credential) bool {
		return a == nil && b == nil || a != nil && b != nil && sameCredential(a, b)
	})
}

func (e *Extension) redactorFor(slot string, cs ...*protocol.Credential) *protocol.Redactor {
	e.redact.mu.Lock()
	k, ok := e.redact.by[slot]
	e.redact.mu.Unlock()
	if ok && k.holds(cs) {
		return k.r
	}
	k = keyedRedactor{creds: make([]*protocol.Credential, len(cs)), r: protocol.NewRedactor(cs...)}
	for i, c := range cs {
		if c != nil {
			cc := *c
			cc.Data = slices.Clone(c.Data)
			k.creds[i] = &cc
		}
	}
	e.redact.mu.Lock()
	if e.redact.by == nil {
		e.redact.by = map[string]keyedRedactor{}
	}
	e.redact.by[slot] = k
	e.redact.mu.Unlock()
	return k.r
}

func (e *Extension) accountRedactor(account protocol.Account, proxy *protocol.Credential) *liveRedactor {
	creds, rev := e.holdAccount(account)
	return e.live(e.redactorFor("account "+account.ID, append(creds, proxy)...), rev)
}

func (h *held) String(s string) string {
	h.mu.Lock()
	r := h.redact
	h.mu.Unlock()
	return r.String(s)
}

func Start(manifestPath string, opts Options) (*Extension, error) {
	m, err := LoadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	if len(opts.Versions) == 0 {
		opts.Versions = []int{protocol.Version}
	}
	if opts.StartTimeout == 0 {
		opts.StartTimeout = 10 * time.Second
	}
	if opts.StopTimeout == 0 {
		opts.StopTimeout = 5 * time.Second
	}
	if opts.Log == nil {
		opts.Log = os.Stderr
	}
	common := false
	for _, v := range m.Protocol {
		common = common || slices.Contains(opts.Versions, v)
	}
	if !common {
		return nil, fmt.Errorf("extension %s speaks protocol %v; core speaks %v", m.ID, m.Protocol, opts.Versions)
	}
	prog, err := m.Program()
	if err != nil {
		return nil, err
	}
	for _, base := range SocketBases() {
		sweepOnce(base)
	}
	dir, err := makeSocketDir()
	if err != nil {
		return nil, err
	}
	e := &Extension{manifest: m, opts: opts, dir: dir, socket: dir + string(os.PathSeparator) + extSocket, exited: make(chan struct{}), cutOff: make(chan struct{})}
	deadline, err := e.start(prog)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	if err := e.describe(deadline); err != nil {
		e.abort()
		return nil, err
	}
	if len(m.Listens()) > 0 && !ServesHostCalls(e.info) {
		e.abort()
		return nil, fmt.Errorf("extension %s listens to events, but its program does not take them: its describe must list %q and report protocol_minor %d or more", m.ID, protocol.OpAttach, protocol.HostMinor)
	}
	if m.programPieces() && !ServesPieces(e.info) {
		e.abort()
		return nil, fmt.Errorf("extension %s declares pieces whose data its program gives, but its program does not serve them: its describe must list %q and report protocol_minor %d or more", m.ID, protocol.OpAttach, protocol.UIMinor)
	}
	if Attaches(e.info) {
		if err := e.attachTo(deadline); err != nil {
			e.abort()
			return nil, err
		}
	}
	routes := !m.Contributions().Routing.Empty()
	if routes && !ServesRoutes(e.info) {
		e.abort()
		return nil, fmt.Errorf("extension %s declares routing strategies or virtual models, but its program does not serve them: its describe must list %q and %q and report protocol_minor %d or more", m.ID, protocol.OpHook, protocol.OpRoute, protocol.RouteMinor)
	}
	if decls := m.Contributions().Commands; len(decls) > 0 {
		if err := checkCommands(m.ID, decls, e.info); err != nil {
			e.abort()
			return nil, err
		}
	}
	if len(m.Contributions().Hooks) > 0 || routes {
		if !ServesHooks(e.info) {
			e.abort()
			return nil, fmt.Errorf("extension %s declares hooks, but its program does not serve them: its describe must list %q and report protocol_minor %d or more", m.ID, protocol.OpHook, HookMinor)
		}
		if hooks.NeedsNativeMinor(m.Contributions().Hooks) && e.info.ProtocolMinor < protocol.NativeMinor {
			e.abort()
			return nil, fmt.Errorf("extension %s declares a hook with the field %s or with formats on a hook that is not a request transform, which its program must report protocol_minor %d or more to take", m.ID, hooks.FieldNative, protocol.NativeMinor)
		}
		e.hooks = newHookPool(e)
		e.hooks.warm()
		go func() {
			<-e.exited
			e.hooks.close()
		}()
	}
	return e, nil
}

func (e *Extension) abort() {
	e.Kill()
	<-e.exited
}

func (e *Extension) start(prog string) (time.Time, error) {
	began := time.Now()
	versions := make([]string, len(e.opts.Versions))
	for i, v := range e.opts.Versions {
		versions[i] = strconv.Itoa(v)
	}
	cmd := exec.Command(prog)
	cmd.Dir = e.manifest.dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		protocol.EnvProtocolVersions + "=" + strings.Join(versions, ","),
		protocol.EnvSocket + "=" + e.socket,
		protocol.EnvExtensionID + "=" + e.manifest.ID,
	}
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "SYSTEMROOT="+os.Getenv("SYSTEMROOT"))
	}
	if v := os.Getenv(protocol.EnvTestLoginHosts); v != "" {
		cmd.Env = append(cmd.Env, protocol.EnvTestLoginHosts+"="+v)
	}
	if v := os.Getenv(protocol.EnvTestTimeScale); v != "" {
		cmd.Env = append(cmd.Env, protocol.EnvTestTimeScale+"="+v)
	}
	if v, ok := os.LookupEnv("TZ"); ok {
		cmd.Env = append(cmd.Env, "TZ="+v)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return time.Time{}, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return time.Time{}, err
	}
	cmd.Stdin = inR
	cmd.Stdout = outW
	e.out = output{w: e.opts.Log, held: &e.held, prefix: "[" + e.manifest.ID + "] "}
	cmd.Stderr = &lineLogger{out: &e.out, prefix: "[" + e.manifest.ID + "] "}
	cmd.WaitDelay = waitDelay
	if e.opts.beforeProgramStart != nil {
		e.opts.beforeProgramStart()
	}
	proc, err := startProcess(cmd)
	inR.Close()
	outW.Close()
	if err != nil {
		inW.Close()
		outR.Close()
		return time.Time{}, fmt.Errorf("starting extension %s: %w", e.manifest.ID, err)
	}
	e.proc, e.stdin = proc, inW
	e.startTook = time.Since(began)
	deadline := time.Now().Add(e.opts.StartTimeout)

	type handshake struct {
		line string
		err  error
	}
	lines := make(chan handshake, 1)
	go func() {
		defer outR.Close()
		r := bufio.NewReaderSize(outR, maxHandshakeLine)
		line, err := r.ReadSlice('\n')
		lines <- handshake{string(line), err}
		_, _ = io.Copy(&lineLogger{out: &e.out, prefix: "[" + e.manifest.ID + " stdout] "}, r)
	}()
	go func() {
		e.waitErr = proc.wait()
		e.ended.Store(true)
		os.RemoveAll(e.dir)
		close(e.exited)
	}()

	if e.opts.beforeHandshakeWait != nil {
		e.opts.beforeHandshakeWait(deadline)
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case h := <-lines:
		if h.err == nil && !time.Now().Before(deadline) {
			err := e.startLimitError("sent no handshake", "readable, read after the limit")
			e.abort()
			return time.Time{}, err
		}
		switch {
		case h.err == nil:
			if err := e.checkHandshake(h.line); err != nil {
				e.abort()
				return time.Time{}, err
			}
			return deadline, nil
		case errors.Is(h.err, bufio.ErrBufferFull):
			e.abort()
			return time.Time{}, fmt.Errorf("extension %s: handshake line is longer than %d bytes", e.manifest.ID, maxHandshakeLine)
		}
		select {
		case <-e.exited:
			return time.Time{}, fmt.Errorf("extension %s exited before its handshake: %v", e.manifest.ID, e.waitErr)
		case <-timer.C:
			err := e.startLimitError("closed its stdout without a handshake and did not exit", "not readable, stdout closed")
			e.abort()
			return time.Time{}, err
		}
	case <-timer.C:
		handshake := "not read"
		select {
		case h := <-lines:
			if h.err == nil {
				handshake = "readable, read after the limit"
			} else {
				handshake = "not readable, stdout closed"
			}
		default:
			if n, ok := unreadBytes(outR); ok && n > 0 {
				handshake = fmt.Sprintf("not read, %d bytes waiting in its stdout", n)
			} else if ok {
				handshake = "not read, no bytes waiting in its stdout"
			}
		}
		err := e.startLimitError("sent no handshake", handshake)
		e.abort()
		return time.Time{}, err
	}
}

func (e *Extension) startLimitError(what, handshake string) error {
	details := append([]string{"starting its process took " + e.startTook.String(), "handshake: " + handshake}, processState(e.PID())...)
	return fmt.Errorf("extension %s %s within %s (%s)", e.manifest.ID, what, e.opts.StartTimeout, strings.Join(details, "; "))
}

func processState(pid int) []string {
	if pid <= 0 {
		return nil
	}
	var out []string
	proc := "/proc/" + strconv.Itoa(pid) + "/"
	if b, err := private.ReadFile(proc + "stat"); err == nil {
		if i := bytes.LastIndexByte(b, ')'); i >= 0 {
			if f := strings.Fields(string(b[i+1:])); len(f) > 0 {
				out = append(out, "process state "+f[0])
			}
		}
	}
	if b, err := private.ReadFile(proc + "wchan"); err == nil {
		if w := strings.TrimSpace(string(b)); w != "" {
			out = append(out, "wchan "+w)
		}
	}
	return out
}

func (e *Extension) checkHandshake(line string) error {
	version, _, addr, err := protocol.ParseHandshake(line)
	if err == nil && !slices.Contains(e.opts.Versions, version) {
		err = fmt.Errorf("extension chose protocol %d, which core did not offer", version)
	}
	if err == nil && addr != e.socket {
		err = fmt.Errorf("extension listens on %q, not on the socket core gave it", addr)
	}
	if err != nil {
		return fmt.Errorf("extension %s: %w", e.manifest.ID, err)
	}
	return nil
}

func (e *Extension) describe(deadline time.Time) error {
	err := e.describeCall(deadline)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return e.startLimitError("did not answer describe", "read in time")
	}
	return err
}

func (e *Extension) describeCall(deadline time.Time) error {
	info, err := e.askDescribe(deadline)
	if err != nil {
		return err
	}
	e.info = info
	return nil
}

func (e *Extension) Describe(timeout time.Duration) (protocol.Info, error) {
	return e.askDescribe(time.Now().Add(timeout))
}

func (e *Extension) askDescribe(deadline time.Time) (protocol.Info, error) {
	d := net.Dialer{Deadline: deadline}
	conn, err := d.Dial("unix", e.socket)
	if err != nil {
		return protocol.Info{}, fmt.Errorf("extension %s: describe: %w", e.manifest.ID, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: protocol.OpDescribe}); err != nil {
		return protocol.Info{}, fmt.Errorf("extension %s: describe: %w", e.manifest.ID, err)
	}
	var reply protocol.Reply
	if err := protocol.ReadFrame(conn, &reply); err != nil {
		return protocol.Info{}, fmt.Errorf("extension %s: describe: %w", e.manifest.ID, err)
	}
	if reply.Type != protocol.TypeDescribeResult || reply.Info == nil {
		return protocol.Info{}, fmt.Errorf("extension %s: describe returned %q", e.manifest.ID, reply.Type)
	}
	if reply.Info.ID != e.manifest.ID {
		return protocol.Info{}, fmt.Errorf("extension %s describes itself as %q", e.manifest.ID, reply.Info.ID)
	}
	return declared(*reply.Info), nil
}

func (e *Extension) nextID() string {
	return "c-" + strconv.FormatUint(e.calls.Add(1), 10)
}

func (e *Extension) Manifest() *Manifest { return e.manifest }

func (e *Extension) Info() protocol.Info { return e.info }

func (e *Extension) Exited() <-chan struct{} { return e.exited }

func (e *Extension) ExitError() error {
	<-e.exited
	return e.waitErr
}

func (e *Extension) PID() int {
	return e.proc.pid()
}

func (e *Extension) connect(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", e.socket)
	if err != nil && e.socketGone() {
		e.cutOnce.Do(func() { close(e.cutOff) })
	}
	return conn, err
}

func (e *Extension) socketGone() bool {
	_, err := os.Lstat(e.socket)
	return errors.Is(err, fs.ErrNotExist) && !e.ended.Load()
}

func (e *Extension) Kill() {
	e.proc.kill()
}

func (e *Extension) Stop() {
	e.stopOnce.Do(func() {
		e.detach()
		if e.stdin != nil {
			e.stdin.Close()
		}
		select {
		case <-e.exited:
		case <-time.After(e.opts.StopTimeout):
			e.Kill()
			<-e.exited
		}
	})
	<-e.exited
}

func (e *Extension) Generate(ctx context.Context, account protocol.Account, req llm.Request) *Stream {
	return e.call(ctx, protocol.OpGenerate, account, req)
}

func CountsTokens(info protocol.Info) bool {
	return info.ProtocolMinor >= 2 && slices.Contains(info.Operations, protocol.OpCountTokens)
}

func (e *Extension) CountTokens(ctx context.Context, account protocol.Account, req llm.Request) *Stream {
	if !CountsTokens(e.info) {
		return cannotCount(e.manifest.ID)
	}
	return e.call(ctx, protocol.OpCountTokens, account, req)
}

const nativeOnlyMinor = 27

func ParsesNative(info protocol.Info) bool {
	return info.ProtocolMinor >= nativeOnlyMinor && info.NativeParser == format.ParserVersion
}

func ServesEndpoints(info protocol.Info) bool {
	return info.ProtocolMinor >= 7 && slices.Contains(info.Operations, protocol.OpEndpoint)
}

func (e *Extension) Endpoint(ctx context.Context, account protocol.Account, req llm.Request) *Stream {
	if !ServesEndpoints(e.info) {
		return servesNoEndpoints(e.manifest.ID, req)
	}
	if req.Native != nil && (req.Native.Format == llm.FormatGeminiEmbedContent || req.Native.Format == llm.FormatGeminiBatchEmbedContents) && e.info.ProtocolMinor < GeminiEmbeddingsMinor {
		return servesNoEndpoints(e.manifest.ID, req)
	}
	return e.call(ctx, protocol.OpEndpoint, account, req)
}

func servesNoEndpoints(id string, req llm.Request) *Stream {
	name := ""
	if req.Native != nil {
		name = req.Native.Format
	}
	s := &Stream{}
	s.fail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
		Message: fmt.Sprintf("extension %s does not serve %s", id, name)})
	return s
}

func cannotCount(id string) *Stream {
	s := &Stream{}
	s.fail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
		Message: fmt.Sprintf("extension %s does not count tokens", id)})
	return s
}

func (e *Extension) call(ctx context.Context, op string, account protocol.Account, req llm.Request) *Stream {
	select {
	case <-e.exited:
		return failed(llm.CodeExtensionUnavailable, fmt.Sprintf("extension %s is not running", e.manifest.ID))
	default:
	}
	var contextEdits json.RawMessage
	if (op == protocol.OpGenerate || op == protocol.OpCountTokens) && e.manifest.ID != "pluxy/claude" {
		req, contextEdits = anthropicmessages.ApplyContextEditing(req)
	}
	proxy, perr := e.outbound(&account, clientHeaders(ctx))
	if perr != nil {
		s := &Stream{}
		s.fail(perr)
		return s
	}
	headerWait, bound := e.headerWaitMS(op, req)
	watch := e.resolveTimeouts(&account, headerWait, bound)
	rules, perr := e.payload(ctx, req, payloadMinor)
	if perr != nil {
		s := &Stream{}
		s.fail(perr)
		return s
	}
	req, lost := downgradeToolResults(e.info.ProtocolMinor, e.manifest.ID, req)
	if perr := refuseDowngrade(e.manifest.ID, e.info.ProtocolMinor, req, lost); perr != nil {
		s := &Stream{}
		s.fail(perr)
		return s
	}
	req, allowedErr := downgradeAllowedTools(e.info.ProtocolMinor, req)
	if allowedErr != nil {
		s := &Stream{}
		s.fail(allowedErr)
		return s
	}
	req, tierLost := downgradeServiceTier(e.info.ProtocolMinor, e.manifest.ID, req)
	if perr := refuseServiceTier(e.manifest.ID, e.info.ProtocolMinor, req, tierLost); perr != nil {
		s := &Stream{}
		s.fail(perr)
		return s
	}
	lost = append(lost, tierLost...)
	req, candLost := downgradeCandidateCount(e.info.ProtocolMinor, e.manifest.ID, req)
	if perr := refuseCandidateCount(e.manifest.ID, e.info.ProtocolMinor, req, candLost); perr != nil {
		s := &Stream{}
		s.fail(perr)
		return s
	}
	lost = append(lost, candLost...)
	req, topKLost := downgradeTopKModalities(e.info.ProtocolMinor, e.manifest.ID, req)
	if perr := refuseTopKModalities(e.manifest.ID, e.info.ProtocolMinor, req, topKLost); perr != nil {
		s := &Stream{}
		s.fail(perr)
		return s
	}
	lost = append(lost, topKLost...)
	req = downgradeWebSearch(e.info.ProtocolMinor, req)
	req = downgradeCodeExecution(e.info.ProtocolMinor, req)
	redact := e.accountRedactor(account, proxy)
	conn, err := e.connect(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return failed(llm.CodeCancelled, "the request was cancelled")
		}
		return failed(llm.CodeExtensionUnavailable, fmt.Sprintf("extension %s is not reachable: %v", e.manifest.ID, err))
	}
	s := &Stream{conn: conn, ctx: ctx, ext: e, redact: redact, pieces: e.accountPieces(account), capture: capture(ctx, e.info), account: account.ID, lost: lost, contextEdits: contextEdits}
	alive := e.info.ProtocolMinor >= AliveMinor
	if alive {
		s.watch = watchdog(watch, req.Stream)
		if e.info.ProtocolMinor >= AliveOnHeadersMinor {
			s.first = firstFrameLimit(watch)
		}
	}
	if op == protocol.OpEndpoint {
		s.body = redact.Body()
	}
	s.stop = context.AfterFunc(ctx, func() { conn.Close() })
	s.join.Allowed = op == protocol.OpGenerate && e.info.ProtocolMinor >= protocol.RawPartsMinor
	call := protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: op, Account: &account, Request: &req, Capture: s.capture != nil, Payload: rules, Alive: alive,
		RawParts: s.join.Allowed}
	if op == protocol.OpGenerate && ParsesNative(e.info) && nativeonly.Can(req) {
		sent := nativeonly.Strip(req)
		call.Request, call.NativeOnly = &sent, true
	}
	if err := protocol.WriteFrame(conn, call); err != nil {
		if errors.Is(err, protocol.ErrFrameTooLarge) {
			s.fail(&llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusRequestEntityTooLarge, Scope: llm.ScopeRequest,
				Message: "request is too large to pass to the provider extension"})
			return s
		}
		s.fail(s.readError(err))
	}
	return s
}

type Stream struct {
	conn         net.Conn
	frames       *protocol.FrameReader
	reply        protocol.Reply
	ctx          context.Context
	ext          *Extension
	redact       *liveRedactor
	body         *liveBody
	stop         func() bool
	seq          llm.Sequence
	final        *llm.Event
	onClose      func()
	capture      CaptureFunc
	account      string
	watch        time.Duration
	first        time.Duration
	limit        time.Duration
	live         bool
	timed        bool
	started      bool
	alives       atomic.Int64
	closed       atomic.Bool
	pieces       pieces
	held         heldCapture
	lost         []llm.Loss
	join         protocol.RawJoin
	contextEdits json.RawMessage
}

type progressKey struct{}

type Progress struct {
	Replying bool
	Upload   *protocol.Upload
}

func WithProgress(ctx context.Context, progress func(Progress)) context.Context {
	return context.WithValue(ctx, progressKey{}, progress)
}

func reportProgress(ctx context.Context, reply *protocol.Reply) {
	if progress, ok := ctx.Value(progressKey{}).(func(Progress)); ok {
		progress(Progress{Replying: reply.Type != protocol.TypeAlive, Upload: reply.Upload})
	}
}

func (s *Stream) Alives() int { return int(s.alives.Load()) }

func failed(code, msg string) *Stream {
	s := &Stream{}
	s.fail(&llm.Error{Code: code, Message: msg})
	return s
}

func (s *Stream) fail(e *llm.Error) {
	ev := llm.Event{Type: llm.EventError, Error: e}
	s.final = &ev
	s.Close()
}

func (s *Stream) Next() llm.Event {
	if s.final != nil {
		return s.last()
	}
	reply := &s.reply
	defer func() { *reply = protocol.Reply{} }()
	for {
		if err := s.read(reply); err != nil {
			e := s.readError(err)
			if e.Code == llm.CodeExtensionCrashed && s.join.Waiting() {
				e = s.ext.protocolError(rawPartsCut)
			}
			s.fail(e)
			return s.last()
		}
		if reply.Type != protocol.TypeDiagnostic {
			s.live = true
			reportProgress(s.ctx, reply)
		}
		if reply.Type == protocol.TypeAlive {
			s.alives.Add(1)
		} else if reply.Type == protocol.TypeDiagnostic {
			if s.capture != nil && reply.Diagnostic != nil {
				s.held.hold(s.redact.diagnostic(*reply.Diagnostic))
			}
		} else if part, err := s.join.Take(&reply.Event); err != nil {
			s.fail(s.ext.joinError(s.redact, err))
			return s.last()
		} else if !part {
			break
		}
		*reply = protocol.Reply{}
	}
	if err := s.seq.Check(reply.Event); err != nil {
		s.fail(redacted(s.redact, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s broke the protocol: %v", s.ext.manifest.ID, err)}))
		return s.last()
	}
	if reply.Type == llm.EventResponseStart {
		s.started = true
	}
	if s.body != nil && reply.Event.Type == llm.EventResponseStart && reply.Event.Response != nil {
		resp := *reply.Event.Response
		raw, err := s.ext.endpointReplyRaw(resp.Raw)
		if err != nil {
			s.fail(redacted(s.redact, s.ext.protocolError(err.Error())))
			return s.last()
		}
		resp.Raw = raw
		reply.Event.Response = &resp
	}
	reply.Event = s.ext.takeQuota(s.account, reply.Event, s.redact, s.pieces)
	if s.body != nil && reply.Event.Type == llm.EventNative {
		var piece string
		if json.Unmarshal(reply.Event.Raw, &piece) == nil {
			ev := reply.Event
			ev.Raw = nil
			ev = s.redact.Event(ev)
			if out := s.body.Write(piece); out != piece {
				ev.Raw = bodyPiece(out)
			} else {
				ev.Raw = reply.Event.Raw
			}
			return s.carry(ev)
		}
	}
	ev := s.carry(withLosses(s.ext.normalizeEvent(s.pieces.event(s.redact.Event(reply.Event))), s.lost))
	if ev.Terminal() {
		if ev.Type == llm.EventFinish {
			s.held.succeed()
		}
		s.final = new(ev)
		s.Close()
		return s.last()
	}
	return ev
}

func (s *Stream) carry(ev llm.Event) llm.Event {
	if ev.Type != llm.EventResponseStart || len(s.contextEdits) == 0 {
		return ev
	}
	info := llm.ResponseInfo{}
	if ev.Response != nil {
		info = *ev.Response
	}
	info.ContextEdits = s.contextEdits
	ev.Response = &info
	return ev
}

func (s *Stream) last() llm.Event {
	if rest := s.body.Flush(); rest != "" && s.final.Type == llm.EventFinish {
		return llm.Event{Type: llm.EventNative, Raw: bodyPiece(rest)}
	}
	return *s.final
}

func bodyPiece(text string) json.RawMessage {
	b, _ := json.Marshal(text)
	return b
}

func (s *Stream) read(reply *protocol.Reply) error {
	if s.closed.Load() || (s.ctx != nil && s.ctx.Err() != nil) {
		return net.ErrClosed
	}
	s.limit = s.watch
	if !s.live && s.first > 0 {
		s.limit = s.first
	}
	if s.limit > 0 {
		_ = s.conn.SetReadDeadline(time.Now().Add(s.limit))
		s.timed = true
	} else if s.timed {
		_ = s.conn.SetReadDeadline(time.Time{})
		s.timed = false
	}
	if s.frames == nil {
		s.frames = protocol.NewFrameReader(s.conn)
	}
	return s.frames.Read(reply)
}

func (s *Stream) readError(err error) *llm.Error {
	if s.ctx != nil && s.ctx.Err() != nil {
		return &llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"}
	}
	if s.limit > 0 && errors.Is(err, os.ErrDeadlineExceeded) {
		return s.ext.timedOut(s.account, s.limit, s.started)
	}
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	if errors.Is(err, protocol.ErrFrameTooLarge) || errors.As(err, &se) || errors.As(err, &te) {
		return redacted(s.redact, &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s sent a bad frame: %v", s.ext.manifest.ID, err)})
	}
	return &llm.Error{Code: llm.CodeExtensionCrashed, Message: fmt.Sprintf("extension %s ended the call without finishing it", s.ext.manifest.ID)}
}

func (s *Stream) whenClosed(f func()) {
	if s.closed.Load() {
		f()
		return
	}
	s.onClose = f
}

func (s *Stream) Close() {
	s.closed.Store(true)
	if s.onClose != nil {
		defer s.onClose()
	}
	ds, failed := s.held.take()
	for _, d := range ds {
		s.capture(s.account, s.pieces.diagnostic(d, failed))
	}
	if s.stop != nil {
		s.stop()
	}
	if s.conn != nil {
		s.conn.Close()
	}
}

const maxLogLine = 64 << 10

const maxHeldOutput = 1 << 20

const heldLineCost = 64

type output struct {
	mu      sync.Mutex
	w       io.Writer
	held    *held
	prefix  string
	holds   []int
	base    int
	queue   []heldLine
	size    int
	dropped int
	failed  int
}

type heldLine struct {
	prefix, text string
	failed       bool
}

func (o *output) line(prefix, text string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch cost := len(text) + heldLineCost; {
	case len(o.holds) == 0:
		o.write(prefix, text)
	case o.dropped > 0:
		o.dropped++
	case o.overflowed():
		o.dropQueue()
		o.leaveOut(1, overflowNote)
	case o.size+cost > maxHeldOutput:
		o.leaveOut(1, sizeNote)
	default:
		o.queue = append(o.queue, heldLine{prefix: prefix, text: text})
		o.size += cost
	}
}

var (
	sizeNote = fmt.Sprintf("the output held while a refresh or login runs passed its limit of %d bytes, counting %d for each line besides its text; the rest of the held output is left out until it ends",
		maxHeldOutput, heldLineCost)
	overflowNote = fmt.Sprintf("more than %d credentials were replaced while a refresh or login runs; all of the held output is left out until it ends", maxReplaced)
	failedNote   = "a refresh or login ended without a credential; the output held while it ran is left out"
)

func (o *output) overflowed() bool {
	_, overflow := o.held.redactor()
	return overflow
}

func (o *output) leaveOut(n int, note string) {
	if o.dropped == 0 {
		o.note(note)
	}
	o.dropped += n
}

func (o *output) note(note string) { fmt.Fprintf(o.w, "%s(%s)\n", o.prefix, note) }

func (o *output) core(text string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	fmt.Fprintf(o.w, "%s%s\n", o.prefix, text)
}

func (o *output) dropQueue() {
	if len(o.queue) > 0 {
		if o.dropped > 0 {
			o.note(overflowNote)
		}
		o.leaveOut(len(o.queue), overflowNote)
	}
	o.base += len(o.queue)
	o.queue, o.size = nil, 0
}

func (o *output) write(prefix, text string) {
	fmt.Fprintf(o.w, "%s%s\n", prefix, o.held.String(text))
}

func (o *output) hold() (release func(minted bool)) {
	o.mu.Lock()
	start := o.base + len(o.queue)
	o.holds = append(o.holds, start)
	o.held.pin()
	o.mu.Unlock()
	var once sync.Once
	return func(minted bool) { once.Do(func() { o.release(start, minted) }) }
}

func (o *output) release(start int, minted bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	defer o.held.unpin()
	i := slices.Index(o.holds, start)
	o.holds = slices.Delete(o.holds, i, i+1)
	if !minted {
		o.failQueue(start)
	}
	r, overflow := o.held.redactor()
	if overflow {
		o.dropQueue()
	}
	n := len(o.queue)
	if len(o.holds) > 0 {
		n = max(0, min(n, o.holds[0]-o.base))
	}
	for _, l := range o.queue[:n] {
		o.size -= len(l.text) + heldLineCost
		if l.failed {
			o.failed++
			continue
		}
		fmt.Fprintf(o.w, "%s%s\n", l.prefix, r.String(l.text))
	}
	o.queue, o.base = o.queue[n:], o.base+n
	if len(o.holds) > 0 {
		return
	}
	if left := o.dropped + o.failed; left > 0 {
		fmt.Fprintf(o.w, "%s(%d lines of output left out)\n", o.prefix, left)
	}
	o.queue, o.size, o.dropped, o.failed = nil, 0, 0, 0
}

func (o *output) failQueue(start int) {
	marked := false
	for i := max(0, start-o.base); i < len(o.queue); i++ {
		marked = marked || !o.queue[i].failed
		o.queue[i].failed = true
	}
	if marked {
		o.note(failedNote)
	}
}

type lineLogger struct {
	mu     sync.Mutex
	out    *output
	prefix string
	buf    []byte
	skip   bool
}

func (l *lineLogger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		switch {
		case l.skip:
		case i > maxLogLine:
			l.longLine()
		default:
			l.out.line(l.prefix, string(l.buf[:i]))
		}
		l.skip = false
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > maxLogLine {
		if !l.skip {
			l.longLine()
		}
		l.skip = true
		l.buf = l.buf[:0]
	}
	return len(p), nil
}

func (l *lineLogger) longLine() {
	l.out.line(l.prefix, fmt.Sprintf("(a line longer than %d bytes, not logged)", maxLogLine))
}

const AccountClosedMinor = 20

const CitationsMinor = 31

const SearchQueriesMinor = 48

const CacheWrite1hMinor = 62

const ReportedCostMinor = 64

const ReasoningFieldMinor = 65

const CodeExecutionsMinor = 32

const OutputMediaMinor = 33

const RateLimitHeadersMinor = 34

const CodexRateLimitHeadersMinor = 50

const GeminiEmbeddingsMinor = 36

const UnifiedRateLimitHeadersMinor = 60

func hasRateLimitHeader(h map[string]string, name func(string) bool) bool {
	for k := range h {
		if name(k) {
			return true
		}
	}
	return false
}

var rateLimitHeaderGates = []struct {
	minor int
	name  func(string) bool
}{
	{CodexRateLimitHeadersMinor, llm.CodexRateLimitHeaderName},
	{UnifiedRateLimitHeadersMinor, llm.AnthropicUnifiedRateLimitHeaderName},
}

func (e *Extension) normalizeEvent(ev llm.Event) llm.Event {
	if e == nil {
		return ev
	}
	if e.info.ProtocolMinor < CitationsMinor {
		ev.Citations = nil
		ev.Sources = nil
	}
	if e.info.ProtocolMinor < SearchQueriesMinor {
		ev.SearchQueries = nil
	}
	if e.info.ProtocolMinor < CacheWrite1hMinor {
		if ev.Usage != nil && ev.Usage.CacheWrite1hInputTokens != nil {
			usageCopy := *ev.Usage
			usageCopy.CacheWrite1hInputTokens = nil
			ev.Usage = &usageCopy
		}
		if ev.Error != nil && ev.Error.Usage != nil && ev.Error.Usage.CacheWrite1hInputTokens != nil {
			errCopy, usageCopy := *ev.Error, *ev.Error.Usage
			usageCopy.CacheWrite1hInputTokens = nil
			errCopy.Usage = &usageCopy
			ev.Error = &errCopy
		}
	}
	if e.info.ProtocolMinor < ReportedCostMinor {
		if ev.Usage != nil && ev.Usage.CostUSD != nil {
			usageCopy := *ev.Usage
			usageCopy.CostUSD = nil
			ev.Usage = &usageCopy
		}
		if ev.Error != nil && ev.Error.Usage != nil && ev.Error.Usage.CostUSD != nil {
			errCopy, usageCopy := *ev.Error, *ev.Error.Usage
			usageCopy.CostUSD = nil
			errCopy.Usage = &usageCopy
			ev.Error = &errCopy
		}
	}
	if e.info.ProtocolMinor < ReasoningFieldMinor && ev.Item != nil && ev.Item.ReasoningField != "" {
		itemCopy := *ev.Item
		itemCopy.ReasoningField = ""
		ev.Item = &itemCopy
	}
	if e.info.ProtocolMinor < CodeExecutionsMinor {
		ev.CodeExecutions = nil
	}
	if e.info.ProtocolMinor < OutputMediaMinor {
		ev.Media = nil
		if ev.Type == llm.EventMedia && len(ev.Raw) > 0 {
			ev.Type = llm.EventNative
		}
	}
	if e.info.ProtocolMinor < CandidatesMinor {
		ev.Candidate = nil
		if ev.Type == llm.EventCandidate && len(ev.Raw) > 0 {
			ev.Type = llm.EventNative
		}
	}
	if e.info.ProtocolMinor < RateLimitHeadersMinor {
		if ev.Response != nil && len(ev.Response.Headers) > 0 {
			respCopy := *ev.Response
			respCopy.Headers = nil
			ev.Response = &respCopy
		}
		if ev.Error != nil && len(ev.Error.Headers) > 0 {
			errCopy := *ev.Error
			errCopy.Headers = nil
			ev.Error = &errCopy
		}
	}
	for _, gate := range rateLimitHeaderGates {
		if e.info.ProtocolMinor >= gate.minor {
			continue
		}
		if ev.Response != nil && hasRateLimitHeader(ev.Response.Headers, gate.name) {
			respCopy := *ev.Response
			respCopy.Headers = llm.WithoutRateLimitHeaders(respCopy.Headers, gate.name)
			ev.Response = &respCopy
		}
		if ev.Error != nil && hasRateLimitHeader(ev.Error.Headers, gate.name) {
			errCopy := *ev.Error
			errCopy.Headers = llm.WithoutRateLimitHeaders(errCopy.Headers, gate.name)
			ev.Error = &errCopy
		}
	}
	if ev.Type != llm.EventError || ev.Error == nil {
		return ev
	}
	if e.opts.HideConfigKeys != nil {
		ev = e.opts.HideConfigKeys(ev)
	}
	ev.Error = scrub.Error(ev.Error)
	if e.info.ProtocolMinor < AccountClosedMinor && ev.Error.Code == llm.CodeAccountClosed {
		ev.Error.Code = llm.CodePermission
	}
	return ev
}
