package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/payload"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func echoProxy() {
	_ = sdk.Upstream(&http.Transport{})
	err := sdk.Serve(sdk.Extension{
		ID:      "hosttest/echo-proxy",
		Version: "0.0.0",
		Generate: func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
			msg := "cannot reach " + call.Account.ProxyURL
			for _, k := range slices.Sorted(maps.Keys(call.Account.Headers)) {
				msg += " " + k + "=" + call.Account.Headers[k]
			}
			if info, _ := sdk.UpstreamInfo(ctx); info.Payload != nil {
				b, _ := json.Marshal(info.Payload)
				msg += " payload=" + string(b)
			}
			fmt.Fprintf(os.Stderr, "proxy is %q\n%s\nproxy done %s\n", call.Account.ProxyURL, msg, call.Account.ID)
			return &llm.Error{Code: llm.CodeUnavailable, Message: msg}
		},
	})
	if err != nil {
		os.Exit(1)
	}
}

const testProxyPassword = "proxy-pass-Secret-31"

func TestCallCarriesProxyWithoutLeakingItsPassword(t *testing.T) {
	global := "socks5://user:" + testProxyPassword + "@127.0.0.1:1080"
	log := &syncBuffer{}
	ext, err := Start(filepath.Join(fakePackage(t, "echo-proxy"), ManifestFile), Options{Log: log, ProxyURL: func() string { return global }})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	for _, c := range []struct{ id, own, want string }{
		{"inherits", "", "socks5://" + protocol.Redacted + "@127.0.0.1:1080"},
		{"own", "http://127.0.0.1:3128", "http://127.0.0.1:3128"},
		{"direct", "DIRECT", ""},
	} {
		s := ext.Generate(context.Background(), protocol.Account{ID: c.id, ProxyURL: c.own}, llm.Request{Model: "m"})
		ev := s.Next()
		s.Close()
		log.waitFor(t, "proxy done "+c.id)
		if ev.Type != llm.EventError || ev.Error.Message != "cannot reach "+c.want {
			t.Errorf("account %s: event %+v, want the error naming %q", c.id, ev, c.want)
		}
	}
	if out := log.String(); strings.Contains(out, testProxyPassword) || !strings.Contains(out, `proxy is "socks5://`+protocol.Redacted+`@127.0.0.1:1080"`) {
		t.Errorf("the log holds the proxy's password, or not the proxy:\n%s", out)
	}
}

func TestOldExtensionGetsNoProxiedCall(t *testing.T) {
	ext, err := Start(filepath.Join(fakePackage(t, "session-bad-frame"), ManifestFile), Options{Log: &syncBuffer{},
		ProxyURL: func() string { return "http://127.0.0.1:3128" }})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	s := ext.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "m"})
	ev := s.Next()
	s.Close()
	if ev.Type != llm.EventError || ev.Error.Code != llm.CodeUnsupported || ev.Error.Scope != llm.ScopeCredential || !ev.Error.Retryable {
		t.Fatalf("event %+v, want a retryable unsupported error for the account", ev)
	}
	s = ext.Generate(context.Background(), protocol.Account{ID: "a", ProxyURL: "none"}, llm.Request{Model: "m"})
	ev = s.Next()
	s.Close()
	if ev.Type != llm.EventError || ev.Error.Code != llm.CodeExtensionCrashed {
		t.Fatalf("direct call: event %+v, want the extension's hang-up", ev)
	}
}

func echoSecrets() {
	_ = sdk.Upstream(&http.Transport{})
	echo := func(proxy string) error {
		u, err := url.Parse(proxy)
		if err != nil || u.User == nil {
			return err
		}
		pass, _ := u.User.Password()
		written, _, _ := strings.Cut(strings.SplitN(proxy, "://", 2)[1], "@")
		_, writtenPass, _ := strings.Cut(written, ":")
		msg := strings.Join([]string{
			`keep: password bypass reverse proxy {"n": 1}`,
			"written " + written,
			"decoded " + u.User.Username() + ":" + pass,
			"basic " + base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+pass)),
			"pass " + pass,
			"written-pass " + writtenPass,
			"user " + u.User.Username(),
		}, " | ")
		fmt.Fprintf(os.Stderr, "echo: %s\n", msg)
		return &llm.Error{Code: llm.CodeUnavailable, Message: msg}
	}
	err := sdk.Serve(sdk.Extension{
		ID:      "hosttest/echo-secrets",
		Version: "0.0.0",
		Generate: func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
			return echo(call.Account.ProxyURL)
		},
		LoginMethods: []protocol.LoginMethod{{Method: "echo", Kind: "device"}},
		Login: func(_ context.Context, call sdk.LoginCall, _ *sdk.LoginSession) (*protocol.Grant, error) {
			return nil, echo(call.Account.ProxyURL)
		},
	})
	if err != nil {
		os.Exit(1)
	}
}

func TestLoginProxyPasswordIsRemovedFromTheLoginsError(t *testing.T) {
	const pass = "Login-Proxy-Secret-58"
	log := &syncBuffer{}
	ext, err := Start(filepath.Join(fakePackage(t, "echo-secrets"), ManifestFile), Options{Log: log,
		ProxyURL: func() string { return "http://127.0.0.1:3128" }})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	login := ext.Login(context.Background(), protocol.Account{ID: "a", ProxyURL: "socks5://operator-account:" + pass + "@127.0.0.1:1080"},
		protocol.Login{Method: "echo"})
	defer login.Close()
	e := login.Next().Error
	if e == nil || !strings.Contains(e.Message, "keep: ") || !strings.Contains(e.Message, protocol.Redacted) {
		t.Fatalf("login: %+v; want the extension's error with the proxy's password removed", e)
	}
	login.Close()
	log.waitForAny(t, "output left out", "[hosttest/echo-secrets] echo: ")
	basic := base64.StdEncoding.EncodeToString([]byte("operator-account:" + pass))
	for where, s := range map[string]string{"the login's error": e.Message, "the log": log.String()} {
		for _, secret := range []string{pass, "operator-account", basic} {
			if strings.Contains(s, secret) {
				t.Errorf("%s holds %q: %s", where, secret, s)
			}
		}
	}
}

func TestProxySecretRedaction(t *testing.T) {
	const keep = `keep: password bypass reverse proxy {"n": 1}`
	for _, c := range []struct{ name, proxy, want string }{
		{"short password", "http://user:pass@127.0.0.1:3128",
			keep + " | written [redacted] | decoded [redacted] | basic [redacted] | pass pass | written-pass pass | user user"},
		{"one-digit password", "http://u:1@127.0.0.1:3128",
			keep + " | written [redacted] | decoded [redacted] | basic [redacted] | pass 1 | written-pass 1 | user u"},
		{"long password", "http://alice:Long-Proxy-Secret-7@127.0.0.1:3128",
			keep + " | written [redacted] | decoded [redacted] | basic [redacted] | pass [redacted] | written-pass [redacted] | user alice"},
		{"encoded password", "http://alice:p%40ss-Long-Secret@127.0.0.1:3128",
			keep + " | written [redacted] | decoded [redacted] | basic [redacted] | pass [redacted] | written-pass [redacted] | user alice"},
		{"long user name", "http://operator-account:x@127.0.0.1:3128",
			keep + " | written [redacted] | decoded [redacted] | basic [redacted] | pass x | written-pass x | user [redacted]"},
		{"short user name only", "http://alice@127.0.0.1:3128",
			keep + " | written alice | decoded alice: | basic [redacted] | pass  | written-pass  | user alice"},
		{"short user name only, a word of the reply", "http://proxy@127.0.0.1:3128",
			keep + " | written proxy | decoded proxy: | basic [redacted] | pass  | written-pass  | user proxy"},
		{"long user name only", "http://tok_0123456789abcdef@127.0.0.1:3128",
			keep + " | written [redacted] | decoded [redacted] | basic [redacted] | pass  | written-pass  | user [redacted]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			log := &syncBuffer{}
			ext, err := Start(filepath.Join(fakePackage(t, "echo-secrets"), ManifestFile), Options{Log: log})
			if err != nil {
				t.Fatal(err)
			}
			defer ext.Stop()
			s := ext.Generate(context.Background(), protocol.Account{ID: "a", ProxyURL: c.proxy}, llm.Request{Model: "m"})
			ev := s.Next()
			s.Close()
			reply := c.want
			if c.name == "long password" {
				reply = strings.Replace(c.want, "reverse proxy", "reverse [redacted]", 1)
			}
			if ev.Type != llm.EventError || ev.Error.Message != reply {
				t.Errorf("reply:\n got %+v\nwant error %q", ev, reply)
			}
			log.waitFor(t, "echo: "+c.want)
		})
	}
}

func refreshOddReply() {
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	exitWhenStdinCloses()
	for {
		conn, err := ln.Accept()
		if err != nil {
			os.Exit(0)
		}
		go func() {
			defer conn.Close()
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult},
					Info: &protocol.Info{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: protocol.Minor,
						Operations: []string{protocol.OpRefresh}}})
			case protocol.OpRefresh:
				u, _ := url.Parse(call.Account.ProxyURL)
				pass, _ := u.User.Password()
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: "odd-" + pass}})
			}
		}()
	}
}

func TestRefreshUnexpectedReplyHidesProxyPassword(t *testing.T) {
	const pass = "Refresh-Proxy-Secret-42"
	ext, err := Start(filepath.Join(fakePackage(t, "refresh-odd-reply"), ManifestFile), Options{Log: &syncBuffer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	account := protocol.Account{ID: "a", ProxyURL: "http://alice:" + pass + "@127.0.0.1:3128",
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "refresh-token-0123456789"}}
	_, lerr := ext.Refresh(context.Background(), account, protocol.RefreshScheduled)
	if lerr == nil || lerr.Code != llm.CodeExtensionProtocol || !strings.Contains(lerr.Message, "odd-"+protocol.Redacted) {
		t.Fatalf("error %+v, want a protocol error naming the reply with the password removed", lerr)
	}
	if strings.Contains(lerr.Message, pass) {
		t.Errorf("the error holds the proxy's password: %q", lerr.Message)
	}
}

func TestHeldOutboundDoesNotCollideWithAccountID(t *testing.T) {
	const (
		pass   = "Held-Proxy-Secret-9"
		header = "Held-Header-Secret-9"
	)
	e := &Extension{info: protocol.Info{ProtocolMinor: protocol.Minor}}
	secrets := []string{pass, header}
	for _, id := range []string{"a proxy", "a upstream"} {
		oldKey, newKey := "old-key-of-"+id+"-account-1", "new-key-of-"+id+"-account-2"
		e.held.add(id, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: oldKey})
		e.held.add(id, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: newKey})
		secrets = append(secrets, oldKey, newKey)
	}
	if _, perr := e.outbound(&protocol.Account{ID: "a", ProxyURL: "http://alice:" + pass + "@127.0.0.1:3128", Headers: map[string]string{"X-Gateway-Key": header}}, nil); perr != nil {
		t.Fatal(perr)
	}
	for _, secret := range secrets {
		if got := e.held.String("leak " + secret); got != "leak "+protocol.Redacted {
			t.Errorf("held output %q still holds %q", got, secret)
		}
	}
}

const testHeaderSecret = "header-Secret-value-47"

func TestCallCarriesHeadersWithoutLeakingSecrets(t *testing.T) {
	log := &syncBuffer{}
	ext, err := Start(filepath.Join(fakePackage(t, "echo-proxy"), ManifestFile), Options{Log: log})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	s := ext.Generate(context.Background(), protocol.Account{ID: "h", Headers: map[string]string{"X-Gateway-Key": testHeaderSecret, "X-Title": "plain-title"}}, llm.Request{Model: "m"})
	ev := s.Next()
	s.Close()
	log.waitFor(t, "proxy done h")
	if want := "cannot reach  " + protocol.Redacted + " X-Title=plain-title"; ev.Type != llm.EventError || ev.Error.Message != want {
		t.Errorf("event %+v, want the error %q", ev, want)
	}
	if out := log.String(); strings.Contains(out, testHeaderSecret) || !strings.Contains(out, protocol.Redacted+" X-Title=plain-title") {
		t.Errorf("the log holds the secret header value, or not the headers:\n%s", out)
	}
}

func TestCallFillsCopiedHeaders(t *testing.T) {
	const session = "client-session-value-58"
	ext, err := Start(filepath.Join(fakePackage(t, "echo-proxy"), ManifestFile), Options{Log: &syncBuffer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	account := protocol.Account{ID: "c", Headers: map[string]string{"X-Title": "plain-title", "X-Trace": "$x-client-trace",
		"X-Session-Copy": "$X-Client-Session", "X-Absent": "$X-Not-Sent"}}
	client := http.Header{"X-Client-Trace": {"trace-1"}, "X-Client-Session": {session}, "X-Unnamed": {"unnamed-1"},
		"Authorization": {"Bearer client-key-1"}}
	for _, c := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"client request", WithPayloadClient(context.Background(), "m", client), "cannot reach  " + protocol.Redacted + " X-Title=plain-title X-Trace=trace-1"},
		{"no client request", context.Background(), "cannot reach  X-Title=plain-title"},
	} {
		s := ext.Generate(c.ctx, account, llm.Request{Model: "m"})
		ev := s.Next()
		s.Close()
		if ev.Type != llm.EventError || ev.Error.Message != c.want {
			t.Errorf("%s: event %+v, want the error %q", c.name, ev, c.want)
		}
	}
	if account.Headers["X-Trace"] != "$x-client-trace" {
		t.Error("the call changed the account it was given")
	}
}

func TestShortSecretHeaderValueRemovedNextToItsName(t *testing.T) {
	ext, err := Start(filepath.Join(fakePackage(t, "echo-proxy"), ManifestFile), Options{Log: &syncBuffer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	for _, c := range []struct {
		name, value, want string
	}{
		{"short value", "1", "cannot reach  " + protocol.Redacted},
		{"long value", testHeaderSecret, "cannot reach  " + protocol.Redacted},
	} {
		s := ext.Generate(context.Background(), protocol.Account{ID: "s", Headers: map[string]string{"X-Gateway-Key": c.value}}, llm.Request{Model: "m"})
		ev := s.Next()
		s.Close()
		if ev.Type != llm.EventError || ev.Error.Message != c.want {
			t.Errorf("%s: event %+v, want the error %q", c.name, ev, c.want)
		}
	}
}

func TestOldExtensionGetsNoCallWithHeaders(t *testing.T) {
	ext, err := Start(filepath.Join(fakePackage(t, "session-bad-frame"), ManifestFile), Options{Log: &syncBuffer{}})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	s := ext.Generate(context.Background(), protocol.Account{ID: "a", Headers: map[string]string{"X-Gateway-Key": testHeaderSecret}}, llm.Request{Model: "m"})
	ev := s.Next()
	s.Close()
	if ev.Type != llm.EventError || ev.Error.Code != llm.CodeUnsupported || ev.Error.Scope != llm.ScopeCredential || !ev.Error.Retryable ||
		!strings.Contains(ev.Error.Message, "headers") || strings.Contains(ev.Error.Message, testHeaderSecret) {
		t.Fatalf("event %+v, want a retryable unsupported error for the account that names headers", ev)
	}
	s = ext.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "m"})
	ev = s.Next()
	s.Close()
	if ev.Type != llm.EventError || ev.Error.Code != llm.CodeExtensionCrashed {
		t.Fatalf("call without headers: event %+v, want the extension's hang-up", ev)
	}
}

var testRules = &payload.Rules{Override: []payload.Rule{
	{Models: []payload.Model{{Name: "alias-*"}}, Params: map[string]any{"a": 1}},
	{Models: []payload.Model{{Name: "m", Protocol: "echo-proxy", FromProtocol: "openai", Headers: map[string]string{"X-Tier": "go*"}, Exist: []string{"tools"}}},
		Params: map[string]any{"b": 1}},
	{Models: []payload.Model{{Name: "m", Protocol: "codex"}}, Params: map[string]any{"c": 1}},
	{Models: []payload.Model{{Name: "alias-x(high)"}}, Params: map[string]any{"d": 1}},
	{Models: []payload.Model{{Name: "m", FromProtocol: "claude"}}, Params: map[string]any{"e": 1}},
}}

func TestCallCarriesMatchingPayloadRules(t *testing.T) {
	ext, err := Start(filepath.Join(fakePackage(t, "echo-proxy"), ManifestFile), Options{Log: &syncBuffer{},
		Payload: func() *payload.Rules { return testRules }})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	req := llm.Request{Model: "m", Options: llm.Options{ThinkingSuffix: "high"}, Native: &llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(`{}`)}}
	ctx := WithPayloadClient(context.Background(), "alias-x(high)", http.Header{"X-Tier": {"gold"}})
	s := ext.Generate(ctx, protocol.Account{ID: "p"}, req)
	ev := s.Next()
	s.Close()
	want := `cannot reach  payload={"override":[{"models":[{}],"params":{"a":1}},{"models":[{"exist":["tools"]}],"params":{"b":1}},{"models":[{}],"params":{"d":1}}]}`
	if ev.Type != llm.EventError || ev.Error.Message != want {
		t.Errorf("event %+v, want the error %q", ev, want)
	}
	s = ext.Generate(context.Background(), protocol.Account{ID: "p"}, llm.Request{Model: "m"})
	ev = s.Next()
	s.Close()
	if want := "cannot reach "; ev.Type != llm.EventError || ev.Error.Message != want {
		t.Errorf("without the client: event %+v, want the error %q", ev, want)
	}
}

func TestOldExtensionGetsNoCallWithPayloadRules(t *testing.T) {
	rules := &payload.Rules{Filter: []payload.FilterRule{{Models: []payload.Model{{Name: "m"}}, Params: []string{"x"}}}}
	ext, err := Start(filepath.Join(fakePackage(t, "session-bad-frame"), ManifestFile), Options{Log: &syncBuffer{},
		Payload: func() *payload.Rules { return rules }})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	s := ext.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "m"})
	ev := s.Next()
	s.Close()
	if ev.Type != llm.EventError || ev.Error.Code != llm.CodeUnsupported || ev.Error.Scope != llm.ScopeCredential || !ev.Error.Retryable ||
		!strings.Contains(ev.Error.Message, "payload rules") {
		t.Fatalf("event %+v, want a retryable unsupported error for the account that names payload rules", ev)
	}
	s = ext.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "other"})
	ev = s.Next()
	s.Close()
	if ev.Type != llm.EventError || ev.Error.Code != llm.CodeExtensionCrashed {
		t.Fatalf("call no rule matches: event %+v, want the extension's hang-up", ev)
	}
}

func TestResolveTimeouts(t *testing.T) {
	ms := func(v int64) *int64 { return &v }
	global := &protocol.Timeouts{HeaderMS: ms(1000), IdleMS: ms(2000)}
	e := &Extension{
		info: protocol.Info{ProtocolMinor: protocol.Minor},
		opts: Options{Timeouts: func() *protocol.Timeouts { return global }},
	}

	acct := protocol.Account{ID: "a", Timeouts: &protocol.Timeouts{HeaderMS: ms(0)}}
	e.resolveTimeouts(&acct, defaultHeaderTimeoutMS, true)
	if acct.Timeouts == nil || *acct.Timeouts.HeaderMS != 0 || *acct.Timeouts.IdleMS != 2000 || *acct.Timeouts.TotalMS != defaultTotalTimeoutMS {
		t.Fatalf("resolved = %+v, want header=0 idle=2000 total=%d", acct.Timeouts, defaultTotalTimeoutMS)
	}

	for _, tc := range []struct {
		name   string
		own    *protocol.Timeouts
		global *protocol.Timeouts
		stream bool
		header *int64
		watch  int64
	}{
		{"streamed keeps the header default", nil, &protocol.Timeouts{TotalMS: ms(90_000)}, true, ms(defaultHeaderTimeoutMS), defaultHeaderTimeoutMS},
		{"not streamed with no header limit set leaves it to the extension", nil, &protocol.Timeouts{TotalMS: ms(90_000)}, false, nil, 90_000},
		{"not streamed with the default total", nil, nil, false, nil, defaultTotalTimeoutMS},
		{"not streamed, header set in routing", nil, &protocol.Timeouts{HeaderMS: ms(7_000)}, false, ms(7_000), 7_000},
		{"not streamed, header set on the account", &protocol.Timeouts{HeaderMS: ms(8_000)}, nil, false, ms(8_000), 8_000},
		{"not streamed, header turned off", &protocol.Timeouts{HeaderMS: ms(0)}, nil, false, ms(0), 0},
	} {
		ext := &Extension{
			info: protocol.Info{ProtocolMinor: protocol.Minor},
			opts: Options{Timeouts: func() *protocol.Timeouts { return tc.global }},
		}
		a := protocol.Account{ID: "a", Timeouts: tc.own}
		watch := ext.resolveTimeouts(&a, defaultHeaderTimeoutMS, tc.stream)
		switch {
		case tc.header == nil && a.Timeouts.HeaderMS != nil:
			t.Errorf("%s: header_ms = %d, want none sent", tc.name, *a.Timeouts.HeaderMS)
		case tc.header != nil && (a.Timeouts.HeaderMS == nil || *a.Timeouts.HeaderMS != *tc.header):
			t.Errorf("%s: header_ms = %v, want %d", tc.name, a.Timeouts.HeaderMS, *tc.header)
		}
		if watch == nil || watch.HeaderMS == nil || *watch.HeaderMS != tc.watch {
			t.Errorf("%s: watchdog header = %+v, want %d", tc.name, watch, tc.watch)
		}
		if tc.global != nil && tc.global.TotalMS != nil && a.Timeouts.HeaderMS == tc.global.TotalMS {
			t.Errorf("%s: header_ms shares the routing config's total_ms", tc.name)
		}
	}

	mebibyte := &llm.Native{Body: make([]byte, 1<<20)}
	for _, tc := range []struct {
		name string
		op   string
		late bool
		req  llm.Request
		want int64
	}{
		{"a streamed call routing could move on from", protocol.OpGenerate, false, llm.Request{Stream: true, MayMoveOn: true}, 60_000},
		{"the same with 1 MiB to read", protocol.OpGenerate, false, llm.Request{Stream: true, MayMoveOn: true, Native: mebibyte}, 92_768},
		{"the same from an upstream that sends headers with the reply", protocol.OpGenerate, true, llm.Request{Stream: true, MayMoveOn: true}, 180_000},
		{"a streamed call with nowhere else to go", protocol.OpGenerate, false, llm.Request{Stream: true}, 300_000},
		{"a call that is not streamed and could move on", protocol.OpGenerate, false, llm.Request{MayMoveOn: true}, 180_000},
		{"the last call that is not streamed", protocol.OpGenerate, true, llm.Request{}, 0},
		{"token counting routing could move on from", protocol.OpCountTokens, false, llm.Request{MayMoveOn: true}, 0},
		{"an endpoint call routing could move on from", protocol.OpEndpoint, true, llm.Request{MayMoveOn: true}, 0},
	} {
		ext := &Extension{info: protocol.Info{ProtocolMinor: protocol.Minor, HeadersWithReply: tc.late}}
		a := protocol.Account{ID: "a"}
		wait, bound := ext.headerWaitMS(tc.op, tc.req)
		ext.resolveTimeouts(&a, wait, bound)
		var got int64
		if a.Timeouts.HeaderMS != nil {
			got = *a.Timeouts.HeaderMS
		}
		if got != tc.want {
			t.Errorf("%s: header_ms = %d, want %d", tc.name, got, tc.want)
		}
	}

	before := &Extension{
		info: protocol.Info{ProtocolMinor: HeaderLeftOutMinor - 1},
		opts: Options{Timeouts: func() *protocol.Timeouts { return &protocol.Timeouts{TotalMS: ms(90_000)} }},
	}
	acctBefore := protocol.Account{ID: "a"}
	before.resolveTimeouts(&acctBefore, 0, false)
	if h := acctBefore.Timeouts.HeaderMS; h == nil || *h != 90_000 {
		t.Errorf("an extension below minor %d got header_ms %v for a request that is not streamed, want total_ms as before", HeaderLeftOutMinor, h)
	}
	acctMovable := protocol.Account{ID: "a"}
	wait, bound := before.headerWaitMS(protocol.OpGenerate, llm.Request{MayMoveOn: true})
	before.resolveTimeouts(&acctMovable, wait, bound)
	if h := acctMovable.Timeouts.HeaderMS; h == nil || *h != thinkingWaitMS {
		t.Errorf("an extension below minor %d got header_ms %v for a request that is not streamed and could move on, want %d", HeaderLeftOutMinor, h, thinkingWaitMS)
	}

	old := &Extension{
		info: protocol.Info{ProtocolMinor: timeoutsMinor - 1},
		opts: Options{Timeouts: func() *protocol.Timeouts { return global }},
	}
	acctOld := protocol.Account{ID: "a", Timeouts: &protocol.Timeouts{HeaderMS: ms(100)}}
	old.resolveTimeouts(&acctOld, defaultHeaderTimeoutMS, true)
	if acctOld.Timeouts != nil {
		t.Errorf("old extension got timeouts %+v, want nil", acctOld.Timeouts)
	}
}

func TestExtensionBeforeRemovalsNeverGetsEmptyHeaders(t *testing.T) {
	for _, minor := range []int{headersMinor, RemoveHeadersMinor - 1} {
		e := &Extension{info: protocol.Info{ProtocolMinor: minor}}
		configured := map[string]string{"X-Keep": "1", "X-Trace": "", "User-Agent": ""}
		account := &protocol.Account{ID: "a", Headers: configured}
		if _, perr := e.outbound(account, nil); perr != nil {
			t.Fatalf("minor %d: %v", minor, perr)
		}
		if want := map[string]string{"X-Keep": "1"}; !maps.Equal(account.Headers, want) {
			t.Errorf("minor %d: the call carries %v, want %v", minor, account.Headers, want)
		}
		if want := map[string]string{"X-Keep": "1", "X-Trace": "", "User-Agent": ""}; !maps.Equal(configured, want) {
			t.Errorf("minor %d: the caller's map became %v", minor, configured)
		}
	}
}

func TestExtensionBeforeRemovalsStillGetsWhatIsLeftOfCopiedHeaders(t *testing.T) {
	e := &Extension{info: protocol.Info{ProtocolMinor: RemoveHeadersMinor - 1}}
	account := &protocol.Account{ID: "a", Headers: map[string]string{"X-Trace": "$x-client-trace", "X-Drop": "", "X-Absent": "$x-not-sent"}}
	if _, perr := e.outbound(account, http.Header{"X-Client-Trace": {"trace-1"}}); perr != nil {
		t.Fatal(perr)
	}
	if want := map[string]string{"X-Trace": "trace-1"}; !maps.Equal(account.Headers, want) {
		t.Fatalf("the call carries %v, want %v", account.Headers, want)
	}
}

func TestExtensionBeforeHeadersIsNotRefusedForAnAccountWhoseOnlyHeadersAreRemovals(t *testing.T) {
	e := &Extension{info: protocol.Info{ProtocolMinor: headersMinor - 1}, manifest: &Manifest{ID: "hosttest/old"}}
	account := &protocol.Account{ID: "a", Headers: map[string]string{"X-Trace": ""}}
	if _, perr := e.outbound(account, nil); perr != nil {
		t.Fatalf("the extension was refused over a header it would never have been sent: %v", perr)
	}
	if len(account.Headers) != 0 {
		t.Fatalf("the call carries %v, want none", account.Headers)
	}
	account = &protocol.Account{ID: "a", Headers: map[string]string{"X-Trace": "", "X-Keep": "1"}}
	if _, perr := e.outbound(account, nil); perr == nil || perr.Code != llm.CodeUnsupported {
		t.Fatalf("an account with a real header was not refused: %v", perr)
	}
}

func TestExtensionWithRemovalsGetsEmptyHeadersAsRemovals(t *testing.T) {
	e := &Extension{info: protocol.Info{ProtocolMinor: RemoveHeadersMinor}}
	configured := map[string]string{"X-Keep": "1", "X-Trace": "", "User-Agent": ""}
	account := &protocol.Account{ID: "a", Headers: configured}
	if _, perr := e.outbound(account, nil); perr != nil {
		t.Fatal(perr)
	}
	if want := map[string]string{"X-Keep": "1", "X-Trace": "", "User-Agent": ""}; !maps.Equal(account.Headers, want) {
		t.Fatalf("the call carries %v, want %v", account.Headers, want)
	}
}
