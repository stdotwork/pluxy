package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

type approver struct {
	srv   *oauthtest.Server
	shown protocol.Prompt
}

func (a *approver) Prompt(p protocol.Prompt) error {
	a.shown = p
	a.srv.ApproveDevice(p.UserCode)
	return nil
}

func TestDeviceLoginPollsAgainAfterTransientReplies(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srv := oauthtest.New(t)
	srv.DevicePolls = []int{429, 503, 502}
	user := &approver{srv: srv}
	g, err := deviceLogin(ctx, srv.URL, user)
	if err != nil {
		t.Fatalf("a 429, a 503 and a 502 on the poll ended the login: %v", err)
	}
	if g.Credential.AccessToken == "" {
		t.Errorf("grant %+v has no access token", g)
	}
	if user.shown.ExpiresIn <= 0 || user.shown.ExpiresIn > int64(24*time.Hour/time.Second) {
		t.Errorf("the prompt says the code lives %d seconds", user.shown.ExpiresIn)
	}
}

func TestAPIKeyLoginChecksTheKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srv := oauthtest.New(t)
	key := srv.IssueToken("text")
	for _, c := range []struct {
		name      string
		input     string
		code      string
		retryable bool
	}{
		{"the key", key, "", false},
		{"the key with spaces and a line break around it", "  " + key + "\n", "", false},
		{"a key the provider does not know", "not-a-valid-key", llm.CodeAuth, false},
		{"no key", "", llm.CodeInvalidRequest, false},
		{"blank", "  ", llm.CodeInvalidRequest, false},
		{"a line break inside", "key\nkey", llm.CodeInvalidRequest, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, err := apiKeyLogin(ctx, srv.URL, map[string]string{"api_key": c.input})
			if c.code == "" {
				if err != nil || g.Credential.Kind != protocol.CredentialAPIKey || g.Credential.APIKey != key {
					t.Errorf("grant %+v, err %v, want the trimmed key as an API key", g, err)
				}
				return
			}
			sdktest.WantError(t, err, c.code, c.retryable)
			var e *llm.Error
			if errors.As(err, &e) && c.code == llm.CodeAuth && e.Message != "the key was refused" {
				t.Errorf("message %q", e.Message)
			}
		})
	}
}
