package main

import (
	"net/http"
	"net/url"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func init() {
	commands = append(commands, command{words: "panel sessions", readOnly: true, routes: []string{"GET /panel/sessions"}, summary: "show signed-in browsers and recent failed sign-ins", run: listPanelSessions},
		command{words: "panel sign-out", args: []string{"id"}, routes: []string{"DELETE /panel/sessions/{id}"}, summary: "end one browser session from panel sessions", run: func(x *invocation) error {
			return x.call(http.MethodDelete, "/panel/sessions/"+url.PathEscape(x.args[0]), nil, nil, nil, func() { x.printf("Signed out.\n") })
		}})
}
func listPanelSessions(x *invocation) error {
	var reply management.PanelSessions
	return x.call(http.MethodGet, "/panel/sessions", nil, nil, &reply, func() {
		rows := [][]string{{"SESSION", "DEVICE", "FROM", "SINCE", "LAST ACTIVE"}}
		for _, s := range reply.Sessions {
			rows = append(rows, []string{s.ID, s.Device, s.Address, s.Since.Format(time.RFC3339), s.LastSeen.Format(time.RFC3339)})
		}
		if len(rows) > 1 {
			x.table(rows)
		} else {
			x.printf("No browsers signed in.\n")
		}
		if len(reply.Failures) > 0 {
			rows = [][]string{{"FAILED SIGN-IN", "DEVICE", "FROM", "REASON"}}
			for _, f := range reply.Failures {
				rows = append(rows, []string{f.At.Format(time.RFC3339), f.Device, f.Address, f.Reason})
			}
			x.table(rows)
		}
	})
}
