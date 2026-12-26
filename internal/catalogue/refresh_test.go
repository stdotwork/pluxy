package catalogue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type numberedSource struct {
	calls     atomic.Int32
	holdFirst chan struct{}
}

func (s *numberedSource) RoundTrip(req *http.Request) (*http.Response, error) {
	n := s.calls.Add(1)
	if n == 1 && s.holdFirst != nil {
		select {
		case <-s.holdFirst:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	body := fmt.Sprintf(`{"openai":{"models":{"gpt-numbered":{"limit":{"context":%d,"output":10}}}}}`, n*1000)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Etag": {fmt.Sprintf(`"etag-%d"`, n)}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func contextOfNumbered(t *testing.T, c *Catalogue) int {
	t.Helper()
	m, ok := c.LookupFor(openaiDecl, nil, "gpt-numbered")
	if !ok {
		t.Fatal("gpt-numbered missing")
	}
	return m.ContextLength
}

func TestRefreshesRunOneAtATimeAndTheLastOneWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &numberedSource{holdFirst: make(chan struct{})}
		statePath := filepath.Join(t.TempDir(), "state", "catalogue.json")
		opts := Options{StatePath: statePath, Client: &http.Client{Transport: src}}
		cat := New(opts)

		var wg sync.WaitGroup
		errs := make([]error, 2)
		wg.Go(func() { errs[0] = cat.Refresh(context.Background()) })
		synctest.Wait()
		if got := src.calls.Load(); got != 1 {
			t.Fatalf("source calls with the first refresh running = %d, want 1", got)
		}

		wg.Go(func() { errs[1] = cat.Refresh(context.Background()) })
		synctest.Wait()
		if got := src.calls.Load(); got != 1 {
			t.Errorf("source calls with the first refresh still running = %d, want 1: the second started too", got)
		}

		close(src.holdFirst)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("refresh %d: %v", i+1, err)
			}
		}
		if got := src.calls.Load(); got != 2 {
			t.Errorf("source calls = %d, want 2", got)
		}
		if got := contextOfNumbered(t, cat); got != 2000 {
			t.Errorf("context length in memory = %d, want 2000 from the later refresh", got)
		}
		if got := contextOfNumbered(t, New(opts)); got != 2000 {
			t.Errorf("context length in the saved file = %d, want 2000 from the later refresh", got)
		}
	})
}

func TestRefreshWaitingForARunningOneStopsWhenItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &numberedSource{holdFirst: make(chan struct{})}
		cat := New(Options{StatePath: filepath.Join(t.TempDir(), "catalogue.json"), Client: &http.Client{Transport: src}})

		var wg sync.WaitGroup
		var first error
		wg.Go(func() { first = cat.Refresh(context.Background()) })
		synctest.Wait()

		ctx, cancel := context.WithCancel(context.Background())
		var second error
		wg.Go(func() { second = cat.Refresh(ctx) })
		synctest.Wait()
		cancel()
		synctest.Wait()

		if !errors.Is(second, context.Canceled) {
			t.Errorf("waiting refresh error = %v, want context canceled", second)
		}
		if got := src.calls.Load(); got != 1 {
			t.Errorf("source calls = %d, want 1", got)
		}

		close(src.holdFirst)
		wg.Wait()
		if first != nil {
			t.Errorf("running refresh: %v", first)
		}
		if got := contextOfNumbered(t, cat); got != 1000 {
			t.Errorf("context length = %d, want 1000", got)
		}
	})
}

func TestAModelWithoutAPriceIsLookedUpAgainWithinTheHour(t *testing.T) {
	models := `"gpt-old":{"cost":{"input":1,"output":2}}`
	src := roundTrip(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: req,
			Body: io.NopCloser(strings.NewReader(`{"openai":{"models":{` + models + `}}}`))}, nil
	})
	cat := New(Options{StatePath: filepath.Join(t.TempDir(), "catalogue.json"), Client: &http.Client{Transport: src}})
	refresh := func() {
		t.Helper()
		if err := cat.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	inAnHour := func() bool { return cat.Stale(time.Now().Add(time.Hour)) }
	if cat.PriceFor(openaiDecl, nil, "gpt-old"); inAnHour() {
		t.Error("a priced model makes the catalogue stale before a day is over")
	}
	cat.PriceFor(openaiDecl, nil, "gpt-released-today")
	if cat.Stale(time.Now()) || !inAnHour() {
		t.Errorf("stale now %v, in an hour %v; want only in an hour", cat.Stale(time.Now()), inAnHour())
	}
	refresh()
	if !inAnHour() {
		t.Error("the model still has no price, but the catalogue waits a day")
	}
	models += `,"gpt-released-today":{"cost":{"input":3,"output":4}}`
	refresh()
	if inAnHour() {
		t.Error("the model has its price, but the catalogue is still looked up every hour")
	}
	if p, ok := cat.PriceFor(openaiDecl, nil, "gpt-released-today"); !ok || p.Input != 3 {
		t.Errorf("price = %+v, %v", p, ok)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
