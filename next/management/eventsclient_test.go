package management

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const eventFrames = `id: 0
event: ready
data: {"id":0,"type":"ready","at":"2026-12-01T10:00:00Z"}

: keep-alive

id: 7
event: package.changed
data: {"id":7,"type":"package.changed","at":"2026-12-01T10:00:02Z","lost":3,"data":{"id":"acme/sunset","version":"1.0.0","old_state":"not_installed","state":"active"}}

`

func TestEventsDeliversEachFrameAndEndsWhenCoreDoes(t *testing.T) {
	var gotTypes, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTypes, gotAuth = r.URL.Query().Get("types"), r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte(eventFrames))
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL, Key: "k"}

	var got []Event
	err := c.Events(context.Background(), []string{"package.changed", "other"}, func(ev Event) error {
		got = append(got, ev)
		return nil
	})
	if !errors.Is(err, ErrEventsEnded) {
		t.Fatalf("Events = %v, want ErrEventsEnded once the body ends", err)
	}
	if gotTypes != "package.changed,other" || gotAuth != "Bearer k" {
		t.Errorf("request carried types %q and authorization %q", gotTypes, gotAuth)
	}
	if len(got) != 2 || got[0].Type != EventReady || got[0].ID != 0 || got[1].ID != 7 || got[1].Lost != 3 {
		t.Fatalf("events = %+v, want ready then event 7 with 3 lost", got)
	}
	var change PackageChanged
	if err := json.Unmarshal(got[1].Data, &change); err != nil || change.ID != "acme/sunset" || change.OldState != PackageNotInstalled || change.State != "active" {
		t.Errorf("event 7 data = %+v, %v", change, err)
	}
}

func TestEventsSendsNoTypesParameterWithoutTypes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("query = %q, want none", r.URL.RawQuery)
		}
	}))
	defer srv.Close()
	_ = (&Client{URL: srv.URL}).Events(context.Background(), nil, func(Event) error { return nil })
}

func TestEventsRefusalIsAnAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid management key"}}`))
	}))
	defer srv.Close()
	err := (&Client{URL: srv.URL}).Events(context.Background(), nil, func(Event) error { return nil })
	var api *APIError
	if !errors.As(err, &api) || api.Status != http.StatusUnauthorized || api.Code != "unauthorized" {
		t.Fatalf("Events = %v, want the 401 API error", err)
	}
}

func TestEventsStopsWhenTheCallbackFailsOrTheContextEnds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(eventFrames))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL}

	stop := errors.New("stop")
	if err := c.Events(context.Background(), nil, func(Event) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("Events = %v, want the callback's error", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	seen := 0
	err := c.Events(ctx, nil, func(Event) error {
		if seen++; seen == 2 {
			go func() {
				time.Sleep(10 * time.Millisecond)
				cancel()
			}()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Events = %v, want context.Canceled", err)
	}
}

func TestEventsRefusesAnUnreadableFrame(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("data: {nope\n\n"))
	}))
	defer srv.Close()
	err := (&Client{URL: srv.URL}).Events(context.Background(), nil, func(Event) error { return nil })
	if err == nil || errors.Is(err, ErrEventsEnded) {
		t.Fatalf("Events = %v, want a read error", err)
	}
}
