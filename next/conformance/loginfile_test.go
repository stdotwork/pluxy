package conformance

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const goodFake = "good-file"

func serveFakeLoginFile(flaw string) {
	method := protocol.LoginMethod{Method: "key", Kind: protocol.LoginAPIKey, Inputs: []protocol.LoginInput{{Name: "file", Secret: true}},
		File: &protocol.LoginFile{Import: "thing", Input: "file"}}
	switch flaw {
	case "no-import":
		method.File.Import = ""
	case "no-input":
		method.File.Input = ""
	case "unknown-input":
		method.File.Input = "other"
	}
	ext := sdk.Extension{ID: "test/loginfile", Version: "0.1.0", LoginMethods: []protocol.LoginMethod{method},
		Login: func(context.Context, sdk.LoginCall, *sdk.LoginSession) (*protocol.Grant, error) {
			return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "not used"}
		},
		LoginFile: func(_ context.Context, call sdk.LoginFileCall) (*protocol.FileAccount, error) {
			switch flaw {
			case "accepts-anything":
				return &protocol.FileAccount{ID: "acct"}, nil
			case "panics":
				panic("not a file")
			case "no-id":
				if call.Input["file"] == goodFake {
					return &protocol.FileAccount{ID: ""}, nil
				}
			case "refuses-good":
				return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "no"}
			}
			if call.Input["file"] != goodFake {
				return nil, &llm.Error{Code: llm.CodeInvalidRequest, ProviderCode: "invalid_file", Message: "not a credential file", Scope: llm.ScopeRequest}
			}
			return &protocol.FileAccount{ID: "acct"}, nil
		},
	}
	if flaw == "no-operation" {
		ext.LoginFile = nil
	}
	if sdk.Serve(ext) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func startFakeLoginFile(t *testing.T, flaw string) *host.Extension {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nexport PLUXY_CONFORMANCE_TEST_MODE=login-file PLUXY_CONFORMANCE_LOGIN_FILE_FLAW=%q\nexec %q\n", flaw, self)
	if err := os.WriteFile(filepath.Join(dir, "ext.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version":0,"id":"test/loginfile","version":"0.1.0","protocol":[0],"programs":{%q:"ext.sh"}}`, runtime.GOOS+"/"+runtime.GOARCH)
	mpath := filepath.Join(dir, host.ManifestFile)
	if err := os.WriteFile(mpath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := host.LoadManifest(mpath)
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{manifest: m, target: Target{Manifest: mpath}}
	return k.start(t)
}

func fakeFileMethod(t *testing.T, ext *host.Extension) protocol.LoginMethod {
	t.Helper()
	for _, m := range ext.Info().LoginMethods {
		if m.File != nil {
			return m
		}
	}
	t.Fatalf("describe lists no login method with a file: %+v", ext.Info().LoginMethods)
	return protocol.LoginMethod{}
}

func problems(errs []error) string {
	var s []string
	for _, e := range errs {
		s = append(s, e.Error())
	}
	return strings.Join(s, "; ")
}

func TestLoginFileCheckPassesAnExtensionThatRefusesWhatIsNotAFile(t *testing.T) {
	ext := startFakeLoginFile(t, "")
	m := fakeFileMethod(t, ext)
	if errs := checkLoginFile(ext, m, nil); len(errs) != 0 {
		t.Errorf("without a good file: %s", problems(errs))
	}
	if errs := checkLoginFile(ext, m, map[string]string{"file": goodFake}); len(errs) != 0 {
		t.Errorf("with a good file: %s", problems(errs))
	}
}

func TestLoginFileCheckFailsAFlawedExtension(t *testing.T) {
	good := map[string]string{"file": goodFake}
	for _, tc := range []struct {
		flaw string
		good map[string]string
		want string
	}{
		{"accepts-anything", nil, "got a result, want an error"},
		{"panics", nil, "want the extension to refuse it"},
		{"no-id", good, "extension_protocol"},
		{"refuses-good", good, "for a good file got"},
		{"no-import", nil, "file.import is not set"},
		{"no-input", nil, "file.input is not set"},
		{"unknown-input", nil, "which is not one of its inputs"},
		{"no-operation", nil, `do not list "login_file"`},
	} {
		t.Run(tc.flaw, func(t *testing.T) {
			ext := startFakeLoginFile(t, tc.flaw)
			m := fakeFileMethod(t, ext)
			errs := checkLoginFile(ext, m, tc.good)
			if len(errs) == 0 || !strings.Contains(problems(errs), tc.want) {
				t.Errorf("checkLoginFile = %q; want a problem saying %q", problems(errs), tc.want)
			}
		})
	}
}

func TestDeclarationsError(t *testing.T) {
	at := func(f func(*protocol.Info)) protocol.Info {
		info := protocol.Info{ProtocolMinor: protocol.DeclaresMinor}
		f(&info)
		return info
	}
	for _, tc := range []struct {
		name string
		info protocol.Info
		want string
	}{
		{"nothing declared", at(func(*protocol.Info) {}), ""},
		{"a good declaration", at(func(i *protocol.Info) {
			i.PayloadChannel = "gemini-vertex_2"
			i.Catalogue = &protocol.Catalogue{Providers: []string{"google"}, When: []protocol.CatalogueWhen{{Setting: "vertex", Providers: []string{"google-vertex"}}}}
			i.ModelLists = []string{"codex.models", "other"}
		}), ""},
		{"any alone", at(func(i *protocol.Info) { i.Catalogue = &protocol.Catalogue{Any: true} }), ""},
		{"a channel in capitals", at(func(i *protocol.Info) { i.PayloadChannel = "Gemini" }), "payload_channel"},
		{"a channel starting with a digit", at(func(i *protocol.Info) { i.PayloadChannel = "1gemini" }), "payload_channel"},
		{"a channel starting with a dash", at(func(i *protocol.Info) { i.PayloadChannel = "-a" }), "payload_channel"},
		{"a channel with a dot", at(func(i *protocol.Info) { i.PayloadChannel = "a.b" }), "payload_channel"},
		{"an empty provider key", at(func(i *protocol.Info) { i.Catalogue = &protocol.Catalogue{Providers: []string{"a", ""}} }), "empty key"},
		{"an empty provider key in a when entry", at(func(i *protocol.Info) {
			i.Catalogue = &protocol.Catalogue{When: []protocol.CatalogueWhen{{Setting: "s", Providers: []string{""}}}}
		}), "empty key"},
		{"a when entry without a setting", at(func(i *protocol.Info) {
			i.Catalogue = &protocol.Catalogue{When: []protocol.CatalogueWhen{{Providers: []string{"a"}}}}
		}), "when entry 0"},
		{"a when entry without providers", at(func(i *protocol.Info) {
			i.Catalogue = &protocol.Catalogue{Providers: []string{"a"}, When: []protocol.CatalogueWhen{{Setting: "s"}}}
		}), "when entry 0"},
		{"any and providers", at(func(i *protocol.Info) { i.Catalogue = &protocol.Catalogue{Any: true, Providers: []string{"a"}} }), "both any and providers"},
		{"an empty model list name", at(func(i *protocol.Info) { i.ModelLists = []string{"a", ""} }), "model_lists"},
		{"a repeated model list name", at(func(i *protocol.Info) { i.ModelLists = []string{"a", "b", "a"} }), "model_lists"},
		{"a flawed declaration below the minor that adds them", protocol.Info{ProtocolMinor: protocol.DeclaresMinor - 1, PayloadChannel: "Bad"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := declarationsError(tc.info)
			if tc.want == "" {
				if err != nil {
					t.Errorf("declarationsError = %v; want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("declarationsError = %v; want it to say %q", err, tc.want)
			}
		})
	}
}
