package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func fileCall(key string, options map[string]string, account *protocol.Account) sdk.LoginFileCall {
	input := map[string]string{serviceAccountMethod: key}
	maps.Copy(input, options)
	return sdk.LoginFileCall{Method: serviceAccountMethod, Input: input, Account: account}
}

func keyFile(project, email string) string {
	m := map[string]string{"type": "service_account", "private_key": "not-a-real-key"}
	if project != "" {
		m["project_id"] = project
	}
	if email != "" {
		m["client_email"] = email
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func vertexAccount(project, location string, kind string) *protocol.Account {
	v := map[string]string{"project": project}
	if location != "" {
		v["location"] = location
	}
	settings, _ := json.Marshal(map[string]any{"vertex": v})
	return &protocol.Account{ID: "vertex-" + project, Settings: settings, Credential: &protocol.Credential{Kind: kind}}
}

func wantFileError(t *testing.T, err error, code string, status int, providerCode string) {
	t.Helper()
	var le *llm.Error
	if !errors.As(err, &le) {
		t.Fatalf("error = %v; want an *llm.Error", err)
	}
	if le.Code != code || le.Status != status || le.ProviderCode != providerCode {
		t.Errorf("error = code %q status %d provider code %q (%s); want %q %d %q", le.Code, le.Status, le.ProviderCode, le.Message, code, status, providerCode)
	}
}

func TestLoginFileRefusesAFileThatIsNotAServiceAccountKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
		code string
	}{
		{"not json", "not json", "invalid_json"},
		{"an array", `[1]`, "invalid_json"},
		{"no private_key", `{"project_id":"p"}`, "invalid_service_account"},
		{"a blank private_key", `{"project_id":"p","private_key":"  "}`, "invalid_service_account"},
		{"no project_id", `{"private_key":"k"}`, "project_id_missing"},
		{"a blank project_id", `{"private_key":"k","project_id":" \t"}`, "project_id_missing"},
		{"a project_id that is not text", `{"private_key":"k","project_id":7}`, "project_id_missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := loginFile(context.Background(), fileCall(tc.key, nil, nil))
			if f != nil {
				t.Errorf("result = %+v; want none", f)
			}
			wantFileError(t, err, llm.CodeInvalidRequest, 0, tc.code)
		})
	}
}

func TestLoginFileMakesTheAccountFromTheKey(t *testing.T) {
	for _, tc := range []struct {
		name    string
		key     string
		options map[string]string
		id      string
		label   string
		reply   map[string]string
	}{
		{"default location", keyFile("my-proj", "sa@my-proj.example"), nil, "vertex-my-proj", "my-proj (sa@my-proj.example)",
			map[string]string{"project_id": "my-proj", "email": "sa@my-proj.example", "location": "us-central1"}},
		{"a location", keyFile("my-proj", "sa@my-proj.example"), map[string]string{"location": " europe-west4 "}, "vertex-my-proj", "my-proj (sa@my-proj.example)",
			map[string]string{"project_id": "my-proj", "email": "sa@my-proj.example", "location": "europe-west4"}},
		{"a blank location", keyFile("my-proj", ""), map[string]string{"location": "  "}, "vertex-my-proj", "my-proj",
			map[string]string{"project_id": "my-proj", "email": "", "location": "us-central1"}},
		{"no email", keyFile("my-proj", ""), nil, "vertex-my-proj", "my-proj",
			map[string]string{"project_id": "my-proj", "email": "", "location": "us-central1"}},
		{"an ID with separators and spaces", keyFile(`a/b\c:d e`, "x@y"), nil, "vertex-a_b_c_d-e", `a/b\c:d e (x@y)`,
			map[string]string{"project_id": `a/b\c:d e`, "email": "x@y", "location": "us-central1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := loginFile(context.Background(), fileCall(tc.key, tc.options, nil))
			if err != nil {
				t.Fatal(err)
			}
			if f.ID != tc.id || f.Label != tc.label || f.AuthCode != "invalid_service_account" {
				t.Errorf("ID %q label %q auth code %q; want %q %q invalid_service_account", f.ID, f.Label, f.AuthCode, tc.id, tc.label)
			}
			if !maps.Equal(f.Reply, tc.reply) {
				t.Errorf("reply = %v; want %v", f.Reply, tc.reply)
			}
			var got struct {
				Vertex map[string]string `json:"vertex"`
			}
			if err := json.Unmarshal(f.Settings, &got); err != nil || len(got.Vertex) != 2 || got.Vertex["project"] != tc.reply["project_id"] || got.Vertex["location"] != tc.reply["location"] {
				t.Errorf("settings = %s (%v); want vertex project and location %q %q only", f.Settings, err, tc.reply["project_id"], tc.reply["location"])
			}
		})
	}
}

func TestLoginFileForAnExistingAccount(t *testing.T) {
	key := keyFile("my-proj", "sa@my-proj.example")
	for _, tc := range []struct {
		name     string
		account  *protocol.Account
		options  map[string]string
		conflict bool
		location string
	}{
		{"the same project, no location asked", vertexAccount("my-proj", "us-east1", CredentialServiceAccount), nil, false, "us-east1"},
		{"the same project and location", vertexAccount("my-proj", "us-east1", CredentialServiceAccount), map[string]string{"location": "us-east1"}, false, "us-east1"},
		{"no location in the account's settings, none asked", vertexAccount("my-proj", "", CredentialServiceAccount), nil, false, "global"},
		{"no location in the account's settings, global asked", vertexAccount("my-proj", "", CredentialServiceAccount), map[string]string{"location": "global"}, false, "global"},
		{"no location in the account's settings, another asked", vertexAccount("my-proj", "", CredentialServiceAccount), map[string]string{"location": "us-central1"}, true, ""},
		{"another location asked", vertexAccount("my-proj", "us-east1", CredentialServiceAccount), map[string]string{"location": "us-west1"}, true, ""},
		{"another project", vertexAccount("other-proj", "us-east1", CredentialServiceAccount), nil, true, ""},
		{"a stored location the login refuses", vertexAccount("my-proj", "EU", CredentialServiceAccount), nil, false, "EU"},
		{"an API key credential", vertexAccount("my-proj", "us-east1", protocol.CredentialAPIKey), nil, true, ""},
		{"no credential", &protocol.Account{ID: "vertex-my-proj", Settings: vertexAccount("my-proj", "us-east1", "").Settings}, nil, true, ""},
		{"no vertex settings", &protocol.Account{ID: "vertex-my-proj", Settings: json.RawMessage(`{}`), Credential: &protocol.Credential{Kind: CredentialServiceAccount}}, nil, true, ""},
		{"unreadable settings", &protocol.Account{ID: "vertex-my-proj", Settings: json.RawMessage(`[`), Credential: &protocol.Credential{Kind: CredentialServiceAccount}}, nil, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := loginFile(context.Background(), fileCall(key, tc.options, tc.account))
			if tc.conflict {
				if f != nil {
					t.Errorf("result = %+v; want none", f)
				}
				wantFileError(t, err, llm.CodeInvalidRequest, 409, "conflict")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if f.Reply["location"] != tc.location {
				t.Errorf("reply location = %q; want %q", f.Reply["location"], tc.location)
			}
			var got struct {
				Vertex map[string]string `json:"vertex"`
			}
			if err := json.Unmarshal(f.Settings, &got); err != nil || got.Vertex["location"] != tc.location {
				t.Errorf("settings = %s (%v); want location %q", f.Settings, err, tc.location)
			}
		})
	}
}

func TestLoginFileTakesOnlyTheServiceAccountMethod(t *testing.T) {
	for _, method := range []string{"api_key", "", "unknown"} {
		call := fileCall(keyFile("my-proj", ""), nil, nil)
		call.Method = method
		f, err := loginFile(context.Background(), call)
		if f != nil {
			t.Errorf("method %q: result = %+v; want none", method, f)
		}
		wantFileError(t, err, llm.CodeUnsupported, 0, "")
	}
}

func TestDescribeDeclaresTheKeyFile(t *testing.T) {
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	info := ext.Info()
	if !slices.Contains(info.Operations, protocol.OpLoginFile) || info.ProtocolMinor < protocol.DeclaresMinor {
		t.Errorf("describe says operations %v, minor %d; want login_file with minor %d or more", info.Operations, info.ProtocolMinor, protocol.DeclaresMinor)
	}
	taking := 0
	for _, m := range info.LoginMethods {
		if m.File == nil {
			continue
		}
		taking++
		want := protocol.LoginFile{Import: "vertex", Input: "service_account", Options: []string{"location"}}
		if m.Method != "service_account" || m.File.Import != want.Import || m.File.Input != want.Input || !slices.Equal(m.File.Options, want.Options) {
			t.Errorf("method %q takes file %+v; want service_account with %+v", m.Method, *m.File, want)
		}
	}
	if taking != 1 {
		t.Errorf("%d login methods take a file; want only service_account: %+v", taking, info.LoginMethods)
	}
}
