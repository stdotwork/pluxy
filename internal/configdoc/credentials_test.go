package configdoc

import (
	"slices"
	"strings"
	"testing"
)

const credentialsOld = `{
  "listen": "127.0.0.1:8317",
  "client_keys": ["old-key"],
  "client_key_labels": {"old-id": "old"},
  "agent_keys": ["pa-old-agent"],
  "quota_keys": ["pq-old-quota"],
  "management_key": "$2a$old",
  "routing": {"strategy": "fill-first"}
}`

const credentialsNow = `{
  "listen": "127.0.0.1:9000",
  "client_keys": ["new-key-1", "new-key-2"],
  "client_key_labels": {"id-1": "work"},
  "agent_keys": ["pa-new-agent"],
  "quota_keys": ["pq-new-quota"],
  "management_key": "$2a$new"
}`

func TestCopyCredentialsKeepsTheCurrentKeysAndTheRestOfTheOldFile(t *testing.T) {
	for _, tc := range []struct {
		name     string
		yaml     bool
		old, now string
		agents   []string
		quotas   []string
	}{
		{"json", false, credentialsOld, credentialsNow, []string{"pa-new-agent"}, []string{"pq-new-quota"}},
		{"yaml", true,
			"port: 8317\napi-keys:\n  - old-key\nagent_keys:\n  - pa-old-agent\nquota_keys:\n  - pq-old-quota\nremote-management:\n  secret-key: $2a$old\nrouting:\n  strategy: fill-first\n",
			"port: 9000\napi-keys:\n  - new-key-1\n  - new-key-2\nremote-management:\n  secret-key: $2a$new\n", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old, err := Parse([]byte(tc.old), tc.yaml)
			if err != nil {
				t.Fatal(err)
			}
			now, err := Parse([]byte(tc.now), tc.yaml)
			if err != nil {
				t.Fatal(err)
			}
			if err := old.CopyCredentials(now); err != nil {
				t.Fatal(err)
			}
			b, err := old.Bytes()
			if err != nil {
				t.Fatal(err)
			}
			got, err := Parse(b, tc.yaml)
			if err != nil {
				t.Fatalf("%v\n%s", err, b)
			}
			keys, err := got.ClientKeys()
			if err != nil || !slices.Equal(keys, []string{"new-key-1", "new-key-2"}) {
				t.Fatalf("client keys %v, %v\n%s", keys, err, b)
			}
			agents, err := got.AgentKeys()
			if err != nil || !slices.Equal(agents, tc.agents) {
				t.Fatalf("agent keys %v, %v, want %v\n%s", agents, err, tc.agents, b)
			}
			quotas, err := got.QuotaKeys()
			if err != nil || !slices.Equal(quotas, tc.quotas) {
				t.Fatalf("quota keys %v, %v, want %v\n%s", quotas, err, tc.quotas, b)
			}
			text := string(b)
			for _, gone := range []string{"old-key", "$2a$old", "old-id", "pa-old-agent", "pq-old-quota"} {
				if strings.Contains(text, gone) {
					t.Fatalf("%q is still in the file:\n%s", gone, text)
				}
			}
			for _, kept := range []string{"$2a$new", "fill-first"} {
				if !strings.Contains(text, kept) {
					t.Fatalf("%q is not in the file:\n%s", kept, text)
				}
			}
			if !tc.yaml && !strings.Contains(text, `"work"`) {
				t.Fatalf("the current key label is not in the file:\n%s", text)
			}
		})
	}
}

func TestDropCredentialsLeavesNoKey(t *testing.T) {
	d, err := Parse([]byte(credentialsOld), false)
	if err != nil {
		t.Fatal(err)
	}
	d.DropCredentials()
	b, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"old-key", "$2a$old", "old-id", "client_keys", "management_key", "agent_keys", "pa-old-agent", "quota_keys", "pq-old-quota"} {
		if strings.Contains(string(b), gone) {
			t.Fatalf("%q is still in the file:\n%s", gone, b)
		}
	}
	if !strings.Contains(string(b), "fill-first") {
		t.Fatalf("the rest of the file changed:\n%s", b)
	}
}
