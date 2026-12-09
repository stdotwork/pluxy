package manage

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

type InnerPatch struct {
	Limit *int64 `json:"limit"`
}

type outerPatch struct {
	*InnerPatch
	Parts []struct {
		On bool `json:"on"`
	} `json:"parts"`
	Named map[string]uint `json:"named"`
}

func TestDecodeJSONNamesAWrongKindByItsJSONPath(t *testing.T) {
	for body, want := range map[string]string{
		`{"limit":2.5}`:            "request body: limit must be a whole number, not 2.5",
		`{"parts":[{"on":"yes"}]}`: "request body: parts.on must be true or false, not text",
		`{"named":{"a":-1}}`:       "request body: named must be a whole number of 0 or more, not -1",
		`{"parts":{}}`:             "request body: parts must be a list, not an object",
		`[]`:                       "request body: must be an object, not a list",
	} {
		rec := httptest.NewRecorder()
		var v outerPatch
		if DecodeJSON(rec, []byte(body), &v) {
			t.Fatalf("%s decoded", body)
		}
		var got struct {
			Error struct{ Code, Message string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 400 || got.Error.Code != "invalid_request" || got.Error.Message != want {
			t.Errorf("%s: %d %+v, want %q", body, rec.Code, got.Error, want)
		}
	}
}
