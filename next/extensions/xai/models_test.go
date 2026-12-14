package main

import (
	"bytes"
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func modelIDs(list *protocol.ModelList) []string {
	var ids []string
	for _, m := range list.Models {
		ids = append(ids, m.ID)
	}
	slices.Sort(ids)
	return ids
}

func modelByID(t *testing.T, list *protocol.ModelList, id string) protocol.Model {
	t.Helper()
	i := slices.IndexFunc(list.Models, func(m protocol.Model) bool { return m.ID == id })
	if i < 0 {
		t.Fatalf("no model %s in %v", id, modelIDs(list))
	}
	return list.Models[i]
}

func levelsOf(m protocol.Model) []string {
	if m.Capabilities == nil {
		return nil
	}
	return m.Capabilities.ReasoningLevels
}

func listModels(t *testing.T, srv *xaitest.Server, id string, cred *protocol.Credential) *protocol.ModelList {
	t.Helper()
	list, err := models(context.Background(), sdk.ModelsCall{ID: "call", Account: protocol.Account{ID: id, Settings: srv.Settings(), Credential: cred}})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func apiKey(srv *xaitest.Server) *protocol.Credential {
	return &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.Key()}
}

func signIn(srv *xaitest.Server) *protocol.Credential {
	access, refresh := srv.Grant()
	return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh}
}

var embeddedIDs = []string{
	"grok-4.20-0309-non-reasoning", "grok-4.20-0309-reasoning", "grok-4.20-multi-agent-0309", "grok-4.3", "grok-4.5", "grok-4.6",
	"grok-4.7", "grok-4.7-build-fast", "grok-composer-2.5-fast", "grok-imagine-image", "grok-imagine-image-2.0", "grok-imagine-video",
	"grok-imagine-video-1.5", "grok-imagine-video-1.5-lite", "grok-tts", "grok-voice-transcribe-2.0",
}

func TestEmbeddedList(t *testing.T) {
	list, err := embeddedModels()
	if err != nil {
		t.Fatal(err)
	}
	if got := modelIDs(list); !reflect.DeepEqual(got, embeddedIDs) {
		t.Errorf("models:\n got %v\nwant %v", got, embeddedIDs)
	}
	if list.OwnedBy != "xai" {
		t.Errorf("owned_by = %q, want xai", list.OwnedBy)
	}
	for id, want := range map[string][]string{
		"grok-4.7":                   {"low", "medium", "high", "xhigh"},
		"grok-4.6":                   {"low", "medium", "high", "xhigh"},
		"grok-4.5":                   {"low", "medium", "high"},
		"grok-4.3":                   {"none", "low", "medium"},
		"grok-4.20-multi-agent-0309": {"low", "medium", "high", "xhigh"},
		"grok-4.20-0309-reasoning":   nil,
	} {
		if got := levelsOf(modelByID(t, list, id)); !slices.Equal(got, want) {
			t.Errorf("%s reasoning levels = %v, want %v", id, got, want)
		}
	}
	if c := modelByID(t, list, "grok-4.20-0309-non-reasoning").Capabilities; c == nil || c.Reasoning {
		t.Errorf("grok-4.20-0309-non-reasoning capabilities = %+v, want no reasoning", c)
	}
	for id, want := range map[string]struct{ in, out []string }{
		"grok-imagine-image":          {[]string{"text", "image"}, []string{"image"}},
		"grok-imagine-video-1.5-lite": {[]string{"text", "image"}, []string{"video"}},
		"grok-tts":                    {[]string{"text"}, []string{"audio"}},
		"grok-voice-transcribe-2.0":   {[]string{"audio"}, []string{"text"}},
	} {
		m := modelByID(t, list, id)
		if !slices.Equal(m.InputModalities, want.in) || !slices.Equal(m.OutputModalities, want.out) {
			t.Errorf("%s modalities = %v -> %v, want %v -> %v", id, m.InputModalities, m.OutputModalities, want.in, want.out)
		}
	}
}

func TestSignInPullsTheAccountsModels(t *testing.T) {
	srv := xaitest.New(t)
	srv.ListModels = true
	list := listModels(t, srv, "pull-sign-in", signIn(srv))
	if list.From != protocol.ModelListFromAccount || list.OwnedBy != "xai" {
		t.Errorf("from = %q, owned_by = %q, want account and xai", list.From, list.OwnedBy)
	}
	for _, id := range []string{"grok-4.7", "grok-4.5", "grok-4.20-0309-non-reasoning", "grok-imagine-image-2.0", "grok-imagine-video", "grok-tts", "grok-voice-transcribe-2.0"} {
		modelByID(t, list, id)
	}
	if slices.Contains(modelIDs(list), "grok-4.6") {
		t.Errorf("the list holds grok-4.6, which the proxy did not list: %v", modelIDs(list))
	}
	m := modelByID(t, list, "grok-4.7")
	if m.DisplayName != "Grok 4.7" || m.ContextLength != 256000 || m.OwnedBy != "xai" {
		t.Errorf("grok-4.7 = %+v, want the proxy's name and context window", m)
	}
	if !slices.Equal(levelsOf(m), []string{"low", "medium", "high", "xhigh"}) || !m.Capabilities.Reasoning {
		t.Errorf("grok-4.7 capabilities = %+v, want reasoning with the levels low to high", m.Capabilities)
	}
	if !m.Capabilities.Vision || !slices.Equal(m.InputModalities, []string{"text", "image"}) {
		t.Errorf("grok-4.7 takes images according to the built-in entry: %+v", m)
	}
	plain := modelByID(t, list, "grok-4.20-0309-non-reasoning")
	if plain.Capabilities == nil || plain.Capabilities.Reasoning || len(plain.Capabilities.ReasoningLevels) != 0 {
		t.Errorf("grok-4.20-0309-non-reasoning capabilities = %+v, want no reasoning", plain.Capabilities)
	}
	calls := srv.ListRequests()
	if len(calls) != 1 || calls[0].Path != "/v1/models" {
		t.Fatalf("list requests = %+v, want one GET /v1/models", calls)
	}
	h := calls[0].Header
	if h.Get("X-XAI-Token-Auth") != "xai-grok-cli" || h.Get("x-grok-client-identifier") != "grok-shell" || !strings.HasPrefix(h.Get("User-Agent"), "xai-grok-workspace/") {
		t.Errorf("the list request lacks the CLI identity: %v", h)
	}
}

func TestAPIKeyPullsTheKeysModels(t *testing.T) {
	srv := xaitest.New(t)
	srv.ListModels = true
	list := listModels(t, srv, "pull-api-key", apiKey(srv))
	if list.From != protocol.ModelListFromAccount {
		t.Errorf("from = %q, want account", list.From)
	}
	if slices.Contains(modelIDs(list), "grok-4.6") {
		t.Errorf("the list holds grok-4.6, which the key's list lacks: %v", modelIDs(list))
	}
	m := modelByID(t, list, "grok-4.7")
	if m.ContextLength != 500000 || m.Created != 1789948800 || m.Version != "1.0" || !slices.Equal(m.InputModalities, []string{"text", "image"}) {
		t.Errorf("grok-4.7 = %+v", m)
	}
	if !slices.Equal(levelsOf(m), []string{"low", "medium", "high", "xhigh"}) {
		t.Errorf("grok-4.7 levels = %v", levelsOf(m))
	}
	if got := levelsOf(modelByID(t, list, "grok-4.3")); !slices.Equal(got, []string{"none", "low", "medium"}) {
		t.Errorf("grok-4.3 levels = %v, want none to medium", got)
	}
	if c := modelByID(t, list, "grok-4.20-0309-non-reasoning").Capabilities; c == nil || c.Reasoning || len(c.ReasoningLevels) != 0 {
		t.Errorf("grok-4.20-0309-non-reasoning capabilities = %+v, want no reasoning", c)
	}
	image := modelByID(t, list, "grok-imagine-image")
	if image.ContextLength != 0 || !slices.Equal(image.OutputModalities, []string{"image"}) {
		t.Errorf("grok-imagine-image = %+v, want an image model with no context length", image)
	}
	for _, id := range []string{"grok-imagine-video", "grok-tts", "grok-voice-transcribe-2.0"} {
		modelByID(t, list, id)
	}
	if e := modelByID(t, list, "grok-embedding-1"); e.Version != "1.0.0" || !slices.Equal(e.InputModalities, []string{"text"}) || e.ContextLength != 0 {
		t.Errorf("grok-embedding-1 = %+v, want the embedding list's entry", e)
	}
	var paths []string
	for _, c := range srv.ListRequests() {
		paths = append(paths, c.Path)
		if c.Header.Get("x-grok-client-identifier") != "" || !strings.HasPrefix(c.Header.Get("Authorization"), "Bearer xaitest-key-") {
			t.Errorf("%s was sent with %v, want the key alone", c.Path, c.Header)
		}
	}
	if want := []string{"/v1/models", "/v1/language-models", "/v1/image-generation-models", "/v1/video-generation-models", "/v1/embedding-models"}; !slices.Equal(paths, want) {
		t.Errorf("list requests = %v, want %v", paths, want)
	}
}

func TestAPIKeyPullWithoutTheTypedLists(t *testing.T) {
	srv := xaitest.New(t)
	srv.ListModels = true
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/v1/models" {
			return false
		}
		if strings.HasSuffix(r.URL.Path, "-models") {
			http.NotFound(w, r)
			return true
		}
		return false
	}
	list := listModels(t, srv, "pull-untyped", apiKey(srv))
	if list.From != protocol.ModelListFromAccount {
		t.Fatalf("from = %q, want account", list.From)
	}
	m := modelByID(t, list, "grok-4.7")
	if !slices.Equal(m.InputModalities, []string{"text", "image"}) || m.ContextLength != 500000 {
		t.Errorf("grok-4.7 = %+v, want the built-in entry's modalities", m)
	}
}

func TestFailedPullServesTheBuiltInList(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		login  bool
	}{
		{"api key unavailable", http.StatusServiceUnavailable, false},
		{"api key refused", http.StatusForbidden, false},
		{"sign-in unavailable", http.StatusBadGateway, true},
		{"sign-in refused", http.StatusUnauthorized, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logged bytes.Buffer
			restore := modelLog
			defer func() { modelLog = restore }()
			modelLog = sdk.NewModelListLog("xai", &logged)
			srv := xaitest.New(t)
			srv.ListModels, srv.ModelsStatus = true, tc.status
			cred := apiKey(srv)
			if tc.login {
				cred = signIn(srv)
			}
			list := listModels(t, srv, "fail-"+tc.name, cred)
			if list.From != protocol.ModelListFromExtension || !reflect.DeepEqual(modelIDs(list), embeddedIDs) {
				t.Errorf("from = %q, models %v, want the built-in list from the extension", list.From, modelIDs(list))
			}
			if !strings.Contains(logged.String(), "serving the built-in list") || strings.Contains(logged.String(), cred.APIKey+cred.AccessToken) {
				t.Errorf("log = %q, want a note without the token", logged.String())
			}
		})
	}
}

func TestPullFallsBackWithoutAServerOrACredential(t *testing.T) {
	var logged bytes.Buffer
	restore := modelLog
	defer func() { modelLog = restore }()
	modelLog = sdk.NewModelListLog("xai", &logged)
	srv := xaitest.New(t)
	key := apiKey(srv)
	srv.Close()
	for name, cred := range map[string]*protocol.Credential{"unreachable": key, "no credential": nil} {
		list := listModels(t, srv, "fallback-"+name, cred)
		if list.From != protocol.ModelListFromExtension || !reflect.DeepEqual(modelIDs(list), embeddedIDs) {
			t.Errorf("%s: from = %q, models %v, want the built-in list", name, list.From, modelIDs(list))
		}
	}
}
