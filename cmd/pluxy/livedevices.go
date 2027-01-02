package main

import (
	"fmt"
	"slices"
	"strings"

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
	return o.homeSummary("This computer is home")
}

func (o *overview) homeSummary(label string) line {
	online := 0
	for _, d := range o.devices {
		if d.Online {
			online++
		}
	}
	return text(label).say(quiet, " · ").say(plainTone, fmt.Sprintf("%d of %d online", online, len(o.devices)))
}

func (v *live) deviceIndex() int {
	return slices.IndexFunc(v.seen.devices, func(d management.Device) bool {
		return v.deviceID != "" && d.ID == v.deviceID
	})
}

func (v *live) deviceKey(key string) bool {
	switch key {
	case "q", "Q", "\x03", "\x04":
		return true
	case "\x1b":
		if v.inDetail {
			v.inDetail, v.offset = false, 0
		} else {
			v.devices = false
		}
	case "\r", "\n":
		if !v.inDetail && v.deviceIndex() >= 0 {
			v.inDetail, v.offset = true, 0
		}
	case "\x1b[A", "\x1bOA", "k":
		v.moveDevice(-1)
	case "\x1b[B", "\x1bOB", "j":
		v.moveDevice(1)
	}
	return false
}

func (v *live) moveDevice(by int) {
	at := v.deviceIndex()
	if at < 0 || v.inDetail {
		v.offset = max(0, v.offset+by)
		return
	}
	all := v.seen.devices
	v.deviceID = all[(at+by+len(all))%len(all)].ID
}

func (v *live) deviceFoot(width int) []line {
	var keys line
	if v.deviceID != "" && !v.inDetail {
		keys = toned(strong, "↑↓").say(quiet, " choose  ").say(strong, "enter").say(quiet, " details  ")
		if width < 42 {
			keys = toned(strong, "↑↓  enter").say(quiet, " open  ")
		}
	} else if v.canScroll {
		keys = toned(strong, "↑↓").say(quiet, " scroll  ")
	}
	keys = keys.say(strong, "esc").say(quiet, " back  ")
	if keys.width()+len("r refresh  q quit") <= width {
		keys = keys.say(strong, "r").say(quiet, " refresh  ")
	}
	keys = keys.say(strong, "q").say(quiet, " quit")
	var state line
	switch {
	case v.loading && v.manual:
		state = toned(quiet, "Checking devices…")
	case v.lost == nil && v.seen.hasDevices():
		state = toned(quiet, "Checked "+v.checked.Format("15:04:05")+" · updates every "+liveEvery.String())
	}
	return []line{state, keys}
}

func (v *live) deviceBody(s screen) []line {
	o := v.seen
	v.canScroll = false
	if v.lost != nil {
		return []line{toned(bad, "pluxy does not answer. Retrying…")}
	}
	at := v.deviceIndex()
	linked := o.link != nil && o.link.Home != nil
	if linked || at < 0 {
		if v.deviceID != "" {
			v.offset = 0
		}
		v.deviceID, v.inDetail = "", false
		if !linked && len(o.devices) > 0 {
			at, v.deviceID = 0, o.devices[0].ID
		}
	}
	if !o.hasDevices() {
		return []line{toned(warn, "No device information available.")}
	}
	if v.inDetail {
		return v.deviceWindow(o.deviceDetail(o.devices[at], s.width), s.height-2)
	}
	head := toned(strong, "Devices  ").with(o.deviceSummary()...)
	if !linked && head.width() > s.width {
		head = toned(strong, "Devices  ").with(o.homeSummary("Home")...)
	}
	out := []line{head}
	tableRoom := s.height - 2 - len(out) - 1
	var rows []line
	if linked {
		h := o.link
		var details []line
		if h.Connection == management.ConnectionOffline {
			details = append(details, toned(warn, "Check that pluxy is running at home."))
		}
		details = append(details, hint("Connection details  ", "pluxy link status"))
		label := text("This device  ")
		if label.width()+textWidth(h.Name) > s.width {
			label = text("Here  ")
		}
		out = append(out, deviceTitle(label, h.Name, s.width, tableRoom-len(details)-1)...)
		out = append(out, details...)
		rows = o.borrowedRows(s.width)
	} else {
		if v.deviceID != "" {
			position := toned(quiet, fmt.Sprintf("%d of %d  ", at+1, len(o.devices)))
			out = append(out, deviceTitle(position, o.devices[at].Name, s.width, tableRoom-2)...)
			rows = o.deviceTable(s.width, v.deviceID)
		} else {
			out = append(out, hint("Details  ", "pluxy device show <name>"))
			rows = o.deviceRows(s.width)
		}
	}
	if s.height > 9 && len(out) < s.height-4 {
		out = append(out, nil)
	}
	if len(rows) == 0 {
		return append(out, toned(quiet, "No accounts from home."))
	}

	out = append(out, rows[0])
	rows = rows[1:]
	return append(out, v.deviceWindow(rows, s.height-2-len(out))...)
}

func deviceTitle(prefix line, name string, width, room int) []line {
	title := toned(strong, name)
	if prefix.width()+title.width() <= width {
		return []line{prefix.with(title...)}
	}
	if lines := title.wrap(width); len(lines) <= room {
		return lines
	}
	return []line{title.cutMiddle(width)}
}

func (v *live) deviceWindow(rows []line, room int) []line {
	room = max(1, room)
	if v.deviceID != "" && !v.inDetail {
		at := slices.IndexFunc(rows, func(l line) bool { return len(l) > 0 && l[0].tone == picked })
		if at >= 0 {
			end := at + 1
			for end < len(rows) && len(rows[end]) > 0 && strings.TrimSpace(rows[end][0].text) == "" {
				end++
			}
			v.offset = min(at, max(v.offset, end-room))
		}
	}
	v.canScroll = len(rows) > room
	v.offset = min(v.offset, max(0, len(rows)-room))
	return firstLines(rows[v.offset:], room)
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
	return o.deviceTable(width, "")
}

func (o *overview) deviceTable(width int, chosen string) []line {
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
		name := deviceName(d, width)
		if chosen != "" && chosen == d.ID {
			name = toned(picked, chosenMark+" ").say(picked, d.Name)
		}
		rows = append(rows, []line{name, o.deviceConnection(d, width), deviceReport(d), routing, text(hour), text(today)})
	}
	device, report, nameWidth := "Device", "Last report", 8
	if width < 40 {
		device, connection, report = "Name", "Now", "Report"
		nameWidth, reportWidth = 5, 10
	}
	hour, today := "Last hour", "Requests today"
	if width < 72 {
		hour, today = "1h", "Today"
	}
	return fitGrid([]column{
		{head: device, min: nameWidth, middle: true}, {head: connection, min: 15, wraps: true}, {head: report, min: reportWidth, wraps: true}, {head: "Routing"},
		{head: hour, right: true, drop: 2}, {head: today, right: true, drop: 1},
	}, rows, width)
}
