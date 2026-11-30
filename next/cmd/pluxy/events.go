package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/management"
)

type eventTypesFlag []string

func (f *eventTypesFlag) String() string { return strings.Join(*f, ",") }

func (f *eventTypesFlag) Set(v string) error {
	for _, t := range strings.Split(v, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			return errors.New("give an event type, such as package.changed")
		}
		*f = append(*f, t)
	}
	return nil
}

var eventsCommand = command{words: "events", routes: []string{"GET /events"},
	summary: "follow core's events as they happen, until Ctrl-C",
	flags: func(fs *flag.FlagSet, o *opts) {
		fs.Var(&o.eventTypes, "type", "only events of this type, such as package.changed (repeat the flag or separate types with commas; default: every type)")
	},
	run: runEvents}

func runEvents(x *invocation) error {
	err := x.client.Events(x.ctx, x.opts.eventTypes, x.printEvent)
	switch {
	case x.ctx.Err() != nil:
		return nil
	case errors.Is(err, management.ErrEventsEnded):
		return errors.New("core ended the event stream; it may have stopped")
	}
	return err
}

func (x *invocation) printEvent(ev management.Event) error {
	if ev.Type == management.EventReady {
		if !x.json {
			x.eprintf("listening for events; Ctrl-C stops\n")
		}
		return nil
	}
	if x.json {
		b, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		x.printf("%s\n", b)
		return nil
	}
	if ev.Lost > 0 {
		x.eprintf("pluxy: %d events were dropped before this one because the reader fell behind; read the state again\n", ev.Lost)
	}
	x.printf("%s  %s  %s\n", ev.At.Local().Format(time.DateTime), x.cell(ev.Type), x.eventDetail(ev))
	return nil
}

func (x *invocation) eventDetail(ev management.Event) string {
	if ev.Type == management.EventPackageChanged {
		var p management.PackageChanged
		if json.Unmarshal(ev.Data, &p) == nil {
			who := x.cell(p.ID)
			if p.Version != "" {
				who += " " + x.cell(p.Version)
			}
			state := x.cell(p.State)
			if p.Error != "" {
				state += ": " + x.cell(p.Error)
			}
			return fmt.Sprintf("%s  %s → %s", who, x.cell(p.OldState), state)
		}
	}
	return x.cell(string(ev.Data))
}
