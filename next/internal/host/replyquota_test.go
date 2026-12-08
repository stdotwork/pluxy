package host

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type heardQuota struct {
	ext, account string
	q            *protocol.Quota
	read         time.Time
}

func quotaExt(minor int, heard *[]heardQuota) *Extension {
	return &Extension{manifest: &Manifest{ID: "acme/test"}, info: protocol.Info{ProtocolMinor: minor},
		opts: Options{ReplyQuota: func(ext, account string, q *protocol.Quota, read time.Time) {
			*heard = append(*heard, heardQuota{ext, account, q, read})
		}}}
}

func shownQuota() *protocol.Quota {
	used := 12.0
	return &protocol.Quota{Plan: "Pro for sk-secret-value-1234", Limits: []protocol.QuotaLimit{
		{ID: "five_hour", Label: "5-hour limit sk-secret-value-1234", UsedPercent: &used, ResetsAt: 2_000_000_000},
	}}
}

func TestReplyQuotaReachesCoreWithoutTheAccountsSecrets(t *testing.T) {
	var heard []heardQuota
	e := quotaExt(ReplyQuotaMinor, &heard)
	p := pieces{secrets: []string{"sk-secret-value-1234"}}
	ev := e.takeQuota("work", llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{}, AccountQuota: shownQuota(),
		AccountQuotaAt: 1_800_000_000_123}, nil, p)
	if ev.AccountQuota != nil || ev.AccountQuotaAt != 0 {
		t.Fatal("the event still carries the quota after core took it")
	}
	if len(heard) != 1 || heard[0].ext != "acme/test" || heard[0].account != "work" || !heard[0].read.Equal(time.UnixMilli(1_800_000_000_123)) {
		t.Fatalf("heard %+v, want one reading of work from acme/test, read at the time the extension sent", heard)
	}
	q := heard[0].q
	if strings.Contains(q.Plan, "sk-secret") || strings.Contains(q.Limits[0].Label, "sk-secret") {
		t.Fatalf("reading kept the secret: %+v", q)
	}
	if *q.Limits[0].UsedPercent != 12 || q.Limits[0].ResetsAt != 2_000_000_000 {
		t.Fatalf("reading values = %+v, want them unchanged", q.Limits[0])
	}
}

func TestReplyQuotaIsTakenOnlyWhereTheProtocolPutsIt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		minor int
		ev    llm.Event
		heard int
	}{
		{"finish", ReplyQuotaMinor, llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{}}, 1},
		{"error", ReplyQuotaMinor, llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeQuota}}, 1},
		{"text delta", ReplyQuotaMinor, llm.Event{Type: llm.EventTextDelta}, 0},
		{"older extension", ReplyQuotaMinor - 1, llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var heard []heardQuota
			ev := tc.ev
			ev.AccountQuota = shownQuota()
			if got := quotaExt(tc.minor, &heard).takeQuota("work", ev, nil, pieces{}); got.AccountQuota != nil {
				t.Error("the event still carries the quota")
			}
			if len(heard) != tc.heard {
				t.Errorf("heard %d readings, want %d", len(heard), tc.heard)
			}
		})
	}
}

func TestReplyQuotaWithABadAmountIsDropped(t *testing.T) {
	var heard []heardQuota
	q := shownQuota()
	nan := math.NaN()
	q.Limits[0].UsedPercent = &nan
	quotaExt(ReplyQuotaMinor, &heard).takeQuota("work", llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{}, AccountQuota: q}, nil, pieces{})
	q = shownQuota()
	q.Limits[0].ID = ""
	quotaExt(ReplyQuotaMinor, &heard).takeQuota("work", llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{}, AccountQuota: q}, nil, pieces{})
	if len(heard) != 0 {
		t.Fatalf("heard %+v, want nothing from readings the quota operation would refuse", heard)
	}
}
