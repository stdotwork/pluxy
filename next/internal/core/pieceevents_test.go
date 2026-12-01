package core

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/events"
	"github.com/stdotwork/pluxy/next/management"
)

func nextPiecesChanged(t *testing.T, sub *events.Subscription, within time.Duration) []string {
	t.Helper()
	select {
	case ev, ok := <-sub.Events():
		if !ok {
			t.Fatal("the event stream closed")
		}
		if ev.Type != management.EventPiecesChanged {
			t.Fatalf("event %q, want pieces.changed", ev.Type)
		}
		var p management.PiecesChanged
		if err := json.Unmarshal(ev.Data, &p); err != nil {
			t.Fatal(err)
		}
		return p.Slots
	case <-time.After(within):
		t.Fatalf("no pieces.changed event within %v", within)
	}
	return nil
}

func drain(sub *events.Subscription) {
	for {
		select {
		case <-sub.Events():
		case <-time.After(500 * time.Millisecond):
			return
		}
	}
}

func TestPiecesChangedFollowsInstallTurningOffAndRemoval(t *testing.T) {
	c := startEventsCore(t)
	sub := c.Events().Subscribe([]string{management.EventPiecesChanged}, "")
	defer sub.Close()
	guard := []string{"home.card", "extension.detail"}
	installFolder(t, c, packageFolder(t, guardManifest), false)
	if got := nextPiecesChanged(t, sub, 10*time.Second); !reflect.DeepEqual(got, guard) {
		t.Errorf("after the install: %q, want %q", got, guard)
	}
	if _, err := c.SetEnabled(guardPackage, false); err != nil {
		t.Fatal(err)
	}
	if got := nextPiecesChanged(t, sub, 10*time.Second); !reflect.DeepEqual(got, guard) {
		t.Errorf("after turning it off: %q, want %q", got, guard)
	}
	if _, err := c.SetEnabled(guardPackage, true); err != nil {
		t.Fatal(err)
	}
	if got := nextPiecesChanged(t, sub, 10*time.Second); !reflect.DeepEqual(got, guard) {
		t.Errorf("after turning it on: %q, want %q", got, guard)
	}
	if err := c.RemovePackage(guardPackage, false); err != nil {
		t.Fatal(err)
	}
	if got := nextPiecesChanged(t, sub, 10*time.Second); !reflect.DeepEqual(got, guard) {
		t.Errorf("after the removal: %q, want %q", got, guard)
	}
	installFolder(t, c, themeFolder(t), false)
	expectNoEvent(t, sub)
}

func TestPiecesChangedFollowsCountersAtMostEveryTwoSeconds(t *testing.T) {
	r := startEchoCore(t, nil)
	installFolder(t, r.core, packageFolder(t, guardManifest), false)
	sub := r.core.Events().Subscribe([]string{management.EventPiecesChanged}, "")
	defer sub.Close()
	drain(sub)
	guard := []string{"home.card", "extension.detail"}
	r.chat()
	if got := nextPiecesChanged(t, sub, time.Second); !reflect.DeepEqual(got, guard) {
		t.Errorf("after a key was removed: %q, want %q", got, guard)
	}
	first := time.Now()
	r.chat()
	r.chat()
	got := nextPiecesChanged(t, sub, 4*time.Second)
	if waited := time.Since(first); waited < 1500*time.Millisecond {
		t.Errorf("the next event came %v after the first, want about 2 s", waited)
	}
	if !reflect.DeepEqual(got, guard) {
		t.Errorf("after two more keys: %q, want %q", got, guard)
	}
	expectNoEvent(t, sub)
}

func TestPiecesChangedFollowsQuotaReadings(t *testing.T) {
	r := startEchoCore(t, nil)
	installFolder(t, r.core, packageFolder(t, quotaManifest), false)
	sub := r.core.Events().Subscribe([]string{management.EventPiecesChanged}, "")
	defer sub.Close()
	drain(sub)
	if rec := manageCall(t, r.core.Management(), http.MethodGet, "/accounts/a/quota", ""); rec.Code != http.StatusOK {
		t.Fatalf("GET /accounts/a/quota: %d %s", rec.Code, rec.Body)
	}
	if got, want := nextPiecesChanged(t, sub, 5*time.Second), []string{"home.card", "account.detail"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after a quota reading: %q, want %q", got, want)
	}
	meters := readPiecesReply(t, r.core, "slot=account.detail&account=a").Pieces
	if len(meters) != 1 || string(meters[0].Data) != `{"items":[{"label":"five_hour","used_percent":42,"resets_at":1798797600}]}` {
		t.Errorf("account a's quota piece = %+v", meters)
	}
}
