package manage

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/events"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

var keepAliveEvery = 30 * time.Second

func serveEvents(w http.ResponseWriter, r *http.Request, bus *events.Bus) {
	var types []string
	for _, t := range strings.Split(r.URL.Query().Get("types"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			types = append(types, t)
		}
	}
	about := r.URL.Query().Get("package")
	if about != "" && !host.ValidID(about) {
		respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("package %q is not a package ID of the form publisher/name", about))
		return
	}
	subscribe := bus.Subscribe
	if !server.FromThisMachine(r) {
		subscribe = bus.SubscribeRemote
	}
	sub := subscribe(types, about)
	defer sub.Close()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	send := func(frame string) bool {
		if _, err := fmt.Fprint(w, frame); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	ready, _ := json.Marshal(management.Event{Type: management.EventReady, At: time.Now().UTC()})
	if !send("id: 0\nevent: " + management.EventReady + "\ndata: " + string(ready) + "\n\n") {
		return
	}

	keepAlive := time.NewTimer(keepAliveEvery)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-sub.Events():
			if !open {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if !send(fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, b)) {
				return
			}
			keepAlive.Reset(keepAliveEvery)
		case <-keepAlive.C:
			if !send(": keep-alive\n\n") {
				return
			}
			keepAlive.Reset(keepAliveEvery)
		}
	}
}
