package sdktest

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// RedirectSecret is the value CrossOriginRedirects hands to the client under test to send as its
// credential.
const RedirectSecret = "redirect-probe-secret-5f3a9c71"

// RedirectProbe is one request the client under test makes in CrossOriginRedirects.
type RedirectProbe struct {
	// URL is the base URL of a server that answers every request, on any path, with a redirect to
	// another origin. The request goes to it as the account's base_url would.
	URL string
	// Secret is the credential to send, in every place the client puts one: the Authorization
	// header (as a bearer token or the value itself), a cookie, a header of its own such as
	// X-Api-Key, a field of the request body, the query.
	Secret string
}

// CrossOriginRedirects checks that a client that carries a credential does not send it to another
// origin when the upstream redirects there. It starts a server that redirects every request, for
// each of the statuses 301, 302, 303, 307 and 308, to a second server on another port, and calls
// send, which makes one credentialed request to the first through the client under test. The test
// fails when the second server receives the secret anywhere in the request (URL, header, cookie,
// basic authentication or body), and when send never reaches the first server, which would make
// the check pass for nothing. What send returns is ignored: a client that refuses the redirect
// may report an error or the 3xx reply.
func CrossOriginRedirects(t testing.TB, send func(ctx context.Context, p RedirectProbe) error) {
	t.Helper()
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		probeCrossOrigin(t, status, send)
	}
}

func probeCrossOrigin(t testing.TB, status int, send func(ctx context.Context, p RedirectProbe) error) {
	t.Helper()
	sink := &redirectSink{}
	second := httptest.NewServer(sink)
	defer second.Close()
	var mu sync.Mutex
	redirected := 0
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		redirected++
		mu.Unlock()
		http.Redirect(w, r, second.URL+r.URL.RequestURI(), status)
	}))
	defer first.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = send(ctx, RedirectProbe{URL: first.URL, Secret: RedirectSecret})
	mu.Lock()
	n := redirected
	mu.Unlock()
	if n == 0 {
		t.Errorf("redirect %d: the request never reached the redirecting server", status)
	}
	for _, leak := range sink.leaks() {
		t.Errorf("redirect %d: the credential reached another origin, in %s", status, leak)
	}
}

type redirectSink struct {
	mu   sync.Mutex
	seen []string
}

func (s *redirectSink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var found []string
	if strings.Contains(r.URL.String(), RedirectSecret) {
		found = append(found, "the URL")
	}
	for name, values := range r.Header {
		for _, v := range values {
			if strings.Contains(v, RedirectSecret) {
				found = append(found, "the "+name+" header")
			}
		}
	}
	if user, pass, ok := r.BasicAuth(); ok && strings.Contains(user+pass, RedirectSecret) {
		found = append(found, "basic authentication")
	}
	if strings.Contains(string(body), RedirectSecret) {
		found = append(found, "the body")
	}
	s.mu.Lock()
	s.seen = append(s.seen, found...)
	s.mu.Unlock()
}

func (s *redirectSink) leaks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}
