package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAWebPageCannotLockItsReadersToolsOut(t *testing.T) {
	h, _, _, _ := uploadHandler(t, nil)
	list := func(query, key string) int {
		r := httptest.NewRequest(http.MethodGet, "http://home.example.test:8318/v1beta/models"+query, strings.NewReader(""))
		r.RemoteAddr = "192.0.2.7:4000"
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := range lockoutFailures {
		if got := list(fmt.Sprintf("?key=wrong-%d", i), ""); got == http.StatusOK {
			t.Fatal("a wrong key opened the client API")
		}
	}
	if got := list("?key=k", ""); got != http.StatusTooManyRequests {
		t.Errorf("a key in the address after %d wrong ones: status %d, want it blocked", lockoutFailures, got)
	}
	if got := list("", "k"); got != http.StatusOK {
		t.Errorf("a tool that sends the right key in a header: status %d after a page opened addresses with wrong keys", got)
	}
	for i := range lockoutFailures {
		list("", fmt.Sprintf("wrong-%d", i))
	}
	if got := list("", "k"); got != http.StatusTooManyRequests {
		t.Errorf("wrong keys in a header no longer count: status %d", got)
	}
}
