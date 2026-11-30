package manage

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/events"
	"github.com/stdotwork/pluxy/next/management"
)

type frame struct {
	id, event, data string
	comment         bool
}

func readFrames(t *testing.T, resp *http.Response) <-chan frame {
	t.Helper()
	out := make(chan frame, 64)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		var f frame
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if f != (frame{}) {
					out <- f
				}
				f = frame{}
			case strings.HasPrefix(line, ": "):
				f.comment, f.data = true, line[2:]
			case strings.HasPrefix(line, "id: "):
				f.id = line[4:]
			case strings.HasPrefix(line, "event: "):
				f.event = line[7:]
			case strings.HasPrefix(line, "data: "):
				f.data = line[6:]
			}
		}
	}()
	return out
}

func nextFrame(t *testing.T, frames <-chan frame) (frame, bool) {
	t.Helper()
	select {
	case f, ok := <-frames:
		return f, ok
	case <-time.After(5 * time.Second):
		t.Fatal("no frame")
	}
	return frame{}, false
}

func openEvents(t *testing.T, bus *events.Bus, query string) (*http.Response, <-chan frame) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveEvents(w, r, bus) }))
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + query)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp, readFrames(t, resp)
}

func TestEventsStreamsReadyThenEachEventAsOneLineOfJSON(t *testing.T) {
	bus := events.New()
	resp, frames := openEvents(t, bus, "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" ||
		resp.Header.Get("Cache-Control") != "no-cache" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("status %d, headers %v", resp.StatusCode, resp.Header)
	}
	ready, _ := nextFrame(t, frames)
	var ev management.Event
	if ready.id != "0" || ready.event != management.EventReady || json.Unmarshal([]byte(ready.data), &ev) != nil || ev.Type != management.EventReady || ev.ID != 0 || ev.At.IsZero() {
		t.Fatalf("first frame = %+v (%+v)", ready, ev)
	}

	if err := bus.Publish(management.EventPackageChanged, management.PackageChanged{ID: "acme/x", OldState: "active", State: "disabled"}); err != nil {
		t.Fatal(err)
	}
	f, _ := nextFrame(t, frames)
	if f.id != "1" || f.event != management.EventPackageChanged {
		t.Fatalf("frame = %+v", f)
	}
	if err := json.Unmarshal([]byte(f.data), &ev); err != nil || ev.ID != 1 || ev.Type != management.EventPackageChanged || string(ev.Data) != `{"id":"acme/x","old_state":"active","state":"disabled"}` {
		t.Fatalf("data %s: %+v, %v", f.data, ev, err)
	}
}

func TestEventsTypesFilterNeverHidesReady(t *testing.T) {
	bus := events.New()
	_, frames := openEvents(t, bus, "?types=wanted,%20also")
	if f, _ := nextFrame(t, frames); f.event != management.EventReady {
		t.Fatalf("first frame = %+v, want ready", f)
	}
	bus.Publish("other", 1)
	bus.Publish("also", 2)
	bus.Publish("wanted", 3)
	for _, want := range []string{"also", "wanted"} {
		if f, _ := nextFrame(t, frames); f.event != want {
			t.Fatalf("frame = %+v, want %s", f, want)
		}
	}
}

func TestEventsKeepsAliveAndEndsWhenTheBusCloses(t *testing.T) {
	old := keepAliveEvery
	keepAliveEvery = 20 * time.Millisecond
	t.Cleanup(func() { keepAliveEvery = old })
	bus := events.New()
	_, frames := openEvents(t, bus, "")
	nextFrame(t, frames)
	if f, _ := nextFrame(t, frames); !f.comment || f.data != "keep-alive" {
		t.Fatalf("frame = %+v, want a keep-alive comment", f)
	}
	bus.Close()
	for {
		f, ok := nextFrame(t, frames)
		if !ok {
			return
		}
		if !f.comment {
			t.Fatalf("frame after close = %+v", f)
		}
	}
}

func TestEventsEndsWhenTheClientGoesAway(t *testing.T) {
	bus := events.New()
	resp, frames := openEvents(t, bus, "")
	nextFrame(t, frames)
	resp.Body.Close()
	deadline := time.Now().Add(5 * time.Second)
	for bus.Listening() {
		if time.Now().After(deadline) {
			t.Fatal("the subscription outlived the request")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
