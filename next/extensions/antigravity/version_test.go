package main

import (
	"context"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
)

func TestClientVersion(t *testing.T) {
	if clientVersion != "2.38.0" {
		t.Errorf("clientVersion = %q, want 2.38.0", clientVersion)
	}
	if clientChangelist != "1035709027" {
		t.Errorf("clientChangelist = %q, want 1035709027", clientChangelist)
	}
	const wantUA = "antigravity/hub/2.38.0 (aidev_client; os_type=linux; arch=amd64; cl=1035709027)"
	if clientUserAgent != wantUA {
		t.Errorf("clientUserAgent = %q, want %q", clientUserAgent, wantUA)
	}
}

func TestSettingsUserAgent(t *testing.T) {
	for _, raw := range [][]byte{
		[]byte(`{"base_url":"https://daily-cloudcode-pa.googleapis.com"}`),
		[]byte(`{}`),
		nil,
	} {
		s, err := readSettings(raw)
		if err != nil {
			t.Fatalf("readSettings(%s): %v", raw, err)
		}
		if s.UserAgent != clientUserAgent {
			t.Errorf("readSettings(%s).UserAgent = %q, want %q", raw, s.UserAgent, clientUserAgent)
		}
	}

	s, err := readSettings([]byte(`{"base_url":"https://daily-cloudcode-pa.googleapis.com","user_agent":"mine/1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.UserAgent != "mine/1" {
		t.Errorf("user agent %q, want the account's own", s.UserAgent)
	}
}

func TestOnboardSendsTheAppVersion(t *testing.T) {
	srv := agtest.New(t)
	srv.NoProject = true
	access, _ := srv.Grant()
	set, _ := readSettings(srv.Settings())
	if _, err := findProject(context.Background(), set, access); err != nil {
		t.Fatal(err)
	}
	want := `"ide_version":"` + clientVersion + `"`
	for _, r := range srv.Requests() {
		if r.Path == "/v1internal:onboardUser" {
			if !strings.Contains(string(r.Body), want) {
				t.Errorf("onboardUser body %s, want %s", r.Body, want)
			}
			return
		}
	}
	t.Error("no onboardUser request")
}
