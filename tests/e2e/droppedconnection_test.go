package e2e

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type lastRequest struct{ at atomic.Int64 }

func (l *lastRequest) note() { l.at.Store(time.Now().UnixNano()) }

func (l *lastRequest) waitQuiet(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Since(time.Unix(0, l.at.Load())) < 300*time.Millisecond {
		if time.Now().After(deadline) {
			t.Fatal("the upstream kept getting requests for 15 seconds")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type scriptedUpstream struct {
	*httptest.Server
	last       lastRequest
	warmed     chan struct{}
	warmFailed chan struct{}
	failWarm   sync.Once
	mu         sync.Mutex
	warmUps    int
	arrived    int
	script     []string
	sends      int
}

func newScriptedUpstream(t *testing.T, warmUps int, script []string) *scriptedUpstream {
	t.Helper()
	u := &scriptedUpstream{warmUps: warmUps, script: append(slices.Repeat([]string{"warm"}, warmUps), script...),
		warmed: make(chan struct{}), warmFailed: make(chan struct{})}
	u.Server = httptest.NewServer(u)
	t.Cleanup(u.Close)
	return u
}

func (u *scriptedUpstream) allWarmUpsArrive(ctx context.Context) bool {
	u.mu.Lock()
	u.arrived++
	if u.arrived == u.warmUps {
		close(u.warmed)
	}
	u.mu.Unlock()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	select {
	case <-u.warmFailed:
		return false
	default:
	}
	select {
	case <-u.warmed:
		return true
	case <-u.warmFailed:
	case <-ctx.Done():
	case <-deadline.C:
	}
	u.failWarm.Do(func() { close(u.warmFailed) })
	return false
}

func (u *scriptedUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.last.note()
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	u.mu.Lock()
	act := "answer"
	if u.sends < len(u.script) {
		act = u.script[u.sends]
	}
	u.sends++
	u.mu.Unlock()
	if act != "cut" {
		_, _ = io.Copy(io.Discard, r.Body)
	}
	switch act {
	case "warm":
		if !u.allWarmUpsArrive(r.Context()) {
			http.Error(w, "a warm-up request is missing", http.StatusBadRequest)
			return
		}
		okReply(w)
	case "answer":
		okReply(w)
	case "silent":
		<-r.Context().Done()
	case "gone":
		u.Listener.Close()
		fallthrough
	case "reset", "cut":
		c, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			panic(err)
		}
		_ = c.(*net.TCPConn).SetLinger(0)
		c.Close()
	}
}

func (u *scriptedUpstream) sentAfterWarmUp() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.sends - u.warmUps
}

func TestSendsOfOneRequest(t *testing.T) {
	t.Parallel()
	reset, cutThenReset, cutThenSilent, gone := []string{"reset"}, []string{"cut", "reset"}, []string{"cut", "silent"}, []string{"gone"}
	for _, c := range []struct {
		name     string
		accounts [][]string
		pool     int
		sends    []int
		status   int
		size     int
		lost     bool
		keyless  bool
	}{
		{"reset", [][]string{reset, nil}, 1, []int{1, 0}, http.StatusServiceUnavailable, 10, true, false},
		{"reset, one account", [][]string{reset}, 1, []int{1}, http.StatusServiceUnavailable, 10, true, false},
		{"reset during a large upload", [][]string{{"cut"}, nil}, 1, []int{2, 0}, http.StatusOK, 2 << 20, false, false},
		{"reset during a large upload, one account", [][]string{{"cut"}}, 1, []int{2}, http.StatusOK, 2 << 20, false, false},
		{"silence until the header limit", [][]string{{"silent"}, nil}, 1, []int{1, 0}, http.StatusGatewayTimeout, 10, false, false},
		{"header limit after the resend", [][]string{cutThenSilent, cutThenSilent}, 1, []int{2, 0}, http.StatusServiceUnavailable, 2 << 20, true, false},
		{"reset of the resend", [][]string{cutThenReset, cutThenReset}, 1, []int{2, 0}, http.StatusServiceUnavailable, 2 << 20, true, false},
		{"no new connection", [][]string{gone, nil}, 1, []int{1, 0}, http.StatusServiceUnavailable, 10, true, false},
		{"no new connection, three accounts", [][]string{gone, gone, gone}, 1, []int{1, 0, 0}, http.StatusServiceUnavailable, 10, true, false},
		{"model pool, reset of the resend", [][]string{slices.Repeat(cutThenReset, 3)}, 3, []int{2}, http.StatusServiceUnavailable, 2 << 20, true, false},
		{"model pool, reset, other idle ones alive", [][]string{reset}, 3, []int{1}, http.StatusServiceUnavailable, 10, true, false},
		{"reset, servers without a key", [][]string{reset, nil}, 1, []int{1, 1}, http.StatusOK, 10, false, true},
		{"reset, one server without a key", [][]string{reset}, 1, []int{1}, http.StatusServiceUnavailable, 10, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var upstreams []*scriptedUpstream
			var accounts []any
			for i, script := range c.accounts {
				u := newScriptedUpstream(t, c.pool, script)
				upstreams = append(upstreams, u)
				account := map[string]any{"id": string(rune('a' + i)), "settings": map[string]any{"base_url": u.URL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": "sk-test"}, "timeouts": map[string]any{"header_ms": 600}}
				if c.keyless {
					account["credential"] = map[string]any{"kind": "none"}
				}
				if c.pool > 1 {
					account["models"] = poolOf("gpt-test", "member-1", "member-2", "member-3")
				}
				accounts = append(accounts, account)
			}
			base := runCore(t, map[string]any{
				"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
				"routing": map[string]any{"strategy": "fill-first"},
				"extension": map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"),
					"accounts": accounts},
			})
			ask := func(pin, content string) (int, http.Header, string) {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions",
					strings.NewReader(`{"model":"gpt-test","messages":[{"role":"user","content":"`+content+`"}]}`))
				if err != nil {
					return 0, nil, err.Error()
				}
				req.Header.Set("Authorization", "Bearer "+clientKey)
				if pin != "" {
					req.Header.Set("X-Pluxy-Account", pin)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					return 0, nil, err.Error()
				}
				defer resp.Body.Close()
				body, _ := io.ReadAll(resp.Body)
				return resp.StatusCode, resp.Header, string(body)
			}
			var warm sync.WaitGroup
			for i, u := range upstreams {
				for range u.warmUps {
					warm.Go(func() {
						if status, _, body := ask(string(rune('a'+i)), "hi"); status != http.StatusOK {
							t.Errorf("warming account %d: %d %s", i, status, body)
						}
					})
				}
			}
			warm.Wait()
			if t.Failed() {
				return
			}
			for _, u := range upstreams {
				u.last.waitQuiet(t)
			}
			status, header, body := ask("", strings.Repeat("x", c.size))
			var sends []int
			for _, u := range upstreams {
				sends = append(sends, u.sentAfterWarmUp())
			}
			if !slices.Equal(sends, c.sends) || status != c.status {
				t.Errorf("sent %v times to the accounts, status %d, body %.400s; want %v and %d", sends, status, body, c.sends, c.status)
			}
			lost := strings.Contains(body, `"connection_lost"`) && strings.Contains(body, "may be paid for twice")
			if c.keyless && strings.Contains(body, "twice") {
				t.Errorf("body %.400s; want no warning about paying twice", body)
			}
			paidTwice := lost || strings.Contains(body, `"paid_timeout"`)
			if may := header.Get("X-Should-Retry") != "false"; may == paidTwice || lost != c.lost {
				t.Errorf("connection_lost %v, a client may retry %v, body %.400s; want lost %v and a retry only when it cannot be paid for twice", lost, may, body, c.lost)
			}
		})
	}
}
