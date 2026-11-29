package sdktest_test

import (
	"context"
	"fmt"
	"net/http"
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

func credentialed(client *http.Client) func(context.Context, sdktest.RedirectProbe) error {
	return func(ctx context.Context, p sdktest.RedirectProbe) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/v1/chat?key="+p.Secret, strings.NewReader(`{"refresh_token":"`+p.Secret+`"}`))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+p.Secret)
		req.Header.Set("Cookie", "session="+p.Secret)
		req.Header.Set("X-Api-Key", p.Secret)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}
}

func TestCrossOriginRedirects(t *testing.T) {
	acceptsEverything := sdk.NewClient()
	acceptsEverything.CheckRedirect = func(*http.Request, []*http.Request) error { return nil }
	for _, c := range []struct {
		name   string
		send   func(context.Context, sdktest.RedirectProbe) error
		failed []string
	}{
		{"the SDK client", credentialed(sdk.NewClient()), nil},
		{"the SDK client without redirects", credentialed(sdk.NewClient(sdk.NoRedirects())), nil},
		{"a client that accepts every redirect", credentialed(acceptsEverything), []string{
			"the URL", "the Authorization header", "the Cookie header", "the X-Api-Key header", "the body"}},
		{"net/http's default client", credentialed(&http.Client{}), []string{
			"the URL", "the Authorization header", "the Cookie header", "the X-Api-Key header", "the body"}},
		{"a request that goes nowhere", func(context.Context, sdktest.RedirectProbe) error { return nil }, []string{"never reached"}},
	} {
		t.Run(c.name, func(t *testing.T) {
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
		})
	}
}
