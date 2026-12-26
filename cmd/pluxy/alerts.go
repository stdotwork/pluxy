package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/bounded"
)

var alertsCommand = command{words: "alerts", routes: []string{"GET /alerts"}, summary: "show the alert rules and whether a webhook is connected", readOnly: true, run: runAlerts}
var alertsSetCommand = replaceRules("alerts", "alert settings")
var spendingCommand = command{words: "spending", routes: []string{"GET /spending"}, summary: "show spend limits and how much is left", readOnly: true, run: runSpending}
var spendingSetCommand = replaceRules("spending", "spend limits")
var alertsTestCommand = command{words: "alerts test", routes: []string{"POST /alerts/test"}, summary: "send a test to the saved alert address", run: func(x *invocation) error {
	return x.call(http.MethodPost, "/alerts/test", nil, nil, nil, func() { x.printf("The receiver accepted the test alert.\n") })
}}

func replaceRules(resource, what string) command {
	return command{words: resource + " set", routes: []string{"PUT /" + resource}, summary: "replace " + what + " with JSON from standard input", run: func(x *invocation) error {
		b, err := bounded.ReadAll(x.stdin, 64<<10)
		if err != nil {
			return err
		}
		if !json.Valid(b) {
			return errors.New("expected " + what + " as JSON on standard input")
		}
		return x.call(http.MethodPut, "/"+resource, nil, json.RawMessage(b), nil, func() { x.printf("Saved %s.\n", what) })
	}}
}

func runAlerts(x *invocation) error {
	var reply struct {
		Connected bool
		Failure   string
		Rules     struct {
			Low, Requests       int
			Login, Back, Outage bool
			Spend               float64
			Offline             []string
		}
	}
	return x.call(http.MethodGet, "/alerts", nil, nil, &reply, func() {
		r := reply.Rules
		low, offline, spend, requests := "off", "off", "off", "off"
		if r.Low > 0 {
			low = fmt.Sprintf("%d%% left and at zero", r.Low)
		}
		if len(r.Offline) > 0 {
			offline = strings.Join(r.Offline, ", ")
		}
		if r.Spend > 0 {
			spend = usd(r.Spend) + " in an hour"
		}
		if r.Requests > 0 {
			requests = fmt.Sprintf("%d per client key in 5 minutes", r.Requests)
		}
		x.table([][]string{
			{"ALERT", "WHEN"},
			{"Quota running low", low},
			{"Quota back", onOff(r.Back)},
			{"Sign-in ended", onOff(r.Login)},
			{"Provider failing", onOff(r.Outage)},
			{"Offline for 5 minutes", offline},
			{"API spending", spend},
			{"Requests", requests},
		})
		if reply.Connected {
			x.printf("\nWebhook connected. Run pluxy alerts test to check delivery.\n")
		} else {
			x.printf("\nNo webhook connected. Open Alerts in Settings to add one.\n")
		}
		if reply.Failure != "" {
			x.printf("Last delivery failed. %s\n", x.cell(reply.Failure))
		}
	})
}

func runSpending(x *invocation) error {
	var reply struct {
		Limits []struct {
			By, ID, Period, Action string
			USD, Spent, Reserved   float64
			Reset                  time.Time
		}
	}
	return x.call(http.MethodGet, "/spending", nil, nil, &reply, func() {
		if len(reply.Limits) == 0 {
			x.printf("No spend limits. Open Usage to add a daily or monthly limit.\n")
			return
		}
		rows := [][]string{{"APPLIES TO", "PER", "SPENT", "RESERVED", "LIMIT", "LEFT", "ACTION", "RESETS"}}
		now := time.Now()
		for _, r := range reply.Limits {
			action := r.Action
			if r.Spent >= r.USD {
				if r.Action == "stop" {
					action = "stopped"
				} else {
					action = "limit reached"
				}
			}
			rows = append(rows, []string{r.By + " " + r.ID, r.Period, usd(r.Spent), usd(r.Reserved), usd(r.USD), usd(max(0, r.USD-r.Spent-r.Reserved)), action, clock(r.Reset, now)})
		}
		x.table(rows)
		x.printf("\nEstimates include only requests with a known price.\n")
	})
}
