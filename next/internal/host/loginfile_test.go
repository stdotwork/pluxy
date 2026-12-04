//go:build unix

package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	loginFileSecret   = "file-secret-0123456789abcdef"
	loginFileLocation = "us-east1"
	loginFileKeyLine  = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC0123456789"
	loginFileJSON     = `{"type":"service_account","project_id":"p","private_key":"-----BEGIN PRIVATE KEY-----\n` + loginFileKeyLine + `\n-----END PRIVATE KEY-----\n"}`
)

func loginFileFake(minor int, withOperation bool) {
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	exitWhenStdinCloses()
	ops := []string{protocol.OpGenerate, protocol.OpLogin}
	if withOperation {
		ops = append(ops, protocol.OpLoginFile)
	}
	info := protocol.Info{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor, Operations: ops,
		LoginMethods: []protocol.LoginMethod{{Method: "key", Kind: protocol.LoginAPIKey, Inputs: []protocol.LoginInput{
			{Name: "file", Secret: true}, {Name: "location", Optional: true}, {Name: "case", Optional: true},
		}, File: &protocol.LoginFile{Import: "thing", Input: "file", Options: []string{"location"}}}}}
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
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult}, Info: &info})
			case protocol.OpLoginFile:
				_ = protocol.WriteFrame(conn, loginFileReply(call))
			}
		}()
	}
}

func loginFileReply(call protocol.Call) protocol.Reply {
	in := call.Login.Input
	file := protocol.FileAccount{ID: "acct-1", Label: "label", Settings: json.RawMessage(`{"a":"b"}`)}
	switch in["case"] {
	case "empty-id":
		file.ID = ""
	case "long-id":
		file.ID = strings.Repeat("x", 1025)
	case "longest-id":
		file.ID = strings.Repeat("x", 1024)
	case "bad-code":
		file.AuthCode = "Bad-Code"
	case "long-code":
		file.AuthCode = "a" + strings.Repeat("b", 64)
	case "longest-code":
		file.AuthCode = "a" + strings.Repeat("b", 63)
	case "many-fields":
		file.Reply = map[string]string{}
		for i := range protocol.MaxIdentityFields + 1 {
			file.Reply[fmt.Sprintf("f%d", i)] = "v"
		}
	case "settings-array":
		file.Settings = json.RawMessage(`[1]`)
	case "leak-result":
		file.ID, file.Label = "id-"+in["file"], "label "+in["file"]
		file.Reply = map[string]string{"content": in["file"], "location": in["location"]}
	case "leak-error":
		return protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInvalidRequest, ProviderCode: "bad_file",
			Message: "cannot read " + in["file"] + " in " + in["location"], Scope: llm.ScopeRequest}}}
	case "leak-member", "settings-secret", "print":
		var key struct {
			PrivateKey string `json:"private_key"`
		}
		_ = json.Unmarshal([]byte(in["file"]), &key)
		switch in["case"] {
		case "leak-member":
			file.Label = "key " + strings.Split(key.PrivateKey, "\n")[1]
			file.Reply = map[string]string{"key": key.PrivateKey, "part": "tail " + strings.Split(key.PrivateKey, "\n")[1][10:42]}
		case "settings-secret":
			file.Settings, _ = json.Marshal(map[string]string{"k": key.PrivateKey})
		case "print":
			fmt.Fprintln(os.Stderr, "read", in["file"], key.PrivateKey)
		}
	case "echo-account":
		held, _ := json.Marshal(call.Account)
		file.Reply = map[string]string{"account": string(held)}
	}
	return protocol.Reply{Event: llm.Event{Type: protocol.TypeLoginFileResult}, File: &file}
}

func startLoginFileFake(t *testing.T, mode string) *Extension {
	t.Helper()
	ext, err := Start(filepath.Join(fakePackage(t, mode), ManifestFile), Options{Log: io.Discard, SettingsSecrets: configdoc.SettingsSecrets})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	return ext
}

func fileLogin(kind string) protocol.Login {
	return protocol.Login{Method: "key", Input: map[string]string{"file": loginFileSecret, "location": loginFileLocation, "case": kind}}
}

func TestLoginFileRefusesAnAccountThatBreaksTheProtocol(t *testing.T) {
	ext := startLoginFileFake(t, "login-file-47")
	if f, err := ext.LoginFile(context.Background(), nil, fileLogin("ok")); err != nil || f == nil || f.ID != "acct-1" || f.Label != "label" {
		t.Fatalf("a valid result = %+v, %v", f, err)
	}
	for _, kind := range []string{"longest-id", "longest-code"} {
		if f, err := ext.LoginFile(context.Background(), nil, fileLogin(kind)); err != nil || f == nil {
			t.Errorf("%s: LoginFile = %+v, %v; want the account", kind, f, err)
		}
	}
	for _, kind := range []string{"empty-id", "long-id", "bad-code", "long-code", "many-fields", "settings-array"} {
		t.Run(kind, func(t *testing.T) {
			f, err := ext.LoginFile(context.Background(), nil, fileLogin(kind))
			if err == nil || err.Code != llm.CodeExtensionProtocol || f != nil {
				t.Errorf("LoginFile = %+v, %v; want an extension_protocol error", f, err)
			}
		})
	}
}

func TestLoginFileKeepsTheOptionsAndLosesTheFile(t *testing.T) {
	ext := startLoginFileFake(t, "login-file-47")
	f, err := ext.LoginFile(context.Background(), nil, fileLogin("leak-result"))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ID + f.Label + f.Reply["content"]; strings.Contains(got, loginFileSecret) {
		t.Errorf("the result still holds the file: id %q label %q reply %v", f.ID, f.Label, f.Reply)
	}
	if f.Reply["location"] != loginFileLocation {
		t.Errorf("reply location = %q; want the option %q kept", f.Reply["location"], loginFileLocation)
	}

	_, err = ext.LoginFile(context.Background(), nil, fileLogin("leak-error"))
	if err == nil {
		t.Fatal("LoginFile of a refused file succeeded")
	}
	if strings.Contains(err.Message, loginFileSecret) {
		t.Errorf("the error still holds the file: %q", err.Message)
	}
	if !strings.Contains(err.Message, "cannot read") || !strings.Contains(err.Message, loginFileLocation) || err.ProviderCode != "bad_file" {
		t.Errorf("error = %+v; want its words, the option and its code kept", err)
	}
}

func TestLoginFileSendsAnExistingAccountWithItsCredentialKindOnly(t *testing.T) {
	ext := startLoginFileFake(t, "login-file-47")
	existing := &protocol.Account{ID: "acct-1", Settings: json.RawMessage(`{"vertex":{"project":"p"}}`), ProxyURL: "http://proxy.invalid:3128",
		Headers: map[string]string{"x-a": "b"}, Credential: &protocol.Credential{Kind: "service_account", APIKey: "key-0123456789abcdef", AccessToken: "token-0123456789abcdef",
			RefreshToken: "refresh-0123456789abcdef", ExpiresAt: 5, Data: json.RawMessage(`{"private_key":"pk-0123456789abcdef"}`)}}
	f, err := ext.LoginFile(context.Background(), existing, fileLogin("echo-account"))
	if err != nil {
		t.Fatal(err)
	}
	var got protocol.Account
	if e := json.Unmarshal([]byte(f.Reply["account"]), &got); e != nil {
		t.Fatalf("the fake saw %q: %v", f.Reply["account"], e)
	}
	want := protocol.Account{ID: "acct-1", Settings: existing.Settings, Credential: &protocol.Credential{Kind: "service_account"}}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("the extension was sent %s; want %s", gotJSON, wantJSON)
	}
	if existing.Credential.APIKey == "" || existing.ProxyURL == "" {
		t.Errorf("the caller's account was changed: %+v", existing)
	}

	f, err = ext.LoginFile(context.Background(), nil, fileLogin("echo-account"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Reply["account"] != "null" {
		t.Errorf("without an account the extension was sent %s; want null", f.Reply["account"])
	}
}

func TestManagedLoginFileNeedsMinor47AndTheOperation(t *testing.T) {
	for _, tc := range []struct {
		mode string
		ok   bool
	}{{"login-file-47", true}, {"login-file-46", false}, {"login-file-47-noop", false}} {
		t.Run(tc.mode, func(t *testing.T) {
			g, _ := prepareFake(t, tc.mode, 0)
			if got := ReadsLoginFiles(g.Info()); got != tc.ok {
				t.Errorf("ReadsLoginFiles = %v; want %v", got, tc.ok)
			}
			f, err := g.LoginFile(context.Background(), nil, fileLogin("ok"))
			if tc.ok {
				if err != nil || f == nil || f.ID != "acct-1" {
					t.Errorf("LoginFile = %+v, %v; want the account", f, err)
				}
				return
			}
			if err == nil || err.Code != llm.CodeUnsupported || f != nil {
				t.Errorf("LoginFile = %+v, %v; want unsupported", f, err)
			}
		})
	}
}

func TestLoginFileRemovesTheFilesSecretMembers(t *testing.T) {
	ext := startLoginFileFake(t, "login-file-47")
	login := protocol.Login{Method: "key", Input: map[string]string{"file": loginFileJSON, "case": "leak-member"}}
	f, err := ext.LoginFile(context.Background(), nil, login)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.Label+f.Reply["key"], loginFileKeyLine) || strings.Contains(f.Reply["part"], loginFileKeyLine[10:42]) {
		t.Errorf("the result holds the decoded private key: label %q reply %v", f.Label, f.Reply)
	}

	login.Input["case"] = "settings-secret"
	if f, err := ext.LoginFile(context.Background(), nil, login); err == nil || err.Code != llm.CodeExtensionProtocol {
		t.Errorf("settings holding the private key = %+v, %v; want extension_protocol", f, err)
	}
}

func TestLoginFileKeepsTheFileOutOfTheProgramsOutput(t *testing.T) {
	var log syncBuffer
	ext, err := Start(filepath.Join(fakePackage(t, "login-file-47"), ManifestFile), Options{Log: &log, SettingsSecrets: configdoc.SettingsSecrets})
	if err != nil {
		t.Fatal(err)
	}
	login := protocol.Login{Method: "key", Input: map[string]string{"file": loginFileJSON, "case": "print"}}
	if _, err := ext.LoginFile(context.Background(), nil, login); err != nil {
		t.Fatal(err)
	}
	ext.Stop()
	out := log.String()
	if !strings.Contains(out, "read") {
		t.Fatalf("the program's output was not logged: %q", out)
	}
	if strings.Contains(out, loginFileKeyLine) || strings.Contains(out, loginFileJSON) {
		t.Errorf("the log holds the file: %q", out)
	}
}
