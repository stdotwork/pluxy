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
	dropAll  bool
	resets   int
	answered []string
}

func (d *droppingUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	d.mu.Lock()
	dead := d.served[r.RemoteAddr] || d.dropAll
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

func TestResendWithoutAConnectionMovesToAnotherAccount(t *testing.T) {
	t.Parallel()
	gone, alive := &droppingUpstream{served: map[string]bool{}}, &droppingUpstream{served: map[string]bool{}}
	goneSrv, aliveSrv := httptest.NewServer(gone), httptest.NewServer(alive)
	t.Cleanup(goneSrv.Close)
	t.Cleanup(aliveSrv.Close)
	account := func(key, url string) map[string]any {
		return map[string]any{"id": "acct-" + key, "settings": map[string]any{"base_url": url + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": key}}
	}
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"routing": map[string]any{"strategy": "fill-first"},
		"extension": map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{account("sk-a", goneSrv.URL), account("sk-b", aliveSrv.URL)}},
	})
	body := `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`
	postOK(t, base, body)
	goneSrv.Listener.Close()
	postOK(t, base, body)
	gone.mu.Lock()
	defer gone.mu.Unlock()
	alive.mu.Lock()
	defer alive.mu.Unlock()
	if gone.resets != 1 || len(gone.answered) != 1 || strings.Join(alive.answered, " ") != "sk-b" {
		t.Errorf("sk-a's upstream reset %d and answered %d, sk-b's answered %v; want the second request sent once to each", gone.resets, len(gone.answered), alive.answered)
	}
}

func TestRequestResetTwiceIsSentNoMore(t *testing.T) {
	t.Parallel()
	d := &droppingUpstream{served: map[string]bool{}}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	base := startCoreAccounts(t, &upstream{Server: srv}, map[string]any{"strategy": "fill-first"}, "sk-a", "sk-b")
	postOK(t, base, `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`)
	d.mu.Lock()
	d.dropAll = true
	d.mu.Unlock()
	resp := post(t, context.Background(), base, clientKey, `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	d.mu.Lock()
	defer d.mu.Unlock()
	if resp.StatusCode != http.StatusServiceUnavailable || d.resets != 2 {
		t.Errorf("status %d after %d resets, body %.300s; want 503 after 2", resp.StatusCode, d.resets, b)
	}
}
