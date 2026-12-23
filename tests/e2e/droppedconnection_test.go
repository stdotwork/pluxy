package e2e

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type droppingUpstream struct {
	mu       sync.Mutex
	served   map[string]bool
	resets   int
	answered []string
}

func (d *droppingUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	d.mu.Lock()
	dead := d.served[r.RemoteAddr]
	d.served[r.RemoteAddr] = true
	if dead {
		d.resets++
	}
	d.mu.Unlock()
	if dead {
		c, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			panic(err)
		}
		_ = c.(*net.TCPConn).SetLinger(0)
		c.Close()
		return
	}
	_, _ = io.Copy(io.Discard, r.Body)
	d.mu.Lock()
	d.answered = append(d.answered, keyOf(r))
	d.mu.Unlock()
	okReply(w)
}

func TestRequestOnADroppedConnectionIsAnswered(t *testing.T) {
	t.Parallel()
	for _, keys := range [][]string{{"sk-a"}, {"sk-a", "sk-b"}} {
		for name, size := range map[string]int{"small": 10, "large": 2 << 20} {
			t.Run(fmt.Sprintf("%d accounts, %s request", len(keys), name), func(t *testing.T) {
				d := &droppingUpstream{served: map[string]bool{}}
				srv := httptest.NewServer(d)
				t.Cleanup(srv.Close)
				base := startCoreAccounts(t, &upstream{Server: srv}, map[string]any{"strategy": "fill-first"}, keys...)
				ask := func(content string) (int, string) {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","messages":[{"role":"user","content":"`+content+`"}]}`)
					defer resp.Body.Close()
					b, _ := io.ReadAll(resp.Body)
					return resp.StatusCode, string(b)
				}
				if status, b := ask("hi"); status != http.StatusOK {
					t.Fatalf("first request: %d %s", status, b)
				}
				status, b := ask(strings.Repeat("x", size))
				d.mu.Lock()
				defer d.mu.Unlock()
				if status != http.StatusOK || d.resets != 1 || strings.Join(d.answered, " ") != "sk-a sk-a" {
					t.Errorf("status %d, %d resets, answered for %v, body %.300s; want one reset, then 200 from sk-a", status, d.resets, d.answered, b)
				}
			})
		}
	}
}

type scriptedUpstream struct {
	*httptest.Server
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
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	_, _ = io.Copy(io.Discard, r.Body)
	u.mu.Lock()
	act := "answer"
	if u.sends < len(u.script) {
		act = u.script[u.sends]
	}
	u.sends++
	u.mu.Unlock()
	switch act {
	case "answer":
		okReply(w)
	case "silent":
		<-r.Context().Done()
	case "gone":
		u.Listener.Close()
		fallthrough
	case "reset":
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
	}{
		{"reset", []string{"reset"}, nil, [2]int{2, 0}, http.StatusOK},
		{"silence until the header limit", []string{"silent"}, nil, [2]int{1, 1}, http.StatusOK},
		{"header limit after the resend", []string{"reset", "silent"}, []string{"reset", "silent"}, [2]int{2, 0}, http.StatusServiceUnavailable},
		{"reset of the resend", []string{"reset", "reset"}, []string{"reset", "reset"}, [2]int{2, 0}, http.StatusServiceUnavailable},
		{"no new connection", []string{"gone"}, nil, [2]int{1, 1}, http.StatusOK},
		{"no new connection, second account stale too", []string{"gone"}, []string{"reset"}, [2]int{1, 2}, http.StatusOK},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a, b := newScriptedUpstream(t, c.first...), newScriptedUpstream(t, c.second...)
			account := func(id, url string) map[string]any {
				return map[string]any{"id": id, "settings": map[string]any{"base_url": url + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": "sk-" + id}, "timeouts": map[string]any{"header_ms": 600}}
			}
			base := runCore(t, map[string]any{
				"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
				"routing": map[string]any{"strategy": "fill-first"},
				"extension": map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"),
					"accounts": []any{account("a", a.URL), account("b", b.URL)}},
			})
			ask := func(pin string) (int, string) {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions",
					strings.NewReader(`{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`))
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
			for _, id := range []string{"a", "b"} {
				if status, body := ask(id); status != http.StatusOK {
					t.Fatalf("warming account %s: %d %s", id, status, body)
				}
			}
			status, body := ask("")
			if sends := [2]int{a.sentAfterWarmUp(), b.sentAfterWarmUp()}; sends != c.sends || status != c.status {
				t.Errorf("sent %v times to the two accounts, status %d, body %.400s; want %v and %d", sends, status, body, c.sends, c.status)
			}
		})
	}
}
