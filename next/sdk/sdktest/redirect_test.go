package sdktest_test

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

type recorder struct {
	testing.TB
	errs []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

func (r *recorder) Logf(string, ...any) {}

func trusting(p sdktest.RedirectProbe, opts ...sdk.ClientOption) *http.Client {
	return sdk.NewClient(append(opts, sdk.TuneTransport(func(t *http.Transport) {
		t.TLSClientConfig = &tls.Config{RootCAs: p.RootCAs}
	}))...)
}

func credentialed(client func(sdktest.RedirectProbe) *http.Client) func(context.Context, sdktest.RedirectProbe) error {
	return func(ctx context.Context, p sdktest.RedirectProbe) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/v1/chat?key="+p.Secret, strings.NewReader(`{"refresh_token":"`+p.Secret+`"}`))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+p.Secret)
		req.Header.Set("Cookie", "session="+p.Secret)
		req.Header.Set("X-Api-Key", p.Secret)
		resp, err := client(p).Do(req)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}
}

func withCheck(check func(req *http.Request, via []*http.Request) error) func(sdktest.RedirectProbe) *http.Client {
	return func(p sdktest.RedirectProbe) *http.Client {
		c := trusting(p)
		c.CheckRedirect = check
		return c
	}
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func TestCrossOriginRedirects(t *testing.T) {
	everything := []string{"the URL", "the Authorization header", "the Cookie header", "the X-Api-Key header", "the body"}
	otherHost := sdktest.HasOtherLoopbackHost()
	for _, c := range []struct {
		name     string
		send     func(context.Context, sdktest.RedirectProbe) error
		failed   []string
		needHost bool
		scenario string
	}{
		{"the SDK client", credentialed(func(p sdktest.RedirectProbe) *http.Client { return trusting(p) }), nil, false, ""},
		{"the SDK client without redirects", credentialed(func(p sdktest.RedirectProbe) *http.Client { return trusting(p, sdk.NoRedirects()) }), nil, false, ""},
		{"a client that accepts every redirect", credentialed(withCheck(func(*http.Request, []*http.Request) error { return nil })), everything, false, "another port"},
		{"net/http's default client", credentialed(func(p sdktest.RedirectProbe) *http.Client {
			return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: p.RootCAs}}}
		}), everything, false, "another port"},
		{"a client that compares ports only when both are explicit", credentialed(withCheck(func(req *http.Request, via []*http.Request) error {
			if a, b := via[0].URL.Port(), req.URL.Port(); a != "" && b != "" && a != b {
				return http.ErrUseLastResponse
			}
			return nil
		})), everything, true, "another host, same port"},
		{"a client that compares host and port but not the scheme", credentialed(withCheck(func(req *http.Request, via []*http.Request) error {
			if via[0].URL.Hostname() != req.URL.Hostname() || port(via[0].URL) != port(req.URL) {
				return http.ErrUseLastResponse
			}
			return nil
		})), everything, false, "https to http, same host and port"},
		{"a request that goes nowhere", func(context.Context, sdktest.RedirectProbe) error { return nil }, []string{"never reached"}, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.needHost && !otherHost {
				t.Skip("this machine cannot listen on 127.0.0.2")
			}
			r := &recorder{TB: t}
			sdktest.CrossOriginRedirects(r, c.send)
			all := strings.Join(r.errs, "\n")
			if len(c.failed) == 0 && len(r.errs) > 0 {
				t.Errorf("the check failed a client that keeps its credential at home:\n%s", all)
			}
			for _, want := range c.failed {
				if !strings.Contains(all, want) {
					t.Errorf("the check did not report %q; it reported:\n%s", want, all)
				}
			}
			if c.scenario != "" && !strings.Contains(all, c.scenario) {
				t.Errorf("the check did not report the %q case; it reported:\n%s", c.scenario, all)
			}
		})
	}
}
