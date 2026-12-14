package jsonerr

import (
	"encoding/json"
	"net/netip"
	"testing"
)

type InnerPatch struct {
	Limit *int64 `json:"limit"`
}

type Tagged struct {
	X int `json:"x"`
}

type Label string

type Rec struct {
	*Rec
	X int `json:"x"`
}

type outerPatch struct {
	*InnerPatch
	Tagged `json:"tagged"`
	Label
	Parts []struct {
		On bool `json:"on"`
	} `json:"parts"`
	Named map[string]uint `json:"named"`
	Addr  netip.Addr      `json:"addr"`
	Count uint8           `json:"count"`
}

func TestTextNamesAWrongKindByItsJSONPath(t *testing.T) {
	for body, want := range map[string]string{
		`{"limit":2.5}`:                  "limit must be a whole number, not 2.5",
		`{"limit":99999999999999999999}`: "limit is out of range: 99999999999999999999",
		`{"limit":1e3}`:                  "limit must be a whole number, not 1e3",
		`{"count":-1}`:                   "count must be a whole number of 0 or more, not -1",
		`{"count":300}`:                  "count is out of range: 300",
		`{"tagged":{"x":"s"}}`:           "tagged.x must be a whole number, not text",
		`{"Label":1}`:                    "Label must be text, not a number",
		`{"parts":[{"on":"yes"}]}`:       "parts.on must be true or false, not text",
		`{"named":{"a":-1}}`:             "named must be a whole number of 0 or more, not -1",
		`{"parts":{}}`:                   "parts must be a list, not an object",
		`{"addr":1}`:                     "addr must be text, not a number",
		`[]`:                             "must be an object, not a list",
	} {
		var v outerPatch
		err := json.Unmarshal([]byte(body), &v)
		if err == nil {
			t.Fatalf("%s decoded", body)
		}
		if got := Text(err, &v); got != want {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
}

func TestTextFollowsATypeThatEmbedsItself(t *testing.T) {
	var v Rec
	err := json.Unmarshal([]byte(`{"x":"s"}`), &v)
	if got := Text(err, &v); got != "x must be a whole number, not text" {
		t.Errorf("got %q", got)
	}
}

func TestTextKeepsOtherErrors(t *testing.T) {
	var v outerPatch
	err := json.Unmarshal([]byte(`{"limit":`), &v)
	if got := Text(err, &v); got != err.Error() {
		t.Errorf("got %q, want %q", got, err.Error())
	}
}

func TestEndsEarlyOnlyForInputThatStopsWhereMoreCouldFollow(t *testing.T) {
	for body, want := range map[string]bool{
		``:             true,
		"  \n":         true,
		`{`:            true,
		"{\"a\": 1,\n": true,
		`{"a":"x`:      true,
		`[1, 2`:        true,
		`{"a":1} {`:    false,
		`{"a":1} x`:    false,
		`[1,x`:         false,
		`{"a" 1`:       false,
		`[1,]`:         false,
		`[t`:           false,
		`1.`:           false,
		`-`:            false,
		`{"a":"\`:      false,
		`{"a":1}`:      false,
	} {
		if got := EndsEarly([]byte(body)); got != want {
			t.Errorf("EndsEarly(%q) = %v, want %v", body, got, want)
		}
	}
}
