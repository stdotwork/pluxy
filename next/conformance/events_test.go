package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func serveFakeEvents() {
	flaw := os.Getenv("PLUXY_CONFORMANCE_EVENTS_FLAW")
	err := sdk.Serve(sdk.Extension{ID: "test/listener", Version: "0.1.0",
		Events: func(ctx context.Context, ev protocol.Event) {
			switch {
			case flaw == "exits-after-lost" && ev.Lost > 0, flaw == "exits-on-unlisted" && ev.Type != protocol.EventQuotaUpdated:
				os.Exit(1)
			case flaw == "exits-after-lost":
				time.Sleep(time.Millisecond)
			}
			if flaw != "no-calls" && ev.Type == protocol.EventQuotaUpdated {
				if flaw == "reads-0.46" {
					var q protocol.QuotaReading
					if json.Unmarshal(ev.Data, &q) == nil {
						_, _ = sdk.HostFrom(ctx).RefreshQuota(ctx, q.Account)
						_, _ = sdk.HostFrom(ctx).AccountModels(ctx, q.Account)
					}
				}
				err := sdk.HostFrom(ctx).StatePut(ctx, "last", ev.ID)
				var le *llm.Error
				if flaw == "exits-on-denied" && errors.As(err, &le) && le.Code == protocol.CodePermissionDenied {
					os.Exit(1)
				}
			}
			if f, err := os.OpenFile("handled.tmp", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				fmt.Fprintln(f, ev.ID)
				f.Close()
			}
		},
	})
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func fakeEventsManifest(t *testing.T, flaw string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nexport PLUXY_CONFORMANCE_TEST_MODE=events PLUXY_CONFORMANCE_EVENTS_FLAW=%q\nexec %q\n", flaw, self)
	if err := os.WriteFile(filepath.Join(dir, "ext.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version":2,"id":"test/listener","version":"0.1.0","title":"Fake listener","summary":"A listener for the conformance kit's tests.",
		"protocol":[0],"programs":{%q:"ext.sh"},"permissions":["quota.read","accounts.read"],"contributes":{"events":["quota.updated"]}}`, runtime.GOOS+"/"+runtime.GOARCH)
	mpath := filepath.Join(dir, host.ManifestFile)
	if err := os.WriteFile(mpath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return mpath
}

func handledFile(dir string) func(*testing.T) []uint64 {
	return func(*testing.T) []uint64 {
		b, _ := os.ReadFile(filepath.Join(dir, "handled.tmp"))
		var ids []uint64
		for _, line := range strings.Fields(string(b)) {
			var id uint64
			if _, err := fmt.Sscan(line, &id); err == nil {
				ids = append(ids, id)
			}
		}
		return ids
	}
}

func fakeEventsKit(t *testing.T, flaw string, seenByFile bool, calls ...string) *kit {
	t.Helper()
	manifest := fakeEventsManifest(t, flaw)
	target := Target{
		Manifest: manifest,
		Events:   []protocol.Event{{Type: protocol.EventQuotaUpdated, Data: json.RawMessage(`{"account":"alpha-1"}`)}},
		Calls:    calls,
	}
	if seenByFile {
		target.Handled = handledFile(filepath.Dir(manifest))
	}
	m, err := host.LoadManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return &kit{manifest: m, target: target}
}

func startEventRun(t *testing.T, k *kit) *eventRun {
	t.Helper()
	r := &eventRun{k: k, t: t, core: NewCore(), next: firstEventID}
	r.ext = r.core.Start(t, k.target.Manifest, nil)
	return r
}

func TestEventsCheckPassesAListenerThatFollowsTheProtocol(t *testing.T) {
	for name, k := range map[string]*kit{
		"seen by a file": fakeEventsKit(t, "", true, protocol.HostStatePut),
		"seen by a call": fakeEventsKit(t, "", false, protocol.HostStatePut),
	} {
		t.Run(name, func(t *testing.T) { t.Run("events", k.events) })
	}
}

func TestEventsCheckSkipsWithoutAWayToSeeAnEventHandled(t *testing.T) {
	k := fakeEventsKit(t, "", false)
	t.Run("events", func(t *testing.T) {
		t.Cleanup(func() {
			if !t.Skipped() {
				t.Error("the events check ran with neither Target.Handled nor Target.Calls; want it skipped")
			}
		})
		k.events(t)
	})
}

func TestFakeCoreAnswersStateFromItsStoreAndTheRestFromAnswer(t *testing.T) {
	k := fakeEventsKit(t, "", false, protocol.HostStatePut)
	r := startEventRun(t, k)
	if err := r.deliver(k.target.Events[0], wait); err != nil {
		t.Fatal(err)
	}
	if got := r.core.CallsOf(protocol.HostStatePut); len(got) != 1 || string(got[0].Params) != `{"key":"last","value":1000}` {
		t.Fatalf("calls %+v; want one state.put of the event's id", got)
	}
	if v, ok := r.core.State("last"); !ok || string(v) != "1000" {
		t.Errorf("the fake core's state at last = %s, %v; want 1000", v, ok)
	}
	c := NewCore()
	c.Answer = func(method string, params json.RawMessage) (json.RawMessage, *llm.Error) {
		return json.RawMessage(`{"id":"n-1"}`), nil
	}
	if res, err := c.Call(context.Background(), "x/y", protocol.HostNotify, json.RawMessage(`{}`)); err != nil || string(res) != `{"id":"n-1"}` {
		t.Errorf("notify answered %s, %v; want Answer's result", res, err)
	}
	c.Deny(true)
	if _, err := c.Call(context.Background(), "x/y", protocol.HostStateGet, json.RawMessage(`{"key":"a"}`)); err == nil || err.Code != protocol.CodePermissionDenied {
		t.Errorf("a call while denying answered %v; want permission_denied", err)
	}
}

func TestFakeCoreAnswersTheReadsOfProtocol46(t *testing.T) {
	k := fakeEventsKit(t, "reads-0.46", false, protocol.HostQuotaRefresh, protocol.HostAccountsModels)
	r := startEventRun(t, k)
	if err := r.deliver(k.target.Events[0], wait); err != nil {
		t.Fatal(err)
	}
	if errs := r.checkCalls(); len(errs) > 0 {
		t.Fatal(errors.Join(errs...))
	}
	for _, method := range []string{protocol.HostQuotaRefresh, protocol.HostAccountsModels} {
		if got := r.core.CallsOf(method); len(got) != 1 || string(got[0].Params) != `{"account":"alpha-1"}` {
			t.Errorf("%s calls %+v; want one for alpha-1", method, got)
		}
	}
}

func TestEventsCheckFailsWhatBreaksTheProtocol(t *testing.T) {
	for _, tc := range []struct {
		flaw, want string
		run        func(*eventRun) error
		calls      []string
	}{
		{"exits-after-lost", "after a burst", (*eventRun).burst, nil},
		{"exits-on-unlisted", "type the package does not list", (*eventRun).unlisted, nil},
		{"exits-on-denied", "permission_denied", (*eventRun).denied, nil},
		{"no-calls", "did not call state.put", func(r *eventRun) error {
			if err := r.deliver(r.k.target.Events[0], wait); err != nil {
				return err
			}
			return errors.Join(r.checkCalls()...)
		}, []string{protocol.HostStatePut}},
	} {
		t.Run(tc.flaw, func(t *testing.T) {
			r := startEventRun(t, fakeEventsKit(t, tc.flaw, true, tc.calls...))
			if err := tc.run(r); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the check = %v; want an error saying %q", err, tc.want)
			}
		})
	}
}

func TestAttachCheckServesAListenerWithoutSkipping(t *testing.T) {
	k := fakeEventsKit(t, "", true)
	t.Run("serves", func(t *testing.T) {
		t.Cleanup(func() {
			if t.Skipped() {
				t.Error("the attach check skipped a listener package; want it kept")
			}
		})
		k.servesAttached(t, k.prepareAttached(t))
	})
}
