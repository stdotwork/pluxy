package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	serviceAccountMethod  = "service_account"
	defaultImportLocation = "us-central1"
	importAuthCode        = "invalid_service_account"
)

var serviceAccountFile = &protocol.LoginFile{Import: "vertex", Input: serviceAccountMethod, Options: []string{"location"}}

func loginFile(_ context.Context, call sdk.LoginFileCall) (*protocol.FileAccount, error) {
	if call.Method != serviceAccountMethod {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("login method %q takes no file", call.Method), Scope: llm.ScopeRequest}
	}
	var key map[string]any
	if err := json.Unmarshal([]byte(call.Input[serviceAccountMethod]), &key); err != nil {
		return nil, fileRefused("invalid_json", "invalid json: "+err.Error())
	}
	if pk, _ := key["private_key"].(string); strings.TrimSpace(pk) == "" {
		return nil, fileRefused(importAuthCode, "invalid service account: service account missing private_key")
	}
	project := strings.TrimSpace(stringMember(key, "project_id"))
	if project == "" {
		return nil, fileRefused("project_id_missing", "project_id missing")
	}
	email := strings.TrimSpace(stringMember(key, "client_email"))
	location := strings.TrimSpace(call.Input["location"])
	asked := location != ""
	if !asked {
		location = defaultImportLocation
	}
	id := "vertex-" + strings.NewReplacer("/", "_", `\`, "_", ":", "_", " ", "-").Replace(project)
	if a := call.Account; a != nil {
		var have struct {
			Vertex struct {
				Project  string `json:"project"`
				Location string `json:"location"`
			} `json:"vertex"`
		}
		_ = json.Unmarshal(a.Settings, &have)
		if a.Credential == nil || a.Credential.Kind != CredentialServiceAccount || have.Vertex.Project != project {
			return nil, fileConflict(fmt.Sprintf("account %q exists and is not project %q's Vertex service account; remove it or import into another account", id, project))
		}
		current := have.Vertex.Location
		if current == "" {
			current = "global"
		}
		if asked && location != current {
			return nil, fileConflict(fmt.Sprintf("account %q uses location %q; to change it, remove the account and import the key again", id, current))
		}
		location = current
	}
	settings, _ := json.Marshal(map[string]any{"vertex": map[string]string{"project": project, "location": location}})
	label := project
	if email != "" {
		label += " (" + email + ")"
	}
	return &protocol.FileAccount{
		ID:       id,
		Settings: settings,
		Label:    label,
		Reply:    map[string]string{"project_id": project, "email": email, "location": location},
		AuthCode: importAuthCode,
	}, nil
}

func stringMember(m map[string]any, name string) string {
	s, _ := m[name].(string)
	return s
}

func fileRefused(code, msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, ProviderCode: code, Message: msg, Scope: llm.ScopeRequest}
}

func fileConflict(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusConflict, ProviderCode: "conflict", Message: msg, Scope: llm.ScopeRequest}
}
