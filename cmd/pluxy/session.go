package main

import (
	"cmp"
	"net/http"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func runSessionPins(x *invocation) error {
	var r management.SessionPinsReply
	return x.call(http.MethodGet, "/session-pins", nil, nil, &r, func() {
		if x.draw(func(width int) []line { return x.around(true, false).pinLines(r.Pins, width) }) {
			return
		}
		if len(r.Pins) == 0 {
			x.printf("no session is pinned\n")
			return
		}
		rows := [][]string{{"SESSION", "NAME", "ACCOUNT", "UNTIL"}}
		for _, p := range r.Pins {
			rows = append(rows, []string{p.Session, cmp.Or(p.Name, p.ID), p.Account, p.Expires.Local().Format(time.DateTime)})
		}
		x.table(rows)
	})
}

func runSessionPin(x *invocation) error {
	var p management.SessionPin
	return x.call(http.MethodPut, management.SessionPinPath(x.args[0]), nil, management.SessionPinRequest{Account: x.args[1]}, &p, func() {
		x.printf("session %s is pinned to %s (%s) until %s, or longer while it sends requests\n",
			x.cell(p.Session), x.cell(cmp.Or(p.Name, p.ID)), x.cell(p.Account), p.Expires.Local().Format(time.DateTime))
	})
}

func runSessionUnpin(x *invocation) error {
	return x.call(http.MethodDelete, management.SessionPinPath(x.args[0]), nil, nil, nil, func() {
		x.printf("session %s is no longer pinned\n", x.cell(x.args[0]))
	})
}
