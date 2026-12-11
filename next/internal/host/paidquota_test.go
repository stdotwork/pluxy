package host

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestPaidAndNoteNeedMinor63AndANoteHasALength(t *testing.T) {
	q := &protocol.Quota{Limits: []protocol.QuotaLimit{
		{ID: "a", Paid: true, Note: "Off."},
		{ID: "b", Paid: true, Note: strings.Repeat("x", protocol.MaxLimitNote+1)},
		{ID: "c", Paid: true, Note: strings.Repeat("x", protocol.MaxLimitNote)},
	}}
	str := func(s string) string { return s }

	old := &Extension{manifest: &Manifest{ID: "x"}, info: protocol.Info{ProtocolMinor: protocol.PaidMinor - 1}}
	got, err := old.cleanQuota(q, str)
	if err != nil {
		t.Fatalf("old extension: %+v", err)
	}
	for _, l := range got.Limits {
		if l.Paid || l.Note != "" {
			t.Errorf("below 0.63 limit %s kept paid=%v note=%q", l.ID, l.Paid, l.Note)
		}
	}

	current := &Extension{manifest: &Manifest{ID: "x"}, info: protocol.Info{ProtocolMinor: protocol.PaidMinor}}
	got, err = current.cleanQuota(q, str)
	if err != nil {
		t.Fatalf("current extension: %+v", err)
	}
	if l := got.Limits[0]; !l.Paid || l.Note != "Off." {
		t.Errorf("a: %+v, want paid and its note kept", l)
	}
	if l := got.Limits[1]; !l.Paid || l.Note != "" {
		t.Errorf("b: %+v, want paid kept and a note over %d bytes dropped", l, protocol.MaxLimitNote)
	}
	if l := got.Limits[2]; len(l.Note) != protocol.MaxLimitNote {
		t.Errorf("c: note of %d bytes, want it kept at the limit", len(l.Note))
	}
}
