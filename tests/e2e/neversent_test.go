package e2e

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestNeverSentRequestMovesToTheNextAccount(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Read(make([]byte, 16<<10))
			c.Close()
		}
	}()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(proxy.Close)
	for _, c := range []struct {
		name  string
		proxy string
	}{
		{"tls handshake cut", ""},
		{"proxy refuses CONNECT", proxy.URL},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := newUpstream(t)
			u.respond = func(w http.ResponseWriter, _ *http.Request, _ []byte) { okReply(w) }
			first := timeoutAccount(u, "acct-a", "sk-secret-a", nil)
			first["settings"] = map[string]any{"base_url": "https://" + l.Addr().String() + "/v1"}
			if c.proxy != "" {
				first["proxy_url"] = c.proxy
			}
			base, _ := startTimeoutCore(t, u, map[string]any{}, first, timeoutAccount(u, "acct-b", "sk-secret-b", nil))
			resp := post(t, context.Background(), base, clientKey, plainBody)
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Pluxy-Attempts") != "2" {
				t.Errorf("status %d, attempts %q, body %s; want 200 on attempt 2", resp.StatusCode, resp.Header.Get("X-Pluxy-Attempts"), body)
			}
			if got := usedKeys(u); !slices.Equal(got, []string{"sk-secret-b"}) {
				t.Errorf("upstream keys = %v, want only the second account's", got)
			}
		})
	}
}
