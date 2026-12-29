package main

import (
	"fmt"

	"github.com/stdotwork/pluxy/management"
)

func (o *overview) heading(url string, width int, live bool) []line {
	out := []line{o.headLine(url).cut(width)}
	if o.hasDevices() {
		label := "Devices"
		if live {
			label = "d Devices"
		}
		out = append(out, toned(strong, label+"  ").with(o.deviceSummary()...).cut(width))
	}
	return append(out, nil)
}

func (o *overview) hasDevices() bool {
	return len(o.devices) > 0 || o.link != nil && o.link.Home != nil
}

func (o *overview) deviceSummary() line {
	if h := o.link; h != nil && h.Home != nil {
		t := warn
		if h.Connection == management.ConnectionOnline {
			t = good
		}
		return text("Home ").say(t, cmpOr(h.Connection, "unknown")).say(quiet, " · ").say(strong, h.Home.Name)
	}
	online := 0
	for _, d := range o.devices {
		if d.Online {
			online++
		}
	}
	return text("This computer is home").say(quiet, " · ").say(plainTone, fmt.Sprintf("%d of %d online", online, len(o.devices)))
}

func (v *live) deviceKey(key string) bool {
	switch key {
	case "q", "Q", "\x03", "\x04":
		return true
	case "\x1b":
		v.devices = false
	case "\x1b[A", "\x1bOA", "k":
		v.offset = max(0, v.offset-1)
	case "\x1b[B", "\x1bOB", "j":
		v.offset++
	case "r", "R":
		v.mu.Lock()
		v.manual = true
		v.mu.Unlock()
		v.load()
	}
	return false
}

func (v *live) deviceFoot() []line {
	keys := toned(strong, "esc").say(quiet, " back  ").say(strong, "r").say(quiet, " refresh  ")
	if v.canScroll {
		keys = keys.say(strong, "↑↓").say(quiet, " scroll  ")
	}
	keys = keys.say(strong, "q").say(quiet, " quit")
	var state line
	switch {
	case v.loading && v.manual:
		state = toned(quiet, "Checking devices…")
	case v.lost == nil && v.seen.hasDevices():
		state = toned(quiet, "Checked at "+v.checked.Format("15:04:05")+" · updates every "+liveEvery.String())
	}
	return []line{state, keys}
}

func (v *live) deviceBody(s screen) []line {
	o := v.seen
	v.canScroll = false
	if v.lost != nil {
		return []line{toned(bad, "pluxy does not answer. Retrying…")}
	}
	if !o.hasDevices() {
		return []line{toned(warn, "No device information available.")}
	}
	out := []line{toned(strong, "Devices  ").with(o.deviceSummary()...)}
	var rows []line
	if h := o.link; h != nil && h.Home != nil {
		out = append(out, text("This device  ").say(strong, h.Name))
		if h.Connection == management.ConnectionOffline {
			out = append(out, toned(warn, "Check that pluxy is running on your home."))
		}
		out = append(out, hint("Connection details  ", "pluxy link status"))
		rows = o.borrowedRows(s.width)
	} else {
		out = append(out, hint("Details  ", "pluxy device show <name>"))
		rows = o.deviceRows(s.width)
	}
	if s.height > 9 {
		out = append(out, nil)
	}
	if len(rows) == 0 {
		return append(out, toned(quiet, "No accounts from home."))
	}

	out = append(out, rows[0])
	rows = rows[1:]
	room := max(1, s.height-2-len(out))
	v.canScroll = len(rows) > room
	v.offset = min(v.offset, max(0, len(rows)-room))
	return append(out, firstLines(rows[v.offset:], room)...)
}

func (o *overview) borrowedRows(width int) []line {
	var rows [][]line
	for _, a := range o.accounts {
		if a.Source == "home" {
			t, state := o.accountState(a)
			rows = append(rows, []line{text(shownName(a)), text(providerTitle(a.Extension)), toned(t, state)})
		}
	}
	return fitGrid([]column{{head: "From home", min: 12}, {head: "Provider", drop: 1}, {head: "Now", min: 12}}, rows, width)
}

func (o *overview) deviceRows(width int) []line {
	var rows [][]line
	connection, reportWidth := "Connection", 17
	for _, d := range o.devices {
		hour, today := "—", "—"
		if d.Requests != nil {
			hour, today = fmt.Sprint(d.Requests.LastHour), fmt.Sprint(d.Requests.Today)
		}
		routing := routingCell(d)
		if width < 54 && !emptyCell(routing) {
			connection, reportWidth = "Now", 11
		}
		rows = append(rows, []line{deviceName(d, width), o.deviceConnection(d, width), deviceReport(d), routing, text(hour), text(today)})
	}
	hour, today := "Last hour", "Requests today"
	if width < 72 {
		hour, today = "1h", "Today"
	}
	return fitGrid([]column{
		{head: "Device", min: 8}, {head: connection, min: 15, wraps: true}, {head: "Last report", min: reportWidth, wraps: true}, {head: "Routing"},
		{head: hour, right: true, drop: 2}, {head: today, right: true, drop: 1},
	}, rows, width)
}
