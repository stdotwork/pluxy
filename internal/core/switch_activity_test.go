package core

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

func TestAHomeOnlySeesRequestsStartedOnItsLink(t *testing.T) {
	for _, from := range []string{"unlinked", "switch"} {
		t.Run(from, func(t *testing.T) {
			var device *Core
			path := "/link"
			if from == "switch" {
				_, device = disconnectedPair(t)
				path += "/switch/" + linkOf(t, device).SwitchRevision
			} else {
				setTestHome(t)
				device = startLinkCore(t)
			}
			other := startLinkCore(t)
			localID := device.keyID(device.Config().ClientKeys[0])
			homeID := other.keyID(other.Config().ClientKeys[0])
			if r := manageCall(t, device.Management(), http.MethodPatch, "/client-keys/"+localID, `{"label":"Laptop"}`); r.Code != http.StatusOK {
				t.Fatal(r.Code, r.Body)
			}
			code, err := other.home.NewCode(1, 0, []string{serveLink(t, other)}, nil)
			if err != nil {
				t.Fatal(err)
			}

			api := server.NewHandler(device, nil)
			old, finishOld := holdUpload(t, api, device, "before")
			if rec := manageCall(t, device.Management(), http.MethodPost, path, `{"address":"`+code.Join+`"}`); rec.Code != http.StatusOK {
				t.Fatalf("link returned %d", rec.Code)
			}
			waitFor(t, "online", func() bool { return linkOf(t, device).Connection == management.ConnectionOnline })
			waitFor(t, "shared key", func() bool {
				_, _, ok := device.Config().CallerWithKey(homeID)
				return ok
			})
			current, finishCurrent := holdUpload(t, api, device, "after")
			waitFor(t, "new request on home", func() bool {
				for _, r := range other.home.Running()[device.CoreID()] {
					if r.ID == current {
						if r.KeyID != homeID || r.Label != "" {
							t.Error("the home should see its own unlabeled key on the running upload")
						}
						return true
					}
				}
				return false
			})
			if len(other.home.Running()[device.CoreID()]) != 1 || device.requests.Len() != 2 {
				t.Error("the home should see only the new upload while the device sees both")
			}
			finishOld()
			finishCurrent()
			waitFor(t, "usage delivered", func() bool {
				s := linkOf(t, device)
				return s.UsagePending != nil && *s.UsagePending == 0
			})
			local := device.usage.Events(usage.Filter{}, 0, 10).Events
			if len(local) != 2 || local[0].ID != old || local[1].ID != current {
				t.Error("local history should keep both requests")
			}
			for _, event := range local {
				if event.KeyID != localID || event.Label != "Laptop" {
					t.Error("the device should see its own labeled key on both requests")
				}
			}
			got := other.usage.Events(usage.Filter{}, 0, 10).Events
			if len(got) != 1 || got[0].ID != current {
				t.Errorf("the home should receive only the new request, received %d", len(got))
			} else if got[0].KeyID != homeID || got[0].Label != "" {
				t.Error("the home should see its own unlabeled key in history")
			}
		})
	}
}

func holdUpload(t *testing.T, api http.Handler, device *Core, model string) (string, func()) {
	t.Helper()
	reader, writer := io.Pipe()
	body := io.MultiReader(strings.NewReader(`{"model":"`+model+`","input":"hi"}`), reader)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", body)
	req.Header.Set("Authorization", "Bearer "+device.Config().ClientKeys[0])
	req.Header.Set("Content-Type", "application/json")
	done := make(chan struct{})
	rec := httptest.NewRecorder()
	count := device.requests.Len()
	go func() { defer close(done); api.ServeHTTP(rec, req) }()
	var id string
	finish := sync.OnceFunc(func() {
		t.Helper()
		_ = writer.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("upload stuck")
		}
		if rec.Code != http.StatusNotFound || rec.Header().Get(server.TraceHeader) != id {
			t.Fatalf("expected an unknown model response for %s, got %d", id, rec.Code)
		}
	})
	t.Cleanup(finish)
	waitFor(t, "upload to start", func() bool { return device.requests.Len() == count+1 })
	id = device.requests.List()[count].ID
	return id, finish
}
