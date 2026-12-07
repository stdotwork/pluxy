package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestCLIAccountAddRefusesAnInputTheSignInDoesNotTake(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"a key-only sign-in", []string{"--method", "api_key", "--input", "base_url=https://fake.example"},
			[]string{`test/ext's api_key sign-in has no input "base_url"`, "it takes api_key (secret)", "--method url_key"}},
		{"a typo", []string{"--method", "opt_secret", "--input", "nte=hello", "--input", "note=hello"},
			[]string{`has no input "nte"`, "note (optional), api_key (secret)"}},
		{"two names", []string{"--method", "triple", "--input", "b=1", "--input", "a=2", "--input", "one=3"},
			[]string{`has no inputs "a", "b"`, "one, two (optional), three"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeAccountCore(t)
			out, errOut, code := f.runIn("a-key\n", false, append([]string{"account", "add", "test/ext", "--id", "refused"}, tc.args...)...)
			if code != 2 || out != "" {
				t.Fatalf("code=%d out=%q err=%q, want 2 and the message on stderr", code, out, errOut)
			}
			for _, want := range tc.want {
				if !strings.Contains(errOut, want) {
					t.Errorf("err=%q lacks %q", errOut, want)
				}
			}
			if starts, _ := f.start(); len(starts) != 0 {
				t.Errorf("core was asked to start a sign-in anyway: %v", starts)
			}
		})
	}
}

func TestCLIAccountAddTakesTheInputsASignInDeclares(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.runIn("a-key\n", false, "account", "add", "test/ext", "--method", "opt_secret", "--id", "gw",
		"--input", "note=hello")
	if code != 0 || !strings.Contains(out, "account gw added") || strings.Contains(errOut, "not used") {
		t.Fatalf("code=%d out=%q err=%q, want the account added", code, out, errOut)
	}
	starts, _ := f.start()
	if len(starts) != 1 {
		t.Fatalf("starts = %v", starts)
	}
	if in := fakeInput(starts[0]); in["note"] != "hello" || in["api_key"] != "a-key" {
		t.Errorf("input core got = %v", in)
	}
}

func TestCLIAccountLoginRefusesAnInputTheSignInDoesNotTake(t *testing.T) {
	f := newFakeAccountCore(t)
	_, errOut, code := f.runIn("a-key\n", false, "account", "login", "work", "--method", "api_key", "--input", "base_url=https://fake.example")
	if code != 2 || !strings.Contains(errOut, `has no input "base_url"`) || !strings.Contains(errOut, "it takes api_key (secret)") {
		t.Fatalf("code=%d err=%q, want 2 and the inputs the sign-in takes", code, errOut)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.relogins) != 0 {
		t.Errorf("core was asked to sign in again anyway: %v", f.relogins)
	}
}

func TestCLIAccountAddSaysWhenAPromptNeverTookAnInput(t *testing.T) {
	f := newFakeAccountCore(t)
	out, errOut, code := f.run("account", "add", "test/ext", "--method", "browser", "--id", "typo-1",
		"--input", "redirect_url=https://localhost:1455/auth/callback?code=ok", "--input", "redirect_ulr=x")
	if code != 0 || !strings.Contains(out, "account typo-1 added") || !strings.Contains(errOut, `not used: the sign-in never asked for "redirect_ulr"`) {
		t.Fatalf("code=%d out=%q err=%q, want the account added and the unused input named", code, out, errOut)
	}
	out, errOut, code = f.run("account", "add", "test/ext", "--method", "browser", "--id", "typo-refused",
		"--input", "redirect_url=https://localhost/callback?code=bad", "--input", "redirect_ulr=x")
	if code != 1 || !strings.Contains(errOut, fakeRefusal) || !strings.Contains(errOut, `not used: the sign-in never asked for "redirect_ulr"`) {
		t.Fatalf("a refused sign-in should still name the unused input: code=%d out=%q err=%q", code, out, errOut)
	}
	out, errOut, code = f.run("account", "add", "test/ext", "--method", "browser", "--id", "typo-2",
		"--input", "redirect_url=https://localhost:1455/auth/callback?code=ok")
	if code != 0 || strings.Contains(errOut, "not used") {
		t.Fatalf("a used input was reported unused: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestRefuseUnknownInputsNamesNoMethodForASingleSignIn(t *testing.T) {
	method := protocol.LoginMethod{Method: "api_key", Kind: protocol.LoginAPIKey, Inputs: []protocol.LoginInput{{Name: "api_key", Secret: true}}}
	ext := &management.LoginMethods{Extension: "pluxy/xai", Methods: []protocol.LoginMethod{method}}
	err := refuseUnknownInputs(ext, method, map[string]string{"base_url": "x"})
	if err == nil || err.Error() != `pluxy/xai's sign-in has no input "base_url"; it takes api_key (secret)` {
		t.Fatalf("error = %v", err)
	}
	if err := refuseUnknownInputs(ext, method, map[string]string{"api_key": "x"}); err != nil {
		t.Errorf("a declared input was refused: %v", err)
	}
}

func TestCLIAccountAddDoesNotCallARefusedSecretUnused(t *testing.T) {
	f := newFakeAccountCore(t)
	_, errOut, code := f.run("account", "add", "test/ext", "--method", "secret_prompt", "--id", "secret-1",
		"--input", "api_key=x", "--input", "typo=y")
	if code != 2 || !strings.Contains(errOut, "is secret") || !strings.Contains(errOut, `not used: the sign-in never asked for "typo"`) {
		t.Fatalf("code=%d err=%q, want 2, the secret refused and typo named unused", code, errOut)
	}
	if strings.Contains(errOut, `"api_key"`) {
		t.Errorf("err=%q names api_key unused, though the sign-in asked for it", errOut)
	}
}

func TestCLIAccountAddDoesNotCallAPlainValueBesideARefusedSecretUnused(t *testing.T) {
	f := newFakeAccountCore(t)
	_, errOut, code := f.run("account", "add", "test/ext", "--method", "secret_and_plain", "--id", "secret-2",
		"--input", "api_key=x", "--input", "base_url=https://example.test")
	if code != 2 || !strings.Contains(errOut, "is secret") {
		t.Fatalf("code=%d err=%q, want 2 and the secret refused", code, errOut)
	}
	if strings.Contains(errOut, `"base_url"`) {
		t.Errorf("err=%q names base_url unused, though the sign-in asked for it", errOut)
	}
}
