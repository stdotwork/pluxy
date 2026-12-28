package catalogue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

func TestExpiredPriceRetriesLeaveRoomForANewModel(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			io.WriteString(w, `{"openai":{"models":{"gpt-old":{"cost":{"input":1,"output":2}}}}}`)
			return
		}
		io.WriteString(w, `{"openai":{"models":{"gpt-new":{"cost":{"input":3,"output":4}}}}}`)
	}))
	defer srv.Close()
	cat := New(Options{StatePath: filepath.Join(t.TempDir(), "catalogue.json"), URL: srv.URL})
	refresh := func() {
		t.Helper()
		if err := cat.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	then := time.Now().Add(-unpricedFor)
	cat.noteUnpriced(openaiDecl.Providers, "oldest", then.Add(-time.Hour))
	for i := range maxUnpriced - 1 {
		cat.noteUnpriced(openaiDecl.Providers, fmt.Sprintf("missing-%d", i), then)
	}
	cat.noteUnpriced(openaiDecl.Providers, "overflow", then.Add(2*time.Hour))
	if cat.Stale(time.Now().Add(time.Hour)) {
		t.Fatal("a full retry list displaced a model still waiting for its price")
	}
	cat.PriceFor(openaiDecl, nil, "missing-0")
	if cat.Stale(time.Now().Add(time.Hour)) {
		t.Fatal("looking up an old miss restarted hourly retries")
	}
	cat.PriceFor(openaiDecl, nil, "gpt-new")
	if cat.Stale(time.Now()) || len(cat.unpriced) > maxUnpriced {
		t.Fatalf("new miss exceeded refresh limits: stale now = %v, waiting = %d", cat.Stale(time.Now()), len(cat.unpriced))
	}
	if cat.Stale(time.Now().Add(time.Hour)) {
		refresh()
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("requests = %d, want initial refresh and one hourly retry for the new model", got)
	}
	if p, ok := cat.PriceFor(openaiDecl, nil, "gpt-new"); !ok || p.Input != 3 {
		t.Errorf("new price = %+v, found = %v", p, ok)
	}
	cat.PriceFor(openaiDecl, nil, "missing-0")
	if cat.Stale(time.Now().Add(time.Hour)) {
		t.Error("an old miss restarted hourly retries after the new model got its price")
	}
}

func TestRefreshDropsThePreviousETagWhenTheNewBodyHasNone(t *testing.T) {
	var untagged atomic.Bool
	var ifNoneMatch atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tag := r.Header.Get("If-None-Match")
		ifNoneMatch.Store(tag)
		if untagged.Load() {
			io.WriteString(w, `{"openai":{"models":{"gpt-numbered":{"limit":{"context":2000,"output":10}}}}}`)
			return
		}
		if tag == `"A"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"A"`)
		io.WriteString(w, `{"openai":{"models":{"gpt-numbered":{"limit":{"context":1000,"output":10}}}}}`)
	}))
	defer srv.Close()
	opts := Options{StatePath: filepath.Join(t.TempDir(), "catalogue.json"), URL: srv.URL}
	cat := New(opts)
	refresh := func(c *Catalogue, wantTag string, wantContext int) {
		t.Helper()
		if err := c.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := ifNoneMatch.Load(); got != wantTag {
			t.Errorf("If-None-Match = %q, want %q", got, wantTag)
		}
		if got := contextOfNumbered(t, c); got != wantContext {
			t.Errorf("context length = %d, want %d", got, wantContext)
		}
	}
	refresh(cat, "", 1000)
	refresh(cat, `"A"`, 1000)
	untagged.Store(true)
	refresh(cat, `"A"`, 2000)
	restarted := New(opts)
	if got := contextOfNumbered(t, restarted); got != 2000 {
		t.Fatalf("saved context length = %d, want 2000", got)
	}
	untagged.Store(false)
	refresh(cat, "", 1000)
	refresh(restarted, "", 1000)
}
