package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/stdotwork/pluxy/sdk/bounded"
)

var alertsCommand = command{words: "alerts", routes: []string{"GET /alerts"}, summary: "show the alert rules and whether a webhook is connected", readOnly: true, run: func(x *invocation) error {
	var data json.RawMessage
	return x.call(http.MethodGet, "/alerts", nil, nil, &data, func() { x.printf("%s\n", data) })
}}
var alertsSetCommand = command{words: "alerts set", routes: []string{"PUT /alerts"}, summary: "replace alert settings with JSON from standard input", run: func(x *invocation) error {
	b, err := bounded.ReadAll(x.stdin, 64<<10)
	if err != nil {
		return err
	}
	if !json.Valid(b) {
		return errors.New("expected alert settings as JSON on standard input")
	}
	return x.call(http.MethodPut, "/alerts", nil, json.RawMessage(b), nil, func() { x.printf("Alert settings saved.\n") })
}}
var alertsTestCommand = command{words: "alerts test", routes: []string{"POST /alerts/test"}, summary: "send a test to the saved alert address", run: func(x *invocation) error {
	return x.call(http.MethodPost, "/alerts/test", nil, nil, nil, func() { x.printf("The receiver accepted the test alert.\n") })
}}

var spendingCommand = command{words: "spending", routes: []string{"GET /spending"}, summary: "show the spend limits and current totals", readOnly: true, run: func(x *invocation) error {
	var data json.RawMessage
	return x.call(http.MethodGet, "/spending", nil, nil, &data, func() { x.printf("%s\n", data) })
}}
var spendingSetCommand = command{words: "spending set", routes: []string{"PUT /spending"}, summary: "replace spend limits with JSON from standard input", run: func(x *invocation) error {
	b, err := bounded.ReadAll(x.stdin, 64<<10)
	if err != nil {
		return err
	}
	if !json.Valid(b) {
		return errors.New("expected spend limits as JSON on standard input")
	}
	return x.call(http.MethodPut, "/spending", nil, json.RawMessage(b), nil, func() { x.printf("Spend limits saved.\n") })
}}
