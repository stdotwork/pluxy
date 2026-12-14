package link

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestWhichLeasesOutliveTheLink(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		name    string
		kind    string
		expires int64
		want    bool
	}{
		{"an API key", protocol.CredentialAPIKey, 0, true},
		{"an API key with an expiry", protocol.CredentialAPIKey, now.Add(time.Hour).Unix(), true},
		{"a token with no expiry", protocol.CredentialOAuth, 0, true},
		{"a token good for a year", protocol.CredentialOAuth, now.Add(365 * 24 * time.Hour).Unix(), true},
		{"a token good for an hour", protocol.CredentialOAuth, now.Add(time.Hour).Unix(), false},
	} {
		if got := LongLived(c.kind, c.expires, now); got != c.want {
			t.Errorf("%s: LongLived = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRemovingADeviceListsTheKeysItWasSent(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	now := time.Now()
	keys := []LentKey{
		{ID: "openai-1", Extension: "pluxy/openai-compatible", Name: "work key", Kind: protocol.CredentialAPIKey},
		{ID: "claude-1", Extension: "pluxy/claude", Name: "me@example.com", Kind: protocol.CredentialOAuth, ExpiresAt: now.Add(48 * time.Hour).Unix()},
		{ID: "gone-1", Extension: "pluxy/claude", Name: "old", Kind: protocol.CredentialOAuth, ExpiresAt: now.Add(-time.Hour).Unix()},
	}
	p.home.Lend([]json.RawMessage{json.RawMessage(`{"id":"openai-1"}`)}, nil, keys)
	eventually(t, "the home records what it sent", func() bool {
		p.home.mu.Lock()
		defer p.home.mu.Unlock()
		return len(p.home.devices.list[0].Keys) == 3
	})
	p.node.Stop()
	eventually(t, "the device is offline", func() bool { return !list(t, p.home).Devices[0].Online })

	reopened := NewHome(p.homeDir+"/devices.json", Self{CoreID: homeID, Name: "server-x", Version: "1.0.0", OS: "linux"})
	t.Cleanup(reopened.Stop)
	got, err := reopened.Remove(nodeID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Keys) != 2 || got.Keys[0].ID != "openai-1" || got.Keys[0].Name != "work key" || got.Keys[0].Extension != "pluxy/openai-compatible" || got.Keys[0].Why == "" ||
		got.Keys[1].ID != "claude-1" {
		t.Fatalf("Remove listed %+v, want the API key and the token good for two days, not the expired one", got.Keys)
	}
}

func TestRemovingADeviceThatWasSentNothingLongLivedListsNothing(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	got, err := p.home.Remove(nodeID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Keys == nil || len(got.Keys) != 0 {
		t.Fatalf("keys = %#v, want an empty list", got.Keys)
	}
}
