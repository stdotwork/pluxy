package core

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/management"
)

func TestReconnectWakesOnlyTheSavedHomeShownWhileOffline(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	links := home.LinkHandler(home.Management())
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+link.WellKnown, home.ServeDescriptor)
	var tries atomic.Int32
	mux.HandleFunc(link.Prefix, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && tries.Add(1) <= 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		links.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	code, err := home.home.NewCode(1, 0, []string{srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := device.Management()
	if rec := manageCall(t, h, http.MethodPost, "/link", `{"address":"`+code.Join+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("join = %d", rec.Code)
	}
	waitFor(t, "waiting at least two seconds before the fourth try", func() bool {
		return tries.Load() == 3 && linkOf(t, device).Connection == management.ConnectionOffline
	})
	offline := linkOf(t, device)
	if offline.ReconnectRevision == "" {
		t.Fatal("no reconnect action advertised for the saved home")
	}
	post := func(revision string, want int) {
		t.Helper()
		rec := manageCall(t, h, http.MethodPost, "/link/reconnect/"+revision, "")
		if rec.Code != want {
			t.Fatalf("reconnect = %d %s, want %d", rec.Code, rec.Body, want)
		}
	}
	post("stale", http.StatusConflict)
	sub := device.events.Subscribe([]string{management.EventLinkChanged}, "")
	t.Cleanup(sub.Close)
	start := time.Now()
	post(offline.ReconnectRevision, http.StatusAccepted)
	awaitChange(t, sub, management.EventLinkChanged, "the same device reconnected", func() bool {
		return linkOf(t, device).Connection == management.ConnectionOnline
	})
	if took := time.Since(start); took >= 1500*time.Millisecond {
		t.Fatalf("reconnect took %s, want it to interrupt the automatic wait", took)
	}
	online := linkOf(t, device)
	if online.ReconnectRevision != "" || online.Home.CoreID != offline.Home.CoreID || online.Home.Address != srv.URL ||
		!online.LinkedAt.Equal(*offline.LinkedAt) || online.Match != offline.Match || tries.Load() != 4 {
		t.Fatalf("unexpected link after %d tries: %+v", tries.Load(), online)
	}
	post(offline.ReconnectRevision, http.StatusConflict)
	if rec := manageCall(t, h, http.MethodDelete, "/link", ""); rec.Code != http.StatusOK {
		t.Fatalf("unlink = %d", rec.Code)
	}
	post(offline.ReconnectRevision, http.StatusConflict)
}
