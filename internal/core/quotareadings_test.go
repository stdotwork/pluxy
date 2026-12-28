package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/quotastore"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestLateReplyFromThePreviousProviderCannotReplaceQuota(t *testing.T) {
	r := startRulesCore(t)
	c := r.core
	c.replyQuota(echoFakeID, "a", &protocol.Quota{Plan: "current"}, time.Now())
	c.replyQuota("test/previous", "a", &protocol.Quota{Plan: "previous"}, time.Now())
	if q := r.account("a").Quota; q == nil || q.Quota.Plan != "current" {
		t.Error("a late reply replaced the current provider's quota")
	}
	if history, err := c.quotaHistory("a", time.Time{}, time.Time{}); err != nil || len(history) != 1 || history[0].Quota.Plan != "current" {
		t.Errorf("quota history has %d readings, error %v, want just the current provider", len(history), err)
	}
}

func TestQuotaRestoreSeparatesProvidersEvenWithoutTheLatestFile(t *testing.T) {
	for _, tc := range []struct {
		name, provider string
		latest         bool
	}{
		{"same", echoFakeID, true},
		{"other", "test/previous", true},
		{"untagged", "", true},
		{"other history only", "test/previous", false},
		{"same history only", echoFakeID, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			quota := func(used float64) *protocol.Quota {
				return &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", WindowSeconds: 18000, ResetsAt: now.Add(2 * time.Hour).Unix(), UsedPercent: &used}}}
			}
			r := startEchoCoreAfter(t, func(doc map[string]any) {
				doc["routing"] = map[string]any{"quota_refresh_ms": 0}
			}, func(path string) {
				dir := StateDir(path)
				s := quotastore.Open(quotastore.Options{Dir: dir, Gap: time.Nanosecond})
				for i := range 4 {
					at := now.Add(-time.Duration(4-i) * 15 * time.Minute)
					s.Note(quotastore.Reading{Account: "a", Provider: tc.provider, At: at, Source: "check", Quota: quota(float64(40 + i*10))})
				}
				s.Close()
				if !tc.latest {
					if err := os.Remove(filepath.Join(dir, "quota.json")); err != nil {
						t.Fatal(err)
					}
				}
			})
			same := tc.provider == echoFakeID
			if got := r.account("a").Quota != nil; got != (tc.latest && same) {
				t.Errorf("restored a current reading = %v, want %v", got, tc.latest && same)
			}
			history, err := r.core.quotaHistory("a", time.Time{}, time.Time{})
			want := 0
			if same || tc.provider == "" {
				want = 4
			}
			if err != nil || len(history) != want {
				t.Errorf("history has %d points, error %v, want %d", len(history), err, want)
			}
			r.core.replyQuota(echoFakeID, "a", quota(80), now)
			if got := r.account("a").Quota.EstimatedDepletion["five_hour"] != 0; got != same {
				t.Errorf("estimated depletion = %v, want %v", got, same)
			}
		})
	}
}

func TestLateQuotaFromBeforeAnAccountWasReadded(t *testing.T) {
	r := startRulesCore(t)
	read := time.Now().Add(-time.Second)
	var accounts any
	r.editConfig(func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		accounts = ext["accounts"]
		ext["accounts"] = []any{}
	})
	if err := r.core.Reload("remove account"); err != nil {
		t.Fatal(err)
	}
	r.editConfig(func(doc map[string]any) { doc["extension"].(map[string]any)["accounts"] = accounts })
	if err := r.core.Reload("re-add account"); err != nil {
		t.Fatal(err)
	}
	r.core.replyQuota(echoFakeID, "a", &protocol.Quota{Plan: "old"}, read)
	if q := r.account("a").Quota; q != nil && q.Quota.Plan == "old" {
		t.Error("a reply from before removal became the new account's quota")
	}
}
