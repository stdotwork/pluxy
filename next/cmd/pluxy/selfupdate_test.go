package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/management"
)

func fakeUpdatingCore(t *testing.T, path string, task management.CoreUpdateTask, runs string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, management.Prefix) {
		case "POST " + path:
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(management.CoreUpdate{Version: task.From, Task: &task})
		case "GET /update":
			json.NewEncoder(w).Encode(management.CoreUpdate{Version: runs})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runBounded(t *testing.T, srv *httptest.Server, args ...string) (string, string, int) {
	t.Helper()
	type result struct {
		out, errOut string
		code        int
	}
	done := make(chan result, 1)
	go func() {
		out, errOut, code := runWithTerminals(srv, false, false, nil, args...)
		done <- result{out, errOut, code}
	}()
	select {
	case r := <-done:
		return r.out, r.errOut, r.code
	case <-time.After(10 * time.Second):
		t.Fatalf("pluxy %s still waits after 10s for a core that already restarted", strings.Join(args, " "))
	}
	return "", "", 0
}

func TestUpdateFollowsACoreThatRestartedBeforeTheFirstLook(t *testing.T) {
	task := management.CoreUpdateTask{Action: management.CoreUpdateActionRollback, From: "1.1.0", To: "1.0.0", State: management.CoreUpdateInstalling}
	out, errOut, code := runBounded(t, fakeUpdatingCore(t, "/update/rollback", task, "1.0.0"), "update", "--rollback")
	if code != exitOK || !strings.Contains(out, "Rolled pluxy back from 1.1.0 to 1.0.0") {
		t.Errorf("exit %d\n%s%s", code, out, errOut)
	}
}

func TestUpdateSaysSoWhenCoreCameBackAsTheOldVersion(t *testing.T) {
	task := management.CoreUpdateTask{Action: management.CoreUpdateActionUpdate, From: "1.0.0", To: "1.1.0", State: management.CoreUpdateInstalling}
	out, errOut, code := runBounded(t, fakeUpdatingCore(t, "/update", task, "1.0.0"), "update")
	if code != exitChange || !strings.Contains(errOut, "came back as pluxy 1.0.0, not 1.1.0") {
		t.Errorf("exit %d\n%s%s", code, out, errOut)
	}
}

func TestUpdateGivesUpAfterTheRestartWaitWhenCoreGoesAwayBeforeItSaysItRestarts(t *testing.T) {
	wait := selfUpdateRestartWait
	selfUpdateRestartWait = 300 * time.Millisecond
	t.Cleanup(func() { selfUpdateRestartWait = wait })
	task := management.CoreUpdateTask{Action: management.CoreUpdateActionUpdate, From: "1.0.0", To: "1.1.0", State: management.CoreUpdateInstalling}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(management.CoreUpdate{Version: task.From, Task: &task})
			return
		}
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	out, errOut, code := runBounded(t, srv, "update")
	if code != exitWaiting || !strings.Contains(errOut, "core has not come back as pluxy 1.1.0 yet") {
		t.Errorf("exit %d\n%s%s", code, out, errOut)
	}
}
