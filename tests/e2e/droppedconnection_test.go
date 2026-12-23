package e2e

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type lastRequest struct{ at atomic.Int64 }

func (l *lastRequest) note() { l.at.Store(time.Now().UnixNano()) }

func (l *lastRequest) waitQuiet() {
	for time.Since(time.Unix(0, l.at.Load())) < 300*time.Millisecond {
		time.Sleep(20 * time.Millisecond)
	}
}

type scriptedUpstream struct {
	*httptest.Server
	last   lastRequest
	mu     sync.Mutex
	script []string
	sends  int
}

func newScriptedUpstream(t *testing.T, script ...string) *scriptedUpstream {
	t.Helper()
	u := &scriptedUpstream{script: append([]string{"answer"}, script...)}
	u.Server = httptest.NewServer(u)
	t.Cleanup(u.Close)
	return u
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
	return u.sends - 1
}

func TestSendsOfOneRequestOverTwoAccounts(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name          string
		first, second []string
		sends         [2]int
		status        int
		size          int
		alone         bool
	}{
		{"reset", []string{"reset"}, nil, [2]int{2, 0}, http.StatusOK, 10, false},
		{"reset, one account", []string{"reset"}, nil, [2]int{2, 0}, http.StatusOK, 10, true},
		{"reset during a large upload", []string{"cut"}, nil, [2]int{2, 0}, http.StatusOK, 2 << 20, false},
		{"reset during a large upload, one account", []string{"cut"}, nil, [2]int{2, 0}, http.StatusOK, 2 << 20, true},
		{"silence until the header limit", []string{"silent"}, nil, [2]int{1, 1}, http.StatusOK, 10, false},
		{"header limit after the resend", []string{"reset", "silent"}, []string{"reset", "silent"}, [2]int{2, 0}, http.StatusServiceUnavailable, 10, false},
		{"reset of the resend", []string{"reset", "reset"}, []string{"reset", "reset"}, [2]int{2, 0}, http.StatusServiceUnavailable, 10, false},
		{"no new connection", []string{"gone"}, nil, [2]int{1, 1}, http.StatusOK, 10, false},
		{"no new connection, second account stale too", []string{"gone"}, []string{"reset"}, [2]int{1, 2}, http.StatusOK, 10, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a, b := newScriptedUpstream(t, c.first...), newScriptedUpstream(t, c.second...)
			account := func(id, url string) map[string]any {
				return map[string]any{"id": id, "settings": map[string]any{"base_url": url + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": "sk-" + id}, "timeouts": map[string]any{"header_ms": 600}}
			}
			accounts, warmUps := []any{account("a", a.URL), account("b", b.URL)}, []string{"a", "b"}
			if c.alone {
				accounts, warmUps = accounts[:1], warmUps[:1]
				b.sends = 1
			}
			base := runCore(t, map[string]any{
				"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
				"routing": map[string]any{"strategy": "fill-first"},
				"extension": map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"),
					"accounts": accounts},
			})
			ask := func(pin, content string) (int, string) {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions",
					strings.NewReader(`{"model":"gpt-test","messages":[{"role":"user","content":"`+content+`"}]}`))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+clientKey)
				if pin != "" {
					req.Header.Set("X-Pluxy-Account", pin)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				body, _ := io.ReadAll(resp.Body)
				return resp.StatusCode, string(body)
			}
			for _, id := range warmUps {
				if status, body := ask(id, "hi"); status != http.StatusOK {
					t.Fatalf("warming account %s: %d %s", id, status, body)
				}
			}
			a.last.waitQuiet()
			b.last.waitQuiet()
			status, body := ask("", strings.Repeat("x", c.size))
			if sends := [2]int{a.sentAfterWarmUp(), b.sentAfterWarmUp()}; sends != c.sends || status != c.status {
				t.Errorf("sent %v times to the two accounts, status %d, body %.400s; want %v and %d", sends, status, body, c.sends, c.status)
			}
		})
	}
}
