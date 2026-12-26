package main

import (
	"net/http"
	"strconv"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func runOutageList(x *invocation) error {
	var r management.OutagesReply
	return x.call(http.MethodGet, "/outages", nil, nil, &r, func() {
		if x.draw(func(width int) []line { return x.around(false, false).outageLines(r, width) }) {
			return
		}
		if len(r.Outages) == 0 {
			x.printf("no provider is failing\n")
			return
		}
		rows := [][]string{{"PROVIDER", "SINCE", "FAILED", "OTHERS WORK", "TRIED AGAIN", "ANSWERS INSTEAD"}}
		for _, o := range r.Outages {
			others := "not known"
			if o.OthersWork {
				others = "yes"
			}
			instead := "-"
			if o.StandIn != "" {
				instead = x.cell(o.StandIn)
			}
			rows = append(rows, []string{x.cell(o.Provider), o.Since.Local().Format(time.DateTime), strconv.Itoa(o.FailedRequests), others,
				o.NextTry.Local().Format(time.DateTime), instead})
		}
		x.table(rows)
		for _, o := range r.Outages {
			if o.StandIn == "" && len(o.StandIns) > 0 {
				costs := ""
				if o.StandIns[0].CostsPerUse {
					costs = " (costs per use)"
				}
				x.printf("until %s recovers, another model can answer: pluxy outage stand-in %s %s%s\n", x.cell(o.Provider), x.cell(o.Provider), x.cell(o.StandIns[0].Model), costs)
			}
		}
	})
}

func runOutageStandIn(x *invocation) error {
	provider, model := x.args[0], x.args[1]
	return x.call(http.MethodPut, management.StandInPath(provider), nil, management.StandInRequest{Model: model}, nil, func() {
		x.printf("%s answers for %s until it recovers; pluxy outage end %s ends that now\n", x.cell(model), x.cell(provider), x.cell(provider))
	})
}

func runOutageEnd(x *invocation) error {
	return x.call(http.MethodDelete, management.StandInPath(x.args[0]), nil, nil, nil, func() {
		x.printf("requests for %s go to it again\n", x.cell(x.args[0]))
	})
}
