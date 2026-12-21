package jsonscan

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func forgetChecked() {
	checkedBodies.Lock()
	clear(checkedBodies.keys[:])
	checkedBodies.Unlock()
}

func largeObject() []byte {
	return []byte(`{"model":"m","stream":true,"messages":[` + strings.Repeat(`{"role":"user","content":"`+strings.Repeat("x", 100)+`"},`, 400) + `{"role":"user","content":"end"}],"n":1}`)
}

func TestCheckedBodyStillRejectsAChangedCopy(t *testing.T) {
	forgetChecked()
	body := largeObject()
	if !Valid(body) {
		t.Fatal("the body is valid JSON")
	}
	bad := bytes.Clone(body)
	bad[len(bad)/2] = '"'
	if Valid(bad) {
		t.Error("Valid accepted a broken copy of a body it had checked")
	}
	if _, ok := AppendObject(nil, bad); ok {
		t.Error("AppendObject accepted a broken copy of a body it had checked")
	}
	var m map[string]json.RawMessage
	if Unmarshal(bad, &m) == nil {
		t.Error("Unmarshal accepted a broken copy of a body it had checked")
	}
}

func TestCheckedBodyDecodesAsAFreshOne(t *testing.T) {
	body := largeObject()
	forgetChecked()
	fresh, ok := AppendObject(nil, body)
	if !ok {
		t.Fatal("AppendObject refused a valid object")
	}
	if known, _ := checked(body); !known {
		t.Fatal("a body AppendObject accepted was not remembered")
	}
	again, ok := AppendObject(nil, body)
	if !ok || !reflect.DeepEqual(fresh, again) {
		t.Errorf("a remembered body gave other members:\n%v\n%v", fresh, again)
	}
	var first, second map[string]json.RawMessage
	if err := Unmarshal(body, &first); err != nil {
		t.Fatal(err)
	}
	if err := Unmarshal(body, &second); err != nil || !reflect.DeepEqual(first, second) {
		t.Errorf("a remembered body decoded differently: %v", err)
	}
}

func TestCheckedBodyWithAWrongTypeFailsAsAFreshOne(t *testing.T) {
	body := largeObject()
	type wrong struct {
		Model    string `json:"model"`
		Stream   string `json:"stream"`
		Messages []struct {
			Role string `json:"role"`
		} `json:"messages"`
		N int `json:"n"`
	}
	forgetChecked()
	var fresh wrong
	freshErr := Unmarshal(body, &fresh)
	if !Valid(body) {
		t.Fatal("the body is valid JSON")
	}
	var remembered wrong
	rememberedErr := Unmarshal(body, &remembered)
	if freshErr == nil || rememberedErr == nil || freshErr.Error() != rememberedErr.Error() {
		t.Errorf("errors differ: fresh %v, remembered %v", freshErr, rememberedErr)
	}
	if !reflect.DeepEqual(fresh, remembered) {
		t.Errorf("a remembered body left other values after a failed decode:\n%+v\n%+v", fresh, remembered)
	}
}

func TestSmallBodiesAreNotRemembered(t *testing.T) {
	forgetChecked()
	small := []byte(`{"a":1}`)
	if !Valid(small) {
		t.Fatal("valid")
	}
	if known, key := checked(small); known || key != (checkedKey{}) {
		t.Error("a small body was remembered")
	}
}
