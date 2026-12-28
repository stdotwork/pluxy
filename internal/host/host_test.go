package host

import (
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
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var platformFakes = map[string]func(){}

func TestMain(m *testing.M) {
	if mode, ok := strings.CutPrefix(os.Getenv(protocol.EnvExtensionID), "hosttest/"); ok {
		fakeExtension(mode)
		syscall.Exit(0)
	}
	os.Exit(testenv.Run(m))
}

func exitWhenStdinCloses() {
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		syscall.Exit(0)
	}()
}

func serveRawFake(info protocol.Info, handle func(net.Conn, protocol.Call)) {
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	exitWhenStdinCloses()
	info.ID = os.Getenv(protocol.EnvExtensionID)
	info.Version = "0.0.0"
	info.Protocol = protocol.Version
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
			if call.Op == protocol.OpDescribe {
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult}, Info: &info})
				return
			}
			handle(conn, call)
		}()
	}
}

func fakeExtension(mode string) {
	if m, ok := strings.CutPrefix(mode, "raw-parts-"); ok {
		minor, _ := strconv.Atoi(m)
		rawPartsFake(minor)
		return
	}
	if m, ok := strings.CutPrefix(mode, "credential-shape-"); ok {
		minor, _ := strconv.Atoi(m)
		credentialShapeFake(minor)
		return
	}
	if m, ok := strings.CutPrefix(mode, "endpoint-reply-"); ok {
		minor, _ := strconv.Atoi(m)
		endpointReplyFake(minor)
		return
	}
	if strings.HasPrefix(mode, "listen") {
		listenFake(mode)
		return
	}
	if strings.HasPrefix(mode, "commands-") {
		commandsFake(mode)
		return
	}
	if strings.HasPrefix(mode, "pieces") {
		piecesFake(mode)
		return
	}
	if strings.HasPrefix(mode, "hooks-") {
		hooksFake(mode)
		return
	}
	if strings.HasPrefix(mode, "attach") {
		attachFake(mode)
		return
	}
	if m, ok := strings.CutPrefix(mode, "tool-result-passthrough-"); ok {
		minor, _ := strconv.Atoi(m)
		toolResultEcho(minor, true)
		return
	}
	if m, ok := strings.CutPrefix(mode, "service-tier-"); ok {
		minor, _ := strconv.Atoi(m)
		toolResultEcho(minor, false)
		return
	}
	if m, ok := strings.CutPrefix(mode, "tool-result-"); ok {
		minor, _ := strconv.Atoi(m)
		toolResultEcho(minor, false)
		return
	}
	if m, ok := strings.CutPrefix(mode, "allowed-tools-"); ok {
		minor, _ := strconv.Atoi(m)
		toolChoiceEcho(minor)
		return
	}
	if mode == "echo-credential" {
		echoCredential()
		return
	}
	if mode == "session-bad-frame" {
		sessionBadFrame(1)
		return
	}
	if mode == "session-bad-frame-14" {
		sessionBadFrame(14)
		return
	}
	if mode == "echo-proxy" {
		echoProxy()
		return
	}
	if mode == "echo-secrets" {
		echoSecrets()
		return
	}
	if mode == "refresh-odd-reply" {
		refreshOddReply()
		return
	}
	if mode == "control-hang" {
		controlHang()
		return
	}
	if mode == "split-body" {
		splitBody()
		return
	}
	if mode == "capture-settings" {
		captureSettings()
		return
	}
	if mode == "capture-stop" {
		captureStop()
		return
	}
	if mode == "mint-credential" {
		mintCredential()
		return
	}
	if mode == "echo-parts" {
		echoParts()
		return
	}
	if minor, ok := strings.CutPrefix(mode, "watch-"); ok {
		n, _ := strconv.Atoi(minor)
		watchFake(n)
		return
	}
	if minor, ok := strings.CutPrefix(mode, "plan-tier-"); ok {
		n, _ := strconv.Atoi(minor)
		planTierFake(n)
		return
	}
	if rest, ok := strings.CutPrefix(mode, "reset-"); ok {
		minor, variant, _ := strings.Cut(rest, "-")
		n, _ := strconv.Atoi(minor)
		resetFake(n, variant)
		return
	}
	if mode == "models-from-17" {
		modelsFrom(17)
		return
	}
	if mode == "models-from-18" {
		modelsFrom(18)
		return
	}
	if n, ok := strings.CutPrefix(mode, "models-native-"); ok {
		minor, _ := strconv.Atoi(n)
		modelsFrom(minor)
		return
	}
	if mode == "account-closed-19" {
		accountClosedExtension(19)
		return
	}
	if mode == "account-closed-20" {
		accountClosedExtension(20)
		return
	}
	if rest, ok := strings.CutPrefix(mode, "native-only-"); ok {
		minor, parses, _ := strings.Cut(rest, "-")
		n, _ := strconv.Atoi(minor)
		parser := 0
		switch parses {
		case "parses":
			parser = format.ParserVersion
		case "skew":
			parser = format.ParserVersion + 1
		}
		nativeOnlyExtension(n, parser)
		return
	}
	if rest, ok := strings.CutPrefix(mode, "login-file-"); ok {
		minor, variant, _ := strings.Cut(rest, "-")
		n, _ := strconv.Atoi(minor)
		loginFileFake(n, variant != "noop")
		return
	}
	if mode == "echo-pieces" {
		echoPieces()
		return
	}
	if fake, ok := platformFakes[mode]; ok {
		fake()
		return
	}
	if mode == "crashy" || mode == "crashy-with-child" {
		crashyExtension(mode == "crashy-with-child")
		return
	}
	if mode != "sleep-child" {
		_ = os.WriteFile("pid", []byte(strconv.Itoa(os.Getpid())), 0o644)
		_ = os.WriteFile("env", []byte(strings.Join(os.Environ(), "\n")), 0o644)
	}
	switch mode {
	case "close-stdout":
		os.Stdout.Close()
	case "endless-line":
		chunk := []byte(strings.Repeat("x", 64<<10))
		for {
			if _, err := os.Stdout.Write(chunk); err != nil {
				break
			}
		}
	case "no-describe":
		socket := os.Getenv(protocol.EnvSocket)
		ln, err := net.Listen("unix", socket)
		if err != nil {
			os.Exit(1)
		}
		fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
		_ = os.WriteFile("handshook", nil, 0o644)
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
			}
		}()
	case "serve", "slow-exit", "session", "late-headers":
		ext := sdk.Extension{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", HeadersWithReply: mode == "late-headers",
			Generate: func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
				if err := out.Start(llm.ResponseInfo{ID: "r", Model: call.Request.Model}); err != nil {
					return err
				}
				return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
			}}
		if mode == "session" {
			ext.Session = openFakeSession
			_ = sdk.Upstream(&http.Transport{})
		}
		err := sdk.Serve(ext)
		if mode == "slow-exit" {
			time.Sleep(500 * time.Millisecond)
		}
		if err != nil {
			os.Exit(1)
		}
		syscall.Exit(0)
	case "child-holds-stderr":
		self, _ := os.Executable()
		child := exec.Command(self)
		child.Env = []string{protocol.EnvExtensionID + "=hosttest/sleep-child"}
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(1)
		}
		_ = os.WriteFile("child.pid", []byte(strconv.Itoa(child.Process.Pid)), 0o644)
	}
	time.Sleep(time.Hour)
}

func TestStartFailuresStayUnderTheDeadline(t *testing.T) {
	t.Parallel()
	const startTimeout = 2 * time.Second
	budget := startTimeout + waitDelay + 2*time.Second
	for _, tc := range []struct {
		mode    string
		wantErr string
	}{
		{"close-stdout", "closed its stdout without a handshake and did not exit within 2s (starting its process took "},
		{"endless-line", "longer than"},
		{"no-describe", "did not answer describe within 2s (starting its process took "},
		{"child-holds-stderr", "no handshake"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			dir := fakePackage(t, tc.mode)
			if tc.mode == "child-holds-stderr" {
				t.Cleanup(func() { killFromFile(filepath.Join(dir, "child.pid")) })
			}
			type result struct {
				ext *Extension
				err error
			}
			done := make(chan result, 1)
			start := time.Now()
			go func() {
				ext, err := Start(filepath.Join(dir, ManifestFile), Options{StartTimeout: startTimeout, StopTimeout: 30 * time.Second, Log: io.Discard})
				done <- result{ext, err}
			}()
			var res result
			select {
			case res = <-done:
			case <-time.After(budget):
				killFromFile(filepath.Join(dir, "pid"))
				t.Fatalf("Start had not returned %s after it began, with a %s start timeout", budget, startTimeout)
			}
			if res.err == nil {
				res.ext.Stop()
				t.Fatal("Start succeeded, want an error")
			}
			if !strings.Contains(res.err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want it to mention %q", res.err, tc.wantErr)
			}
			t.Logf("Start failed after %s: %v", time.Since(start).Round(time.Millisecond), res.err)
			pid := readPID(t, filepath.Join(dir, "pid"))
			if testenv.ProcessExists(pid) {
				_ = testenv.KillProcess(pid)
				t.Errorf("after Start failed, process %d still exists or was not reaped", pid)
			}
		})
	}
}

func TestStartLimitErrorSaysWhereTheStartWas(t *testing.T) {
	for _, startTimeout := range []time.Duration{500 * time.Millisecond, 2 * time.Second, 5 * time.Second} {
		dir := fakePackage(t, "silent")
		_, err := Start(filepath.Join(dir, ManifestFile), Options{StartTimeout: startTimeout, Log: io.Discard})
		if err == nil {
			t.Fatal("Start succeeded, want an error")
		}
		msg := err.Error()
		t.Log(msg)
		if !strings.HasPrefix(msg, "extension hosttest/silent sent no handshake within "+startTimeout.String()+" (") {
			t.Errorf("error = %q, want the start limit's error", msg)
		}
		var took time.Duration
		_, rest, ok := strings.Cut(msg, "starting its process took ")
		if ok {
			took, err = time.ParseDuration(strings.FieldsFunc(rest, func(r rune) bool { return r == ';' || r == ')' })[0])
		}
		if !ok || err != nil || took <= 0 || took >= startTimeout {
			t.Errorf("error = %q, want how long starting the process took, between 0 and %s", msg, startTimeout)
		}
		want := []string{"handshake: not read"}
		if runtime.GOOS == "linux" {
			want = []string{"; handshake: not read, no bytes waiting in its stdout;", "; process state S;", "; wchan "}
		}
		for _, w := range want {
			if !strings.Contains(msg, w) {
				t.Errorf("error = %q, want it to contain %q", msg, w)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "pid")); errors.Is(err, fs.ErrNotExist) {
			t.Logf("the fake extension was stopped after %s, before it wrote its pid: trying again with longer", startTimeout)
			continue
		}
		pid := readPID(t, filepath.Join(dir, "pid"))
		if testenv.ProcessExists(pid) {
			_ = testenv.KillProcess(pid)
			t.Errorf("after Start failed, process %d still exists or was not reaped", pid)
		}
		return
	}
	t.Fatal("the fake extension never wrote its pid before Start gave up on it")
}

func TestLateHandshakeFailsWithTheStartLimitError(t *testing.T) {
	t.Parallel()
	const startTimeout = 300 * time.Millisecond
	for i := range 12 {
		dir := fakePackage(t, "no-describe")
		hold := func(deadline time.Time) {
			for start := time.Now(); ; time.Sleep(5 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(dir, "handshook")); err == nil {
					break
				}
				if time.Since(start) > 30*time.Second {
					t.Error("the fake extension wrote no handshake within 30s")
					break
				}
			}
			time.Sleep(time.Until(deadline) + 10*time.Millisecond)
		}
		ext, err := Start(filepath.Join(dir, ManifestFile), Options{StartTimeout: startTimeout, Log: io.Discard, beforeHandshakeWait: hold})
		if err == nil {
			ext.Stop()
			t.Fatalf("run %d: Start accepted a handshake read after the limit", i)
		}
		msg := err.Error()
		if !strings.HasPrefix(msg, "extension hosttest/no-describe sent no handshake within 300ms (") ||
			!strings.Contains(msg, "; handshake: readable") {
			t.Fatalf("run %d: error = %q, want the start limit's error with the handshake readable", i, msg)
		}
	}
}

func TestStartLimitCountsFromTheProgramRunning(t *testing.T) {
	t.Parallel()
	const startTimeout = 2 * time.Second
	dir := fakePackage(t, "serve")
	slow := func() { time.Sleep(startTimeout + 500*time.Millisecond) }
	ext, err := Start(filepath.Join(dir, ManifestFile), Options{StartTimeout: startTimeout, Log: io.Discard, beforeProgramStart: slow})
	if err != nil {
		t.Fatalf("Start of a program slow to start: %v", err)
	}
	ext.Stop()
}

func fakePackage(t *testing.T, mode string) string {
	t.Helper()
	dir := testenv.Dir(t)
	program := testenv.Program(t, dir, "ext")
	b, _ := json.Marshal(map[string]any{
		"manifest_version": 0,
		"id":               "hosttest/" + mode,
		"version":          "0.0.0",
		"protocol":         []int{protocol.Version},
		"programs":         map[string]string{runtime.GOOS + "/" + runtime.GOARCH: program},
	})
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the fake extension wrote no pid file: %v", err)
	}
	pid, err := strconv.Atoi(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func killFromFile(path string) {
	if b, err := os.ReadFile(path); err == nil {
		if pid, err := strconv.Atoi(string(b)); err == nil {
			_ = testenv.KillProcess(pid)
		}
	}
}

func echoCredential() {
	var mu sync.Mutex
	var refreshed string
	before := map[string]string{}
	first := map[string]string{}
	quote := func(a protocol.Account) error {
		if len(a.Settings) == 0 {
			return nil
		}
		return &llm.Error{Code: llm.CodeUnavailable, Message: "unreachable: " + string(a.Settings)}
	}
	err := sdk.Serve(sdk.Extension{
		ID:      "hosttest/echo-credential",
		Version: "0.0.0",
		Generate: func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
			mu.Lock()
			secret := refreshed
			was, firstWas := before[call.Account.ID], first[call.Account.ID]
			before[call.Account.ID] = string(call.Account.Settings)
			if firstWas == "" {
				first[call.Account.ID] = string(call.Account.Settings)
			}
			mu.Unlock()
			if c := call.Account.Credential; c != nil {
				secret = c.APIKey + c.AccessToken
			}
			if len(call.Account.Settings) > 0 {
				fmt.Fprintf(os.Stderr, "settings first %s before %s now %s\n", firstWas, was, call.Account.Settings)
			}
			if call.Request.Model == "fail" {
				return quote(call.Account)
			}
			fmt.Fprintf(os.Stderr, "stderr holds %s\nstderr done %s\n", secret, call.Account.ID)
			fmt.Fprintf(os.Stdout, "stdout holds %s\nstdout done %s\n", secret, call.Account.ID)
			if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
				return err
			}
			return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
		},
		LoginMethods: []protocol.LoginMethod{{Method: "fail", Kind: protocol.LoginAPIKey, Label: "Fail"}},
		Login: func(_ context.Context, call sdk.LoginCall, _ *sdk.LoginSession) (*protocol.Grant, error) {
			return nil, quote(call.Account)
		},
		Check: func(_ context.Context, call sdk.CheckCall) (*protocol.CheckResult, error) {
			return nil, quote(call.Account)
		},
		Quota: func(_ context.Context, call sdk.QuotaCall) (*protocol.Quota, error) {
			return nil, quote(call.Account)
		},
		Models: func(_ context.Context, call sdk.ModelsCall) (*protocol.ModelList, error) {
			return nil, quote(call.Account)
		},
		Refresh: func(ctx context.Context, call sdk.RefreshCall) (*protocol.Credential, error) {
			if err := quote(call.Account); err != nil {
				return nil, err
			}
			fmt.Fprintf(os.Stderr, "refreshing with %s\n", call.Account.Credential.RefreshToken)
			mu.Lock()
			refreshed = "new-access-token-5678"
			mu.Unlock()
			return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "new-access-token-5678", RefreshToken: "new-refresh-token-5678"}, nil
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func TestExtensionOutputIsRedacted(t *testing.T) {
	const (
		apiKey     = "sk-log-secret-1234"
		oldRefresh = "old-refresh-token-1234"
		newAccess  = "new-access-token-5678"
		urlToken   = "sk-settings-url-1234"
		settingKey = "sk-settings-key-5678"
		password   = "sk-settings-pass-9012"
	)
	log := &syncBuffer{}
	ext, err := Start(filepath.Join(fakePackage(t, "echo-credential"), ManifestFile), Options{Log: log, SettingsSecrets: configdoc.SettingsSecrets})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	ctx := context.Background()
	generate := func(a protocol.Account) {
		s := ext.Generate(ctx, a, llm.Request{Model: "m"})
		defer s.Close()
		for ev := s.Next(); !ev.Terminal(); ev = s.Next() {
		}
		log.waitFor(t, "stderr done "+a.ID, "stdout done "+a.ID)
	}
	generate(protocol.Account{ID: "key", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: apiKey}})
	generate(protocol.Account{ID: "set", Settings: json.RawMessage(`{"base_url":"https://up.example/v1?token=` + urlToken + `"}`)})
	generate(protocol.Account{ID: "set", Settings: json.RawMessage(`{"base_url":"https://up.example/v1","api_key":"` + settingKey + `"}`)})
	generate(protocol.Account{ID: "set", Settings: json.RawMessage(`{"password":"` + password + `"}`)})
	if _, e := ext.Refresh(ctx, protocol.Account{ID: "oauth", Credential: &protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: "old-access-token-1234", RefreshToken: oldRefresh}}, protocol.RefreshScheduled); e != nil {
		t.Fatal(e)
	}
	generate(protocol.Account{ID: "oauth"})
	out := log.String()
	for _, secret := range []string{apiKey, oldRefresh, newAccess, urlToken, settingKey, password} {
		if strings.Contains(out, secret) {
			t.Errorf("the log holds %q:\n%s", secret, out)
		}
	}
	const r1, r2, r3 = `{"base_url":"[redacted]"}`, `{"base_url":"https://up.example/v1","api_key":"[redacted]"}`, `{"password":"[redacted]"}`
	for _, line := range []string{
		"settings first  before  now " + r1,
		"settings first " + r1 + " before " + r1 + " now " + r2,
		"settings first " + r1 + " before " + r2 + " now " + r3,
	} {
		if !strings.Contains(out, line) {
			t.Errorf("the log lacks %q:\n%s", line, out)
		}
	}
	if n := strings.Count(out, protocol.Redacted); n != 12 {
		t.Errorf("want 12 redacted secrets in the log (5 credentials, 7 settings), got %d:\n%s", n, out)
	}
}

func TestShortSettingsSecretIsLeftInText(t *testing.T) {
	ext, err := Start(filepath.Join(fakePackage(t, "echo-credential"), ManifestFile), Options{Log: io.Discard, SettingsSecrets: configdoc.SettingsSecrets})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	account := protocol.Account{ID: "short", Settings: json.RawMessage(`{"api_key":"a","password":"seven77","token":"eight888"}`)}
	_, e := ext.Check(context.Background(), account)
	if want := `unreachable: {"api_key":"a","password":"[redacted]","token":"[redacted]"}`; e == nil || e.Message != want {
		t.Errorf("check error = %+v; want message %q", e, want)
	}
}

func TestCallErrorsHoldNoSettingsSecret(t *testing.T) {
	ext, err := Start(filepath.Join(fakePackage(t, "echo-credential"), ManifestFile), Options{Log: io.Discard, SettingsSecrets: configdoc.SettingsSecrets})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	ctx := context.Background()
	account := protocol.Account{ID: "set",
		Settings:   json.RawMessage(`{"base_url":"https://up.example/v1?token=sk-url-secret-1234","api_key":"sk-settings-key-1234","wire_api":"chat"}`),
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-1234", RefreshToken: "refresh-1234"}}
	errs := map[string]*llm.Error{}
	_, errs["check"] = ext.Check(ctx, account)
	_, errs["quota"] = ext.Quota(ctx, account)
	_, errs["models"] = ext.Models(ctx, account)
	_, errs["refresh"] = ext.Refresh(ctx, account, protocol.RefreshScheduled)
	login := ext.Login(ctx, account, protocol.Login{Method: "fail"})
	errs["login"] = login.Next().Error
	login.Close()
	s := ext.Generate(ctx, account, llm.Request{Model: "fail"})
	ev := s.Next()
	for ; !ev.Terminal(); ev = s.Next() {
	}
	s.Close()
	errs["generate"] = ev.Error
	const want = `unreachable: {"base_url":"[redacted]","api_key":"[redacted]","wire_api":"chat"}`
	for op, e := range errs {
		if e == nil || e.Message != want {
			t.Errorf("%s error = %+v; want message %q", op, e, want)
		}
	}
}

func mintCredential() {
	mint := func(op string) *protocol.Credential {
		c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fresh-" + op + "-access-1234", RefreshToken: "fresh-" + op + "-refresh-1234"}
		fmt.Fprintf(os.Stderr, "minted %s %s\n", c.AccessToken, c.RefreshToken)
		line := strings.Repeat("f", 1023) + "\n"
		_, _ = os.Stderr.WriteString(strings.Repeat(line, mintFiller/len(line)))
		fmt.Fprintf(os.Stderr, "minted %s done\n", op)
		return c
	}
	err := sdk.Serve(sdk.Extension{
		ID:           "hosttest/mint-credential",
		Version:      "0.0.0",
		Generate:     func(context.Context, sdk.Call, *sdk.Stream) error { return nil },
		LoginMethods: []protocol.LoginMethod{{Method: "mint", Kind: protocol.LoginAPIKey, Label: "Mint"}},
		Login: func(context.Context, sdk.LoginCall, *sdk.LoginSession) (*protocol.Grant, error) {
			return &protocol.Grant{Credential: mint("login")}, nil
		},
		Refresh: func(context.Context, sdk.RefreshCall) (*protocol.Credential, error) {
			return mint("refresh"), nil
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

const mintFiller = 512 << 10

func TestFreshCredentialIsNotLoggedBeforeItsResult(t *testing.T) {
	for _, op := range []string{"refresh", "login"} {
		t.Run(op, func(t *testing.T) {
			log := &syncBuffer{}
			ext, err := Start(filepath.Join(fakePackage(t, "mint-credential"), ManifestFile), Options{Log: log})
			if err != nil {
				t.Fatal(err)
			}
			defer ext.Stop()
			ctx := context.Background()
			var got *protocol.Credential
			if op == "refresh" {
				var e *llm.Error
				got, e = ext.Refresh(ctx, protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "old-refresh-1234"}}, protocol.RefreshScheduled)
				if e != nil {
					t.Fatal(e)
				}
			} else {
				l := ext.Login(ctx, protocol.Account{ID: "a"}, protocol.Login{Method: "mint"})
				r := l.Next()
				l.Close()
				if r.Grant == nil {
					t.Fatalf("login = %+v, want a grant", r)
				}
				got = r.Grant.Credential
			}
			access, refresh := "fresh-"+op+"-access-1234", "fresh-"+op+"-refresh-1234"
			if got == nil || got.AccessToken != access || got.RefreshToken != refresh {
				t.Fatalf("%s returned %+v, want the minted credential", op, got)
			}
			log.waitFor(t, "minted "+op+" done")
			out := log.String()
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, access) || strings.Contains(line, refresh) {
					t.Errorf("the log holds the fresh credential: %q", line)
				}
			}
			if want := "[hosttest/mint-credential] minted [redacted] [redacted]\n"; !strings.Contains(out, want) {
				t.Errorf("the log lacks %q", want)
			}
		})
	}
}

func TestLongOutputLineIsNotSplit(t *testing.T) {
	const secret = "sk-split-secret-1234"
	var out bytes.Buffer
	h := &held{}
	h.add("x", &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: secret})
	l := &lineLogger{out: &output{w: &out, held: h}, prefix: "[x] "}
	half := len(secret) / 2
	for _, chunk := range []string{strings.Repeat("a", maxLogLine) + secret[:half], secret[half:] + "b\nshort " + secret + "\n"} {
		if _, err := l.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	got := out.String()
	if strings.Contains(got, secret[:half]) || strings.Contains(got, secret[half:]) {
		t.Errorf("part of the credential was logged")
	}
	if want := "[x] short [redacted]\n"; !strings.HasSuffix(got, want) || strings.Count(got, "\n") != 2 {
		t.Errorf("log = %.200q..., want a note for the long line, then %q", got, want)
	}
	out.Reset()
	if _, err := l.Write([]byte(strings.Repeat("x", maxLogLine+1) + "\n")); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.Contains(got, "xxxx") || !strings.Contains(got, "not logged") {
		t.Errorf("log = %.200q..., want only a note", got)
	}
}

func TestStartPassesOnlyTheTestLoginHostsAndTimeZoneVariables(t *testing.T) {
	t.Setenv("PLUXY_HOSTTEST_OTHER", "leaks")
	t.Setenv("TZ", "")
	for _, tc := range []struct {
		value string
		want  bool
		tz    *string
	}{{"1", true, new("Pacific/Chatham")}, {"", false, nil}, {"", false, new("")}} {
		t.Setenv(protocol.EnvTestLoginHosts, tc.value)
		if tc.tz == nil {
			os.Unsetenv("TZ")
		} else {
			os.Setenv("TZ", *tc.tz)
		}
		dir := fakePackage(t, "serve")
		ext, err := Start(filepath.Join(dir, ManifestFile), Options{})
		if err != nil {
			t.Fatal(err)
		}
		ext.Stop()
		b, err := os.ReadFile(filepath.Join(dir, "env"))
		if err != nil {
			t.Fatalf("the fake extension wrote no env file: %v", err)
		}
		env := "\n" + string(b) + "\n"
		if got := strings.Contains(env, "\n"+protocol.EnvTestLoginHosts+"=1\n"); got != tc.want {
			t.Errorf("with %s=%q in core's environment, extension has it = %v, want %v:\n%s", protocol.EnvTestLoginHosts, tc.value, got, tc.want, b)
		}
		if strings.Contains(env, "PLUXY_HOSTTEST_OTHER") {
			t.Errorf("another variable of core's reached the extension:\n%s", b)
		}
		gotTZ := strings.Contains(env, "\nTZ=")
		switch {
		case tc.tz == nil && gotTZ:
			t.Errorf("with no TZ in core's environment, the extension has one:\n%s", b)
		case tc.tz != nil && !strings.Contains(env, "\nTZ="+*tc.tz+"\n"):
			t.Errorf("with TZ=%q in core's environment, the extension's environment is:\n%s", *tc.tz, b)
		}
	}
}

func accountClosedExtension(minor int) {
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	exitWhenStdinCloses()
	closedReply := protocol.Reply{Event: llm.Event{
		Type:  llm.EventError,
		Error: &llm.Error{Code: llm.CodeAccountClosed, Status: 403, Retryable: true, Scope: llm.ScopeCredential, Message: "Account suspended."},
	}}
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
				_ = protocol.WriteFrame(conn, protocol.Reply{
					Event: llm.Event{Type: protocol.TypeDescribeResult},
					Info: &protocol.Info{
						ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0",
						Protocol: protocol.Version, ProtocolMinor: minor,
						Operations: []string{protocol.OpGenerate, protocol.OpSession, protocol.OpCheck, protocol.OpModels, protocol.OpQuota, protocol.OpLogin, protocol.OpRefresh},
					},
				})
			case protocol.OpSession:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeSessionReady}})
				var turn protocol.Call
				if protocol.ReadFrame(conn, &turn) != nil {
					return
				}
				_ = protocol.WriteFrame(conn, closedReply)
				_, _ = io.Copy(io.Discard, conn)
			default:
				_ = protocol.WriteFrame(conn, closedReply)
				_, _ = io.Copy(io.Discard, conn)
			}
		}()
	}
}

func TestAccountClosedRequiresProtocolMinor20(t *testing.T) {
	for _, c := range []struct {
		mode string
		want string
	}{
		{"account-closed-19", llm.CodePermission},
		{"account-closed-20", llm.CodeAccountClosed},
	} {
		t.Run(c.mode, func(t *testing.T) {
			ext, err := Start(filepath.Join(fakePackage(t, c.mode), ManifestFile), Options{Log: io.Discard})
			if err != nil {
				t.Fatal(err)
			}
			defer ext.Stop()
			ctx := context.Background()
			acct := protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-1"}}

			s := ext.Generate(ctx, acct, llm.Request{Model: "m"})
			ev := s.Next()
			s.Close()
			if ev.Type != llm.EventError || ev.Error.Code != c.want {
				t.Errorf("generate: %+v, want code %s", ev, c.want)
			}

			if _, e := ext.Check(ctx, acct); e == nil || e.Code != c.want {
				t.Errorf("check: %+v, want code %s", e, c.want)
			}
			if _, e := ext.Models(ctx, acct); e == nil || e.Code != c.want {
				t.Errorf("models: %+v, want code %s", e, c.want)
			}
			if _, e := ext.Quota(ctx, acct); e == nil || e.Code != c.want {
				t.Errorf("quota: %+v, want code %s", e, c.want)
			}
			if _, e := ext.Refresh(ctx, acct, protocol.RefreshScheduled); e == nil || e.Code != c.want {
				t.Errorf("refresh: %+v, want code %s", e, c.want)
			}
			login := ext.Login(ctx, acct, protocol.Login{Method: "api_key"})
			lev := login.Next()
			login.Close()
			if lev.Type != llm.EventError || lev.Error.Code != c.want {
				t.Errorf("login: %+v, want code %s", lev, c.want)
			}

			sess, e := ext.OpenSession(ctx, acct, protocol.SessionInfo{Format: protocol.SessionOpenAIResponses})
			if e != nil {
				t.Fatalf("OpenSession: %+v", e)
			}
			defer sess.Close()
			turn := sess.Turn(ctx, acct, llm.Request{Model: "m"})
			tev := turn.Next()
			turn.Close()
			if tev.Type != llm.EventError || tev.Error.Code != c.want {
				t.Errorf("session turn: %+v, want code %s", tev, c.want)
			}
		})
	}
}

func modelsFrom(minor int) {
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
			return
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
					Info: &protocol.Info{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor,
						Operations: []string{protocol.OpGenerate, protocol.OpModels}}})
			case protocol.OpModels:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeModelsResult},
					Models: &protocol.ModelList{OwnedBy: "test", From: protocol.ModelListFromAccount, NativeFormat: protocol.NativeModelsAnthropic, Models: []protocol.Model{
						{ID: "m1", Native: &protocol.NativeModel{Format: protocol.NativeModelsAnthropic,
							Entry: json.RawMessage(`{"id":"m1","line":"opus","note":"Bearer ` + call.Account.Credential.APIKey + `"}`)}},
						{ID: "m2", Native: &protocol.NativeModel{Format: protocol.NativeModelsAnthropic, Entry: json.RawMessage(`["m2"]`)}},
						{ID: "m3", Native: &protocol.NativeModel{Format: "openai.models", Entry: json.RawMessage(`{"id":"m3"}`)}},
						{ID: "m4", Native: &protocol.NativeModel{Format: protocol.NativeModelsAnthropic,
							Entry: json.RawMessage(`{"id":"m4","pad":"` + strings.Repeat("x", protocol.MaxNativeModel) + `"}`)}},
						{ID: "m5", Native: &protocol.NativeModel{Format: protocol.NativeModelsCodex,
							Entry: json.RawMessage(`{"slug":"m5","pad":"` + strings.Repeat("x", protocol.MaxNativeModel) + `"}`)}},
					}}})
			}
		}()
	}
}

func TestModelsFromMinorVersionGating(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"models-from-17", ""},
		{"models-from-18", protocol.ModelListFromAccount},
	} {
		ext, err := Start(filepath.Join(fakePackage(t, tc.mode), ManifestFile), Options{Log: io.Discard})
		if err != nil {
			t.Fatal(err)
		}
		list, le := ext.Models(context.Background(), protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-fake"}})
		ext.Stop()
		if le != nil {
			t.Fatalf("%s: %v", tc.mode, le)
		}
		if list.From != tc.want {
			t.Errorf("%s: From = %q, want %q", tc.mode, list.From, tc.want)
		}
	}
}

func TestModelsNativeEntries(t *testing.T) {
	const key = "sk-ant-api03-native-entry-key-0123456789abcdef"
	for _, minor := range []int{protocol.NativeModelsMinor - 1, protocol.NativeModelsMinor, protocol.NativeModelsCodexMinor - 1, protocol.NativeModelsCodexMinor} {
		ext, err := Start(filepath.Join(fakePackage(t, fmt.Sprintf("models-native-%d", minor)), ManifestFile), Options{Log: io.Discard})
		if err != nil {
			t.Fatal(err)
		}
		list, le := ext.Models(context.Background(), protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}})
		ext.Stop()
		if le != nil {
			t.Fatalf("minor %d: %v", minor, le)
		}
		kept := map[string]string{}
		for _, m := range list.Models {
			if m.Native != nil {
				kept[m.ID] = string(m.Native.Entry)
			}
		}
		want := ""
		if minor >= protocol.NativeModelsMinor {
			want = protocol.NativeModelsAnthropic
		}
		if list.NativeFormat != want {
			t.Errorf("minor %d: native_format %q, want %q", minor, list.NativeFormat, want)
		}
		if minor < protocol.NativeModelsMinor {
			if len(kept) != 0 {
				t.Errorf("minor %d: kept native entries %v, want none", minor, kept)
			}
			continue
		}
		wantKept := 1
		if minor >= protocol.NativeModelsCodexMinor {
			wantKept = 2
		}
		if len(kept) != wantKept || !strings.Contains(kept["m1"], `"line":"opus"`) || (wantKept == 2) != strings.Contains(kept["m5"], `"slug":"m5"`) {
			keptIDs := make([]string, 0, len(kept))
			for id := range kept {
				keptIDs = append(keptIDs, id)
			}
			slices.Sort(keptIDs)
			t.Errorf("minor %d: kept entries of %v, want m1's entry (an object in a known format, within the size limit), and m5's Codex entry only from minor %d", minor, keptIDs, protocol.NativeModelsCodexMinor)
		}
		if strings.Contains(kept["m1"], key) {
			t.Errorf("minor %d: m1's entry still holds the account's key: %s", minor, kept["m1"])
		}
	}
}

func TestAnExtensionErrorKeepsTheWordsAndLosesTheTokens(t *testing.T) {
	ext, err := Start(filepath.Join(fakePackage(t, "echo-credential"), ManifestFile), Options{Log: io.Discard, SettingsSecrets: configdoc.SettingsSecrets})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	const jwt = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0LXVzZXIifQ.c2lnbmF0dXJlLXZhbHVlLTAxMjM0NTY3"
	const masked = "sk-proj-Ab3d*************Xy4z"
	account := protocol.Account{ID: "echo", Settings: json.RawMessage(`{"note":"OAuth token has expired; sent Bearer ` + jwt + ` as ` + masked + `"}`)}
	_, e := ext.Check(context.Background(), account)
	if e == nil {
		t.Fatal("check passed, want the echoed error")
	}
	if strings.Contains(e.Message, "eyJhbGci") || strings.Contains(e.Message, "Ab3d") {
		t.Errorf("check error = %q, still holds a token", e.Message)
	}
	if !strings.Contains(e.Message, "OAuth token has expired; sent Bearer [redacted] as [redacted]") {
		t.Errorf("check error = %q, want the provider's words kept", e.Message)
	}
}

func TestStartPassesTheTestTimeScaleOnlyWhenCoreHoldsIt(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{{"20", true}, {"", false}} {
		t.Setenv(protocol.EnvTestTimeScale, tc.value)
		dir := fakePackage(t, "serve")
		ext, err := Start(filepath.Join(dir, ManifestFile), Options{})
		if err != nil {
			t.Fatal(err)
		}
		ext.Stop()
		b, err := os.ReadFile(filepath.Join(dir, "env"))
		if err != nil {
			t.Fatalf("the fake extension wrote no env file: %v", err)
		}
		if got := strings.Contains("\n"+string(b)+"\n", "\n"+protocol.EnvTestTimeScale+"=20\n"); got != tc.want {
			t.Errorf("with %s=%q in core's environment, extension has it = %v, want %v:\n%s", protocol.EnvTestTimeScale, tc.value, got, tc.want, b)
		}
	}
}
