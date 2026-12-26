package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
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
		fs.BoolVar(&o.eventReady, "ready", false, "with --json, print a ready event once core is listening")
		fs.IntVar(&o.limit, "limit", 0, "stop after this many events, excluding ready (0 follows until interrupted)")
		fs.Var(&o.eventTypes, "type", "only events of this `type`, such as package.changed (repeat the flag or separate types with commas; default: every type)")
		fs.StringVar(&o.pkg, "package", "", "only events about this `package` (publisher/name), such as package.changed and package.log")
	},
	run: runEvents}

var notificationsCommand = command{words: "notifications", routes: []string{"GET /notifications"},
	summary: "the last notifications packages raised, newest first",
	run: func(x *invocation) error {
		var r management.NotificationsReply
		return x.call(http.MethodGet, "/notifications", nil, nil, &r, func() {
			if len(r.Notifications) == 0 {
				x.printf("no notifications\n")
				return
			}
			for i, n := range r.Notifications {
				if i > 0 {
					x.printf("\n")
				}
				x.printf("%s  %s  %s  %s\n", n.At.Local().Format(time.DateTime), x.cell(cmp.Or(n.PackageTitle, n.Package)), x.cell(n.Tone), x.cell(n.Title))
				if n.Body == "" {
					continue
				}
				if stdoutIsTerminal(x.stdout) {
					_ = writeEscapedText(x.stdout, []byte(n.Body))
				} else {
					x.printf("%s", n.Body)
				}
				x.printf("\n")
			}
		})
	}}

func runEvents(x *invocation) error {
	if x.opts.limit < 0 {
		return usageError{"--limit must be 0 or greater"}
	}
	if x.opts.eventReady && !x.json {
		return usageError{"--ready needs --json"}
	}
	if f := x.opts.eventFields; f != nil {
		for _, p := range f.paths {
			switch p[0] {
			case "data":
				continue
			case "id", "type", "at", "lost":
				if len(p) == 1 {
					continue
				}
			}
			return usageError{"--fields: events have id, type, at, lost and data (for example data.model)"}
		}
	}
	done := errors.New("event limit reached")
	count := 0
	err := x.client.EventsAbout(x.ctx, x.opts.eventTypes, x.opts.pkg, func(ev management.Event) error {
		if err := x.printEvent(ev); err != nil {
			return err
		}
		if ev.Type != management.EventReady {
			count++
			if count == x.opts.limit {
				return done
			}
		}
		return nil
	})
	switch {
	case err == done:
		return nil
	case x.ctx.Err() != nil:
		return nil
	case errors.Is(err, management.ErrEventsEnded):
		return errors.New("core ended the event stream; it may have stopped")
	}
	return err
}

func (x *invocation) printEvent(ev management.Event) error {
	if ev.Type == management.EventReady && !x.opts.eventReady {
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
		if f := x.opts.eventFields; f != nil && ev.Type != management.EventReady {
			dec := json.NewDecoder(bytes.NewReader(b))
			dec.UseNumber()
			var doc map[string]any
			if err := dec.Decode(&doc); err != nil {
				return err
			}
			all := make([]int, len(f.paths))
			for i := range all {
				all[i] = i
			}
			sub, _ := f.project(doc, all, 0)
			return json.NewEncoder(x.stdout).Encode(sub)
		}
		_, err = fmt.Fprintf(x.stdout, "%s\n", b)
		return err
	}
	if ev.Lost > 0 {
		x.eprintf("pluxy: %d events were dropped before this one because the reader fell behind; read the state again\n", ev.Lost)
	}
	x.printf("%s  %s  %s\n", ev.At.Local().Format(time.DateTime), x.cell(ev.Type), x.eventDetail(ev))
	return nil
}

func (x *invocation) eventDetail(ev management.Event) string {
	switch ev.Type {
	case management.EventPackageChanged:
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
	case management.EventRequestStarted:
		var s management.RequestStarted
		if json.Unmarshal(ev.Data, &s) == nil {
			return fmt.Sprintf("%s  %s  %s  %s", x.cell(cmp.Or(s.Model, "-")), x.cell(cmp.Or(s.Label, s.KeyID, "-")), x.cell(s.Endpoint), x.cell(s.ID))
		}
	case management.EventRequestFinished:
		var u usage.Event
		if json.Unmarshal(ev.Data, &u) == nil {
			return x.requestDetail(u)
		}
	case management.EventAccountChanged:
		var a management.AccountChanged
		if json.Unmarshal(ev.Data, &a) == nil {
			line := fmt.Sprintf("%s  %s → %s", x.cell(accountShown(a.ID, a.Name)), x.cell(a.OldState), x.cell(a.State))
			if a.Until != nil {
				line += " until " + a.Until.Local().Format(time.DateTime)
			}
			if a.Reason != "" {
				line += ": " + x.cell(a.Reason)
			}
			return line
		}
	case management.EventQuotaUpdated:
		var q management.QuotaUpdated
		if json.Unmarshal(ev.Data, &q) == nil && q.Quota != nil {
			return x.quotaDetail(q)
		}
	case management.EventConfigChanged:
		var c management.ConfigChanged
		if json.Unmarshal(ev.Data, &c) == nil {
			sections := make([]string, len(c.Sections))
			for i, s := range c.Sections {
				sections[i] = x.cell(s)
			}
			line := fmt.Sprintf("revision %d: %s", c.Revision, strings.Join(sections, ", "))
			if c.Reason != "" {
				line += " (" + x.cell(c.Reason) + ")"
			}
			return line
		}
	case management.EventNotification:
		var n management.Notification
		if json.Unmarshal(ev.Data, &n) == nil {
			line := fmt.Sprintf("%s  %s  %s", x.cell(cmp.Or(n.PackageTitle, n.Package)), x.cell(n.Tone), x.cell(n.Title))
			if n.Body != "" {
				line += ": " + x.cell(n.Body)
			}
			return line
		}
	case management.EventPiecesChanged:
		var p management.PiecesChanged
		if json.Unmarshal(ev.Data, &p) == nil {
			slots := make([]string, len(p.Slots))
			for i, s := range p.Slots {
				slots[i] = x.cell(s)
			}
			return strings.Join(slots, ", ")
		}
	case management.EventOutageChanged:
		var o management.OutageChanged
		if json.Unmarshal(ev.Data, &o) == nil {
			switch {
			case o.Answered:
				return x.cell(o.Provider) + "  answers again"
			case o.Over:
				return x.cell(o.Provider) + "  no longer held back"
			}
			line := fmt.Sprintf("%s  failing since %s", x.cell(o.Provider), o.Since.Local().Format(time.DateTime))
			if o.StandIn != "" {
				line += ", " + x.cell(o.StandIn) + " answers instead"
			}
			return line
		}
	case management.EventClientChanged:
		var c management.ClientChanged
		if json.Unmarshal(ev.Data, &c) == nil {
			by := "not connected by pluxy"
			if c.ConnectedByPluxy {
				by = "connected by pluxy"
			}
			return fmt.Sprintf("%s  %s, %s, agent tools %s", x.cell(c.ID), x.cell(c.State), by, x.cell(c.AgentTools))
		}
	case management.EventCoreStarted:
		var c management.CoreStarted
		if json.Unmarshal(ev.Data, &c) == nil {
			return fmt.Sprintf("%s %s revision %d", x.cell(c.Version), x.cell(c.Reason), c.Revision)
		}
	}
	return x.cell(string(ev.Data))
}

func (x *invocation) requestDetail(u usage.Event) string {
	model := x.cell(u.Model)
	if u.ServedModel != "" && u.ServedModel != u.Model {
		model += " → " + x.cell(u.ServedModel)
	}
	account := "-"
	if u.Account != "" {
		account = x.cell(accountShown(u.Account, u.AccountName))
	}
	result := strconv.Itoa(u.Status)
	if u.Failed {
		result = x.cell(u.ErrorCode)
	}
	tokens := func(n *int64) string {
		if n == nil {
			return "-"
		}
		return strconv.FormatInt(*n, 10)
	}
	return fmt.Sprintf("%s %s  %s  %d ms  first token %s  %s/%s tokens  %s", model, account, result, u.LatencyMS, millis(u.TTFTMS),
		tokens(u.Tokens.Input), tokens(u.Tokens.Output), costShown(u))
}

func (x *invocation) quotaDetail(q management.QuotaUpdated) string {
	var limits []string
	for _, l := range q.Quota.Limits {
		name := l.Label
		if name == "" {
			name = l.ID
		}
		part := x.cell(name)
		left, shared := accountview.LeftPercent(l)
		switch {
		case shared:
			part += fmt.Sprintf(" %d%% left", left)
		case l.Unlimited:
			part += " unlimited"
		default:
			part += " no share reported"
		}
		if l.ResetsAt > 0 {
			part += ", resets " + time.Unix(l.ResetsAt, 0).Local().Format(time.DateTime)
		}
		limits = append(limits, part)
	}
	if len(limits) == 0 {
		limits = []string{"no limits"}
	}
	return x.cell(accountShown(q.Account, q.Name)) + "  " + strings.Join(limits, "; ")
}
