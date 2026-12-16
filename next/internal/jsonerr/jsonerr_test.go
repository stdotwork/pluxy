package jsonerr

import (
	"encoding/json"
	"net/netip"
	"strings"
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

type hooked struct{}

func (*hooked) UnmarshalJSON(b []byte) error {
	var inner struct {
		N int `json:"n"`
	}
	return json.Unmarshal(b, &inner)
}

type outerPatch struct {
	*InnerPatch
	Tagged `json:"tagged"`
	Label
	Parts []struct {
		On bool `json:"on"`
	} `json:"parts"`
	Named  map[string]uint   `json:"named"`
	Addr   netip.Addr        `json:"addr"`
	Count  uint8             `json:"count"`
	Groups map[string]Tagged `json:"groups"`
	Grid   [][]Tagged        `json:"grid"`
	Hook   hooked            `json:"hook"`
}

func TestTextNamesAWrongKindByItsJSONPath(t *testing.T) {
	for body, want := range map[string]string{
		`{"limit":2.5}`:                        "limit must be a whole number, not 2.5",
		`{"limit":99999999999999999999}`:       "limit is out of range: 99999999999999999999",
		`{"limit":1e3}`:                        "limit must be a whole number, not 1e3",
		`{"count":-1}`:                         "count must be a whole number of 0 or more, not -1",
		`{"count":300}`:                        "count is out of range: 300",
		`{"tagged":{"x":"s"}}`:                 "tagged.x must be a whole number, not text",
		`{"Label":1}`:                          "Label must be text, not a number",
		`{"parts":[{"on":"yes"}]}`:             "parts.on must be true or false, not text",
		`{"named":{"a":-1}}`:                   "named must be a whole number of 0 or more, not -1",
		`{"parts":{}}`:                         "parts must be a list, not an object",
		`{"addr":1}`:                           "addr must be text, not a number",
		`[]`:                                   "must be an object, not a list",
		`{"LIMIT":2.5}`:                        "limit must be a whole number, not 2.5",
		`{"Count":300}`:                        "count is out of range: 300",
		`{"parts":[{"on":true},{"on":"yes"}]}`: "parts.on must be true or false, not text",
		`{"parts":[{"on":true},{"on":false},{"ON":1}]}`: "parts.on must be true or false, not a number",
		`{"parts":[{"on":{"a":[1]}}]}`:                  "parts.on must be true or false, not an object",
		`{"named":{"count":-1}}`:                        "named must be a whole number of 0 or more, not -1",
		`{"named":{"a":1,"b":-1}}`:                      "named must be a whole number of 0 or more, not -1",
		`{"groups":{"k":{"x":1},"l":{"x":"s"}}}`:        "groups.x must be a whole number, not text",
		`{"groups":{"limit":[]}}`:                       "groups must be an object, not a list",
		`{"grid":[[{"x":1}],[{"x":1},{"x":"s"}]]}`:      "grid.x must be a whole number, not text",
		`{"grid":[[],[1]]}`:                             "grid must be an object, not a number",
		`{"parts":[{"on":true}],"count":-1}`:            "count must be a whole number of 0 or more, not -1",
		`{"tagged":{"y":[1,2]},"addr":1}`:               "addr must be text, not a number",
		"{\n \"limit\" :\n \"s\" }":                     "limit must be a whole number, not text",
		`{"limit":1,"limit":"s"}`:                       "limit must be a whole number, not text",
		"        {\"count\":1,\"limit\":\"s\"}":         "limit must be a whole number, not text",
		`{"limit":1e1000}`:                              "limit must be a whole number, not 1e1000",
		`{"groups":{"a.b":{"x":"s"}}}`:                  "groups.x must be a whole number, not text",
		`{"groups":{"x.limit":{"x":"s"}}}`:              "groups.x must be a whole number, not text",
	} {
		var v outerPatch
		err := json.Unmarshal([]byte(body), &v)
		if err == nil {
			t.Fatalf("%s decoded", body)
		}
		if got := Text(err, &v); got != want {
			t.Errorf("Unmarshal %s: %q, want %q", body, got, want)
		}
		var w outerPatch
		err = json.NewDecoder(strings.NewReader(body)).Decode(&w)
		if got := Text(err, &w); got != want {
			t.Errorf("Decoder %s: %q, want %q", body, got, want)
		}
	}
}

func TestTextNamesWhatGoReportsPastATypeThatDecodesItself(t *testing.T) {
	want := "hook.n must be a whole number, not text"
	if fieldNamesEveryStep {
		want = "n must be a whole number, not text"
	}
	for _, body := range []string{`{"hook":{"n":"s"}}`, `{"count":1,"hook":{"n":"s"}}`} {
		var v outerPatch
		if got := Text(json.Unmarshal([]byte(body), &v), &v); got != want {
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
