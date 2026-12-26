package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func fakeRestartingCore(t *testing.T, listen string, settings management.Settings, startedAt func(look int64) time.Time) (srv *httptest.Server, looks *atomic.Int64) {
	t.Helper()
	looks = new(atomic.Int64)
	var asked atomic.Bool
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, management.Prefix) {
		case "GET /status":
			look := int64(0)
			if asked.Load() {
				look = looks.Add(1)
			}
			json.NewEncoder(w).Encode(management.Status{Listen: listen, StartedAt: startedAt(look)})
		case "GET /settings":
			if asked.Load() {
				panic(http.ErrAbortHandler)
			}
			json.NewEncoder(w).Encode(settings)
		case "POST /restart":
			asked.Store(true)
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(management.RestartReply{Restarting: true, Listen: "127.0.0.1:18317"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, looks
}

func TestRestartReturnsOnceCoreStartedAgain(t *testing.T) {
	first := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	srv, looks := fakeRestartingCore(t, "127.0.0.1:18317", management.Settings{}, func(look int64) time.Time {
		if look > 3 {
			return first.Add(time.Hour)
		}
		return first
	})
	out, errOut, code := runBounded(t, srv, "restart")
	if code != exitOK || looks.Load() != 4 || !strings.Contains(out, "It answers again.") {
		t.Errorf("exit %d after %d looks at the core, want 0 after the 4th, the first from the restarted core\n%s%s", code, looks.Load(), out, errOut)
	}
}

func TestRestartDoesNotWaitAtAURLThatCoreLeaves(t *testing.T) {
	for name, tt := range map[string]struct {
		listen   string
		settings management.Settings
	}{
		"another address": {listen: "0.0.0.0:18317"},
		"tls":             {listen: "127.0.0.1:18317", settings: management.Settings{TLSAfterRestart: &management.TLSSettings{Enable: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			srv, looks := fakeRestartingCore(t, tt.listen, tt.settings, func(int64) time.Time { return time.Unix(1, 0) })
			out, errOut, code := runBounded(t, srv, "restart")
			if code != exitOK || looks.Load() != 0 || !strings.Contains(out, "will answer at 127.0.0.1:18317") {
				t.Errorf("exit %d after %d looks at the old address\n%s%s", code, looks.Load(), out, errOut)
			}
		})
	}
}

func TestRestartSaysSoWhenCoreDoesNotAnswerAgain(t *testing.T) {
	wait := restartGoneWait
	restartGoneWait = 300 * time.Millisecond
	t.Cleanup(func() { restartGoneWait = wait })
	var srv *httptest.Server
	srv, _ = fakeRestartingCore(t, "127.0.0.1:18317", management.Settings{}, func(look int64) time.Time {
		if look > 0 {
			panic(http.ErrAbortHandler)
		}
		return time.Unix(1, 0)
	})
	out, errOut, code := runBounded(t, srv, "restart")
	if code != exitWaiting || !strings.Contains(errOut, "core has not answered again yet") {
		t.Errorf("exit %d\n%s%s", code, out, errOut)
	}
}
