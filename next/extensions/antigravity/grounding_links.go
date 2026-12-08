package main

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	groundingRedirectPathPrefix = "/grounding-api-redirect/"
	maxGroundingRedirectLookups = 16
	maxGroundingRedirectWorkers = 4
	maxGroundingTargetLen       = 2048
	maxGroundingRedirectHeaders = 64 << 10
)

var (
	groundingRedirectScheme  = "https"
	groundingRedirectHost    = "vertexaisearch.cloud.google.com"
	groundingRedirectTimeout = 5 * time.Second
)

type groundingLinkRewriter struct {
	ctx      context.Context
	out      interface{ Send(llm.Event) error }
	proxyURL string
	client   *http.Client
	clientOk bool
	resolved map[string]string
	deadline time.Time
}

func newGroundingLinkRewriter(ctx context.Context, out interface{ Send(llm.Event) error }) *groundingLinkRewriter {
	info, _ := sdk.UpstreamInfo(ctx)
	return &groundingLinkRewriter{
		ctx:      ctx,
		out:      out,
		proxyURL: info.ProxyURL,
	}
}

func (r *groundingLinkRewriter) Send(ev llm.Event) error {
	if len(ev.Citations) == 0 && len(ev.Sources) == 0 {
		return r.out.Send(ev)
	}
	var pending []string
	seen := map[string]struct{}{}
	collect := func(raw string) {
		if !isGroundingRedirectURL(raw) {
			return
		}
		if _, done := r.resolved[raw]; done {
			return
		}
		if _, dup := seen[raw]; dup {
			return
		}
		if len(r.resolved)+len(pending) >= maxGroundingRedirectLookups {
			return
		}
		seen[raw] = struct{}{}
		pending = append(pending, raw)
	}
	for _, c := range ev.Citations {
		collect(c.URL)
	}
	for _, s := range ev.Sources {
		collect(s.URL)
	}
	if len(pending) > 0 {
		r.resolveBatch(pending)
	}
	if len(r.resolved) > 0 {
		if len(ev.Citations) > 0 {
			ev.Citations = slices.Clone(ev.Citations)
			for i := range ev.Citations {
				if target, ok := r.resolved[ev.Citations[i].URL]; ok {
					ev.Citations[i].URL = target
				}
			}
		}
		if len(ev.Sources) > 0 {
			ev.Sources = slices.Clone(ev.Sources)
			for i := range ev.Sources {
				if target, ok := r.resolved[ev.Sources[i].URL]; ok {
					ev.Sources[i].URL = target
				}
			}
		}
	}
	return r.out.Send(ev)
}

func (r *groundingLinkRewriter) resolveBatch(urls []string) {
	if r.resolved == nil {
		r.resolved = make(map[string]string, len(urls))
		r.deadline = time.Now().Add(lookupBudget(r.ctx))
	}
	c := r.httpClient()
	if c == nil || !time.Now().Before(r.deadline) {
		for _, u := range urls {
			r.resolved[u] = u
		}
		return
	}
	results := make([]string, len(urls))
	workers := min(len(urls), maxGroundingRedirectWorkers)
	jobs := make(chan int, len(urls))
	for i := range urls {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i] = resolveGroundingRedirect(r.ctx, c, urls[i], r.deadline)
			}
		}()
	}
	wg.Wait()
	for i, u := range urls {
		r.resolved[u] = results[i]
	}
}

func lookupBudget(ctx context.Context) time.Duration {
	budget := groundingRedirectTimeout
	if idle := sdk.IdleTimeout(ctx, 0); idle > 0 && idle/2 < budget {
		budget = idle / 2
	}
	return budget
}

func (r *groundingLinkRewriter) httpClient() *http.Client {
	if r.clientOk {
		return r.client
	}
	r.clientOk = true
	c, err := groundingLinkClient(r.proxyURL, groundingRedirectTimeout)
	if err != nil {
		return nil
	}
	r.client = c
	return r.client
}

func groundingLinkClient(proxy string, timeout time.Duration) (*http.Client, error) {
	var proxyFunc func(*http.Request) (*url.URL, error)
	if proxy != "" {
		u, err := protocol.ParseProxyURL(proxy)
		if err != nil {
			return nil, err
		}
		proxyFunc = http.ProxyURL(u)
	}
	return sdk.NewClient(
		sdk.NoRedirects(),
		sdk.TuneTransport(func(t *http.Transport) {
			t.DialContext = (&net.Dialer{Timeout: timeout}).DialContext
			t.TLSHandshakeTimeout = timeout
			t.DisableKeepAlives = true
			t.MaxResponseHeaderBytes = maxGroundingRedirectHeaders
			if proxyFunc != nil {
				t.Proxy = proxyFunc
			}
		}),
	), nil
}

func isGroundingRedirectURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.User == nil &&
		u.Scheme == groundingRedirectScheme &&
		u.Host == groundingRedirectHost &&
		strings.HasPrefix(u.Path, groundingRedirectPathPrefix)
}

func resolveGroundingRedirect(callCtx context.Context, c *http.Client, raw string, deadline time.Time) string {
	if callCtx.Err() != nil {
		return raw
	}
	reqCtx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	stop := context.AfterFunc(callCtx, cancel)
	defer stop()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodHead, raw, nil)
	if err != nil {
		return raw
	}
	resp, err := c.Do(req)
	if err != nil {
		return raw
	}
	resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode > 399 {
		return raw
	}
	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if loc == "" {
		return raw
	}
	target, err := url.Parse(loc)
	if err != nil || target.Host == "" || target.User != nil || target.Scheme != "https" || len(loc) > maxGroundingTargetLen {
		return raw
	}
	return target.String()
}
