package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

const pollDeviceCode = "dc+Secret/Device=Code0123456789"

type pollReply struct {
	status int
	header map[string]string
	body   string
}

var (
	pending  = pollReply{status: 400, body: `{"error":"authorization_pending"}`}
	approved = pollReply{status: 200, body: `{"access_token":"tok"}`}
)

func pollServer(t *testing.T, replies ...pollReply) (string, *atomic.Int32) {
	t.Helper()
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(polls.Add(1))
		rep := replies[min(n, len(replies))-1]
		for k, v := range rep.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(rep.status)
		_, _ = w.Write([]byte(rep.body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &polls
}

type waitLog struct {
	mu   sync.Mutex
	got  []time.Duration
	last context.Context
}

func (w *waitLog) wait(ctx context.Context, d time.Duration) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.got = append(w.got, d)
	w.last = ctx
	return ctx.Err() == nil
}

func (w *waitLog) durations() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]time.Duration(nil), w.got...)
}

func devicePoll(base string, w *waitLog, mods ...func(*DevicePoll)) DevicePoll {
	p := DevicePoll{
		Request: func(ctx context.Context) (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/token", strings.NewReader(url.Values{"device_code": {pollDeviceCode}}.Encode()))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return req, nil
		},
		Grant: func(_ context.Context, body []byte) (*protocol.Grant, error) {
			return &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: string(body)}}, nil
		},
		Interval: time.Second,
		Secrets:  []string{pollDeviceCode},
		Service:  "Acme's login",
		Wait:     w.wait,
	}
	for _, m := range mods {
		m(&p)
	}
	return p
}

func wantDuration(t *testing.T, got []time.Duration, want ...time.Duration) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("waits %v, want %v", got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("waits %v, want %v", got, want)
			return
		}
	}
}

func TestPollDeviceApproval(t *testing.T) {
	base, polls := pollServer(t, pending, pending, approved)
	var w waitLog
	g, err := PollDevice(context.Background(), devicePoll(base, &w))
	if err != nil {
		t.Fatal(err)
	}
	if g.Credential.AccessToken != `{"access_token":"tok"}` {
		t.Errorf("Grant got body %q", g.Credential.AccessToken)
	}
	if polls.Load() != 3 {
		t.Errorf("%d polls, want 3", polls.Load())
	}
	wantDuration(t, w.durations(), time.Second, time.Second, time.Second)
}

func TestPollDeviceInterval(t *testing.T) {
	for _, c := range []struct {
		name string
		mod  func(*DevicePoll)
		want []time.Duration
	}{
		{"the provider's", func(p *DevicePoll) { p.Interval = 7 * time.Second }, []time.Duration{7 * time.Second, 7 * time.Second}},
		{"none given", func(p *DevicePoll) { p.Interval = 0 }, []time.Duration{DefaultPollInterval, DefaultPollInterval}},
		{"negative", func(p *DevicePoll) { p.Interval = -3 * time.Second }, []time.Duration{DefaultPollInterval, DefaultPollInterval}},
		{"too long", func(p *DevicePoll) { p.Interval = 48 * time.Hour }, []time.Duration{MaxPollInterval, MaxPollInterval}},
		{"a floor", func(p *DevicePoll) { p.Interval = time.Second; p.MinInterval = 5 * time.Second }, []time.Duration{5 * time.Second, 5 * time.Second}},
		{"the first poll at once", func(p *DevicePoll) { p.PollNow = true }, []time.Duration{time.Second}},
	} {
		t.Run(c.name, func(t *testing.T) {
			base, _ := pollServer(t, pending, approved)
			var w waitLog
			if _, err := PollDevice(context.Background(), devicePoll(base, &w, c.mod)); err != nil {
				t.Fatal(err)
			}
			wantDuration(t, w.durations(), c.want...)
		})
	}
}

func TestPollDeviceSlowDown(t *testing.T) {
	slow := pollReply{status: 400, body: `{"error":"slow_down"}`}
	base, _ := pollServer(t, slow, pending, slow, approved)
	var w waitLog
	if _, err := PollDevice(context.Background(), devicePoll(base, &w)); err != nil {
		t.Fatal(err)
	}
	wantDuration(t, w.durations(), time.Second, 6*time.Second, 6*time.Second, 11*time.Second)

	base, _ = pollServer(t, slow, slow, approved)
	w = waitLog{}
	if _, err := PollDevice(context.Background(), devicePoll(base, &w, func(p *DevicePoll) { p.Interval = 4*time.Minute + 58*time.Second })); err != nil {
		t.Fatal(err)
	}
	wantDuration(t, w.durations(), 4*time.Minute+58*time.Second, MaxPollInterval, MaxPollInterval)
}

func TestPollDevicePollsAgainOnTransientReplies(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply pollReply
	}{
		{"429 with text", pollReply{status: 429, body: "slow down\n"}},
		{"429 with an error object", pollReply{status: 429, body: `{"code":"Too many requests","error":"Rate limit reached"}`}},
		{"429 saying denied by quota", pollReply{status: 429, body: `{"error":"rate_limited","error_description":"too many polls"}`}},
		{"500", pollReply{status: 500, body: `{"error":"server_error"}`}},
		{"503 with text", pollReply{status: 503, body: "upstream connect error"}},
		{"503 saying pending", pollReply{status: 503, body: `{"error":"authorization_pending"}`}},
		{"502 without a body", pollReply{status: 502}},
		{"200 saying pending", pollReply{status: 200, body: `{"error":"authorization_pending"}`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			base, polls := pollServer(t, c.reply, approved)
			var w waitLog
			if _, err := PollDevice(context.Background(), devicePoll(base, &w)); err != nil {
				t.Fatal(err)
			}
			if polls.Load() != 2 {
				t.Errorf("%d polls, want 2", polls.Load())
			}
		})
	}
}

func TestPollDeviceHonoursRetryAfter(t *testing.T) {
	for _, c := range []struct {
		name   string
		header string
		want   time.Duration
	}{
		{"longer than the interval", "30", 30 * time.Second},
		{"shorter than the interval", "0.2", time.Second},
		{"too long", "86400", MaxPollInterval},
		{"not a number", "soon", time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			base, _ := pollServer(t, pollReply{status: 429, header: map[string]string{"Retry-After": c.header}, body: "slow down"}, approved)
			var w waitLog
			if _, err := PollDevice(context.Background(), devicePoll(base, &w)); err != nil {
				t.Fatal(err)
			}
			wantDuration(t, w.durations(), time.Second, c.want)
		})
	}
}

func TestPollDeviceEndsOnAnErrorObject(t *testing.T) {
	leak := `{"error":"server_error","error_description":"bad code ` + pollDeviceCode + ` or ` + url.QueryEscape(pollDeviceCode) + `"}`
	for _, c := range []struct {
		name  string
		reply pollReply
		code  string
		scope string
		text  string
	}{
		{"invalid_grant", pollReply{status: 400, body: `{"error":"invalid_grant","error_description":"the code was used"}`}, llm.CodeAuth, llm.ScopeCredential, "Acme's login answered 400 (invalid_grant): the code was used; log in again"},
		{"a refused client", pollReply{status: 400, body: `{"error":"invalid_client"}`}, llm.CodeAuth, llm.ScopeCredential, "(invalid_client)"},
		{"a refused grant named in the description", pollReply{status: 400, body: `{"error":"invalid_request","error_description":"the refresh_token_expired for this grant"}`}, llm.CodeAuth, llm.ScopeCredential, "; log in again"},
		{"unauthorized", pollReply{status: 401, body: `{"error":"nope"}`}, llm.CodeAuth, llm.ScopeCredential, "answered 401 (nope)"},
		{"forbidden", pollReply{status: 403, body: ``}, llm.CodePermission, llm.ScopeCredential, "answered 403"},
		{"another error object", pollReply{status: 400, body: `{"error":"server_error","error_description":"broken"}`}, llm.CodeInvalidRequest, llm.ScopeRequest, "(server_error): broken"},
		{"no error code", pollReply{status: 400, body: `<html>bad</html>`}, llm.CodeInvalidRequest, llm.ScopeRequest, "answered 400"},
		{"an error on a 200", pollReply{status: 200, body: `{"error":"invalid_grant"}`}, llm.CodeAuth, llm.ScopeCredential, "(invalid_grant)"},
		{"a redirect", pollReply{status: 302, header: map[string]string{"Location": "http://elsewhere.invalid/"}}, llm.CodeUpstream, llm.ScopeEndpoint, "answered 302"},
		{"the device code in the description", pollReply{status: 400, body: leak}, llm.CodeInvalidRequest, llm.ScopeRequest, "(server_error)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			base, polls := pollServer(t, c.reply, approved)
			var w waitLog
			_, err := PollDevice(context.Background(), devicePoll(base, &w))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != c.code || e.Scope != c.scope || e.Retryable || !strings.Contains(e.Message, c.text) {
				t.Fatalf("err = %+v, want code %s scope %s with %q, not retryable", err, c.code, c.scope, c.text)
			}
			if polls.Load() != 1 {
				t.Errorf("%d polls, want the poll to end at the first", polls.Load())
			}
			for _, leak := range []string{pollDeviceCode, "Secret/Device", "Secret%2FDevice", "Code0123456789"} {
				if strings.Contains(e.Message, leak) {
					t.Errorf("the message holds %q: %s", leak, e.Message)
				}
			}
		})
	}
}

func TestPollDeviceFailureDetails(t *testing.T) {
	base, _ := pollServer(t, pollReply{status: 400, body: `{"error":"server_error","error_description":"broken"}`})
	var w waitLog
	_, err := PollDevice(context.Background(), devicePoll(base, &w, func(p *DevicePoll) { p.Service = "" }))
	var e *llm.Error
	if !errors.As(err, &e) || e.ProviderCode != "server_error" || e.Status != 400 {
		t.Fatalf("err = %+v, want provider code server_error and status 400", err)
	}
	if want := "the provider's login answered 400 (server_error): broken"; e.Message != want {
		t.Errorf("message %q, want %q", e.Message, want)
	}
}

func TestPollDeviceRefusals(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply pollReply
		msg   string
	}{
		{"denied", pollReply{status: 400, body: `{"error":"access_denied"}`}, "the sign-in was denied"},
		{"expired", pollReply{status: 400, body: `{"error":"expired_token"}`}, "the code expired before it was approved; start the login again"},
		{"denied on a 200", pollReply{status: 200, body: `{"error":"access_denied"}`}, "the sign-in was denied"},
	} {
		t.Run(c.name, func(t *testing.T) {
			base, polls := pollServer(t, c.reply, approved)
			var w waitLog
			_, err := PollDevice(context.Background(), devicePoll(base, &w))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Message != c.msg || e.Retryable {
				t.Errorf("err = %+v, want code auth: %s", err, c.msg)
			}
			if polls.Load() != 1 {
				t.Errorf("%d polls, want 1", polls.Load())
			}
		})
	}
}

func TestPollDevicePendingStatuses(t *testing.T) {
	base, polls := pollServer(t, pollReply{status: 403}, pollReply{status: 404, body: "not yet"}, approved)
	var w waitLog
	g, err := PollDevice(context.Background(), devicePoll(base, &w, func(p *DevicePoll) { p.PendingStatuses = []int{403, 404} }))
	if err != nil || g == nil || polls.Load() != 3 {
		t.Errorf("grant %v, err %v, %d polls, want a grant after 3", g, err, polls.Load())
	}
	base, polls = pollServer(t, pollReply{status: 403}, approved)
	_, err = PollDevice(context.Background(), devicePoll(base, &w))
	sdktest.WantError(t, err, llm.CodePermission, false)
	if polls.Load() != 1 {
		t.Errorf("without PendingStatuses a 403 should end the poll, got %d polls", polls.Load())
	}
}

func TestPollDeviceTransportFailures(t *testing.T) {
	t.Run("not sent: poll again until the code ends", func(t *testing.T) {
		var attempts atomic.Int32
		p := devicePoll(sdktest.ClosedURL(t), nil, func(p *DevicePoll) {
			p.Wait = sleepContext
			p.Interval = 5 * time.Millisecond
			p.ExpiresIn = 150 * time.Millisecond
			inner := p.Request
			p.Request = func(ctx context.Context) (*http.Request, error) { attempts.Add(1); return inner(ctx) }
		})
		_, err := PollDevice(context.Background(), p)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeAuth || !strings.Contains(e.Message, "expired") {
			t.Errorf("err = %v, want the expired code", err)
		}
		if attempts.Load() < 3 {
			t.Errorf("%d attempts, want the poll to repeat", attempts.Load())
		}
	})
	t.Run("sent: end, not retryable", func(t *testing.T) {
		base := sdktest.LoginServer(t, sdktest.HangUp)
		var w waitLog
		_, err := PollDevice(context.Background(), devicePoll(base, &w))
		sdktest.WantError(t, err, llm.CodeUnavailable, false)
		var e *llm.Error
		if errors.As(err, &e) && !strings.HasPrefix(e.Message, "could not reach Acme's login: ") {
			t.Errorf("message %q", e.Message)
		}
	})
}

func TestPollDeviceLifetime(t *testing.T) {
	limit := func(t *testing.T, mod func(*DevicePoll)) time.Duration {
		t.Helper()
		base, _ := pollServer(t, pending, approved)
		var w waitLog
		before := time.Now()
		if _, err := PollDevice(context.Background(), devicePoll(base, &w, mod)); err != nil {
			t.Fatal(err)
		}
		deadline, ok := w.last.Deadline()
		if !ok {
			t.Fatal("the poll has no deadline")
		}
		return deadline.Sub(before).Round(time.Minute)
	}
	for _, c := range []struct {
		name string
		mod  func(*DevicePoll)
		want time.Duration
	}{
		{"no lifetime given", func(*DevicePoll) {}, DefaultDeviceWait},
		{"a shorter lifetime", func(p *DevicePoll) { p.ExpiresIn = 10 * time.Minute }, 10 * time.Minute},
		{"a longer lifetime", func(p *DevicePoll) { p.ExpiresIn = time.Hour }, DefaultDeviceWait},
		{"a longer maximum", func(p *DevicePoll) { p.MaxWait = 30 * time.Minute }, 30 * time.Minute},
		{"a longer maximum and a lifetime beyond it", func(p *DevicePoll) { p.MaxWait = 30 * time.Minute; p.ExpiresIn = 24 * time.Hour }, 30 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := limit(t, c.mod); got != c.want {
				t.Errorf("polls for %s, want %s", got, c.want)
			}
		})
	}
	t.Run("the end is an expired code", func(t *testing.T) {
		base, _ := pollServer(t, pending)
		p := devicePoll(base, nil, func(p *DevicePoll) {
			p.Wait = sleepContext
			p.Interval = 10 * time.Millisecond
			p.ExpiresIn = 100 * time.Millisecond
		})
		start := time.Now()
		_, err := PollDevice(context.Background(), p)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeAuth || e.Message != "the code expired before it was approved; start the login again" {
			t.Errorf("err = %v", err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("took %s", d)
		}
	})
}

func TestPollDeviceCancellation(t *testing.T) {
	base, _ := pollServer(t, pending)
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var w waitLog
		p := devicePoll(base, &w, func(p *DevicePoll) {
			p.Wait = func(ctx context.Context, d time.Duration) bool { cancel(); return false }
		})
		if _, err := PollDevice(ctx, p); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	})
	t.Run("the caller's own deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		p := devicePoll(base, nil, func(p *DevicePoll) { p.Wait = sleepContext; p.Interval = 10 * time.Millisecond })
		if _, err := PollDevice(ctx, p); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the caller's deadline, not an expired code", err)
		}
	})
	t.Run("while a poll is in flight", func(t *testing.T) {
		hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}))
		defer hang.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		p := devicePoll(hang.URL, nil, func(p *DevicePoll) { p.Wait = sleepContext; p.Interval = time.Millisecond })
		if _, err := PollDevice(ctx, p); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the caller's deadline", err)
		}
	})
}

func TestPollDeviceGrantErrors(t *testing.T) {
	base, _ := pollServer(t, approved)
	var w waitLog
	t.Run("an *llm.Error is cleaned and keeps its retry", func(t *testing.T) {
		p := devicePoll(base, &w, func(p *DevicePoll) {
			p.Grant = func(context.Context, []byte) (*protocol.Grant, error) {
				return nil, &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Scope: llm.ScopeEndpoint,
					Message: "mint refused " + pollDeviceCode + " and " + url.QueryEscape(pollDeviceCode), ProviderCode: strings.Repeat("c", 80)}
			}
		})
		_, err := PollDevice(context.Background(), p)
		var e *llm.Error
		if !errors.As(err, &e) || !e.Retryable || e.Code != llm.CodeUnavailable || e.ProviderCode != "" {
			t.Fatalf("err = %+v", err)
		}
		for _, leak := range []string{"Secret/Device", "Secret%2FDevice", "Code0123456789"} {
			if strings.Contains(e.Message, leak) {
				t.Errorf("the message holds %q: %s", leak, e.Message)
			}
		}
	})
	t.Run("another error comes back as it is", func(t *testing.T) {
		boom := errors.New("boom")
		p := devicePoll(base, &w, func(p *DevicePoll) {
			p.Grant = func(context.Context, []byte) (*protocol.Grant, error) { return nil, boom }
		})
		if _, err := PollDevice(context.Background(), p); !errors.Is(err, boom) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestPollDeviceRequestErrors(t *testing.T) {
	var w waitLog
	p := devicePoll("", &w, func(p *DevicePoll) {
		p.Request = func(context.Context) (*http.Request, error) {
			return nil, errors.New("parse \"://\": missing protocol scheme")
		}
	})
	_, err := PollDevice(context.Background(), p)
	sdktest.WantError(t, err, llm.CodeInvalidRequest, false)
}

func TestPollDeviceFailureOverride(t *testing.T) {
	base, _ := pollServer(t, pollReply{status: 400, body: `{"error":"mystery"}`})
	var w waitLog
	p := devicePoll(base, &w, func(p *DevicePoll) {
		p.Failure = func(status int, _ http.Header, body []byte) *llm.Error {
			return &llm.Error{Code: llm.CodeUnsupported, Retryable: true, Message: "ours " + string(body) + " " + pollDeviceCode, Scope: llm.ScopeRequest}
		}
	})
	_, err := PollDevice(context.Background(), p)
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Retryable || !strings.Contains(e.Message, "ours") || strings.Contains(e.Message, "Code0123456789") {
		t.Errorf("err = %+v, want the override's error, cleaned and not retryable", err)
	}
}

func TestPollDeviceRegistersSecretsWithRedact(t *testing.T) {
	ctx := withRedaction(context.Background(), newRedaction(nil))
	base, _ := pollServer(t, approved)
	var w waitLog
	if _, err := PollDevice(ctx, devicePoll(base, &w)); err != nil {
		t.Fatal(err)
	}
	ev := errorEvent(ctx, errors.New("later failure with "+pollDeviceCode))
	if strings.Contains(ev.Error.Message, "Code0123456789") {
		t.Errorf("a later error of the call holds the device code: %q", ev.Error.Message)
	}
}

func TestPollDeviceDoesNotFollowRedirects(t *testing.T) {
	sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
		var w waitLog
		poll := devicePoll(p.URL, &w, func(d *DevicePoll) {
			d.Client = trustingClient(p)
			d.Request = func(ctx context.Context) (*http.Request, error) {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/token?device_code="+p.Secret, strings.NewReader(url.Values{"device_code": {p.Secret}}.Encode()))
				if err != nil {
					return nil, err
				}
				req.Header.Set("X-Api-Key", p.Secret)
				req.Header.Set("Authorization", "Bearer "+p.Secret)
				return req, nil
			}
		})
		_, err := PollDevice(ctx, poll)
		return err
	})
}

func TestPollDeviceClient(t *testing.T) {
	base, _ := pollServer(t, approved)
	var used atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		used.Add(1)
		return http.DefaultTransport.RoundTrip(r)
	})}
	var w waitLog
	if _, err := PollDevice(context.Background(), devicePoll(base, &w, func(p *DevicePoll) { p.Client = client })); err != nil || used.Load() != 1 {
		t.Errorf("err %v, the caller's client sent %d requests, want 1", err, used.Load())
	}
}

func TestPollDeviceCleansPlainGrantErrors(t *testing.T) {
	const token = "at+Secret/Token=0123456789abcdef"
	const refreshToken = "rt-Refresh.Token_9876543210zyxwvu"
	reply := pollReply{status: 200, body: `{"access_token":"` + token + `","refresh_token":"` + refreshToken + `","token_type":"bearer"}`}
	var w waitLog
	leaky := func(context.Context, []byte) (*protocol.Grant, error) {
		return nil, errors.New("exchange failed for " + pollDeviceCode + " with " + token + " and " + url.QueryEscape(token) + " then " + refreshToken)
	}
	base, _ := pollServer(t, reply)
	_, err := PollDevice(context.Background(), devicePoll(base, &w, func(p *DevicePoll) { p.Grant = leaky }))
	if err == nil {
		t.Fatal("no error")
	}
	for _, leak := range []string{"Secret/Device", "Code0123456789", "Secret/Token", "Secret%2FToken", "0123456789abcdef", "Refresh.Token", "9876543210zyxwvu"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("the error holds %q: %s", leak, err)
		}
	}
	t.Run("a wrapped error keeps its identity when it holds no secret", func(t *testing.T) {
		base, _ := pollServer(t, reply)
		grant := func(context.Context, []byte) (*protocol.Grant, error) {
			return nil, fmt.Errorf("stopped: %w", context.Canceled)
		}
		_, err := PollDevice(context.Background(), devicePoll(base, &w, func(p *DevicePoll) { p.Grant = grant }))
		if !errors.Is(err, context.Canceled) || err.Error() != "stopped: context canceled" {
			t.Errorf("err = %v, want the same error", err)
		}
	})
	t.Run("a wrapped error that holds a secret still matches errors.Is", func(t *testing.T) {
		base, _ := pollServer(t, reply)
		grant := func(context.Context, []byte) (*protocol.Grant, error) {
			return nil, fmt.Errorf("%s: %w", token, context.Canceled)
		}
		_, err := PollDevice(context.Background(), devicePoll(base, &w, func(p *DevicePoll) { p.Grant = grant }))
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want errors.Is to find the cause", err)
		}
		for _, text := range chainTexts(err) {
			if strings.Contains(text, "0123456789abcdef") {
				t.Errorf("the error or one it wraps holds the token: %s", text)
			}
		}
	})
	t.Run("the tokens are registered with Redact", func(t *testing.T) {
		ctx := withRedaction(context.Background(), newRedaction(nil))
		base, _ := pollServer(t, reply)
		if _, err := PollDevice(ctx, devicePoll(base, &w)); err != nil {
			t.Fatal(err)
		}
		ev := errorEvent(ctx, errors.New("later failure with "+token+" and "+refreshToken))
		if strings.Contains(ev.Error.Message, "0123456789abcdef") || strings.Contains(ev.Error.Message, "9876543210zyxwvu") {
			t.Errorf("a later error of the call holds a token: %q", ev.Error.Message)
		}
	})
}

func TestPollDeviceEndsOnATerminalErrorWhateverTheStatus(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply pollReply
		code  string
	}{
		{"500 invalid_grant", pollReply{status: 500, body: `{"error":"invalid_grant","error_description":"the code was used"}`}, "invalid_grant"},
		{"429 invalid_grant", pollReply{status: 429, body: `{"error":"invalid_grant","error_description":"the code was used"}`}, "invalid_grant"},
		{"503 invalid_client", pollReply{status: 503, body: `{"error":"invalid_client"}`}, "invalid_client"},
		{"502 token_revoked", pollReply{status: 502, body: `{"error":"token_revoked"}`}, "token_revoked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			base, polls := pollServer(t, c.reply, approved)
			var w waitLog
			_, err := PollDevice(context.Background(), devicePoll(base, &w))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.ProviderCode != c.code || e.Retryable {
				t.Fatalf("err = %+v, want a terminal auth error with code %s", err, c.code)
			}
			if polls.Load() != 1 {
				t.Errorf("%d polls, want the poll to end at the first", polls.Load())
			}
		})
	}
	t.Run("a 500 that says only server_error polls again", func(t *testing.T) {
		base, polls := pollServer(t, pollReply{status: 500, body: `{"error":"server_error"}`}, approved)
		var w waitLog
		if _, err := PollDevice(context.Background(), devicePoll(base, &w)); err != nil || polls.Load() != 2 {
			t.Errorf("err %v after %d polls, want a grant after 2", err, polls.Load())
		}
	})
}

func TestPollDeviceSendsThePollWithTheCallsContext(t *testing.T) {
	srv := hangingServer(t)
	var w waitLog
	p := devicePoll(srv.URL, &w, func(p *DevicePoll) {
		p.Wait = sleepContext
		p.Interval = time.Millisecond
		p.Request = func(context.Context) (*http.Request, error) {
			return http.NewRequest(http.MethodPost, srv.URL+"/token", strings.NewReader("device_code=x"))
		}
	})
	t.Run("the caller's deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := PollDevice(ctx, p)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the caller's deadline", err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("the login took %s, want it cut when the call ended", d)
		}
	})
	t.Run("the code's lifetime", func(t *testing.T) {
		p := p
		p.ExpiresIn = 100 * time.Millisecond
		start := time.Now()
		_, err := PollDevice(context.Background(), p)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeAuth || !strings.Contains(e.Message, "expired") {
			t.Errorf("err = %v, want the expired code", err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("the login took %s, want it cut when the code expired", d)
		}
	})
}

func TestPollDeviceRefusesAnOversizeReply(t *testing.T) {
	base, polls := pollServer(t, pollReply{status: 200, body: `{"access_token":"` + strings.Repeat("a", maxPollReply) + `"}`})
	var w waitLog
	g, err := PollDevice(context.Background(), devicePoll(base, &w))
	var e *llm.Error
	if g != nil || !errors.As(err, &e) || !strings.Contains(e.Message, "larger than 1048576 bytes") || e.Retryable || polls.Load() != 1 {
		t.Errorf("grant %v, err %v after %d polls; want one poll ending with an error naming the size limit", g, err, polls.Load())
	}
}
