package e2e

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestServesAgainSoonAfterTheUpstreamWasUnreachable(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	close(u.release)
	u.respond = u.streamReply
	base := startCore(t, u)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ask := func() (int, time.Duration) {
		resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		after, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return resp.StatusCode, time.Duration(after) * time.Second
	}
	if status, _ := ask(); status != http.StatusOK {
		t.Fatalf("status %d before the outage", status)
	}
	addr := u.Listener.Addr().String()
	u.Listener.Close()
	u.CloseClientConnections()
	for down := time.Now(); time.Since(down) < 12*time.Second; time.Sleep(100 * time.Millisecond) {
		if status, after := ask(); status == http.StatusOK || after > 2*time.Second {
			t.Fatalf("during the outage: status %d, Retry-After %v; want a refusal of at most 2s", status, after)
		}
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("the upstream's port was taken meanwhile: %v", err)
	}
	back := &http.Server{Handler: u.Config.Handler}
	go func() { _ = back.Serve(l) }()
	t.Cleanup(func() { _ = back.Close() })
	for up := time.Now(); ; time.Sleep(100 * time.Millisecond) {
		status, _ := ask()
		if status == http.StatusOK {
			return
		}
		if since := time.Since(up); since > 5*time.Second {
			t.Fatalf("status %d still, %v after the upstream came back", status, since)
		}
	}
}
