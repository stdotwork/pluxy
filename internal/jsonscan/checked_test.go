package jsonscan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func forgetChecked() {
	checkedBodies.Lock()
	clear(checkedBodies.kept)
	checkedBodies.kept, checkedBodies.size = nil, 0
	checkedBodies.Unlock()
}

func remembered(data []byte) bool {
	known, _ := checked(data)
	return known
}

var padding = strings.Repeat("x", checkedMin)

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

func TestCheckedBodyChangedInPlaceIsCheckedAgain(t *testing.T) {
	forgetChecked()
	body := largeObject()
	if !Valid(body) || !remembered(body) {
		t.Fatal("a valid body was not remembered")
	}
	body[len(body)/2] = '"'
	if remembered(body) || Valid(body) {
		t.Error("a body changed in place after it was checked passed as checked")
	}
	if _, ok := AppendObject(nil, body); ok {
		t.Error("AppendObject accepted a body changed in place after it was checked")
	}
}

func FuzzRememberedInputDecodesAsAFreshOne(f *testing.F) {
	for _, s := range []string{`1`, `"a\"b\\c\u00e9"`, `{"a":[1,{"b":null}],"c":"\n"}`, `[ 1 , 2 ]`, `{"type":"text","Type":1}`, `null`, `{"a":1,"a":2}`, ` {} `} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, value []byte) {
		if !json.Valid(value) {
			return
		}
		for _, body := range [][]byte{
			[]byte(`{"v":` + string(value) + `,"pad":"` + padding + `"}`),
			[]byte(" \n{ \"pad\" : \"" + padding + "\" ,\t\"v\": " + string(value) + " }\n"),
			[]byte(`[` + string(value) + `,"` + padding + `"]`),
		} {
			compareColdAndWarm(t, body)
		}
	})
}

type decodeResult struct {
	members []Member
	ok      bool
	asMap   map[string]json.RawMessage
	mapErr  string
	asAny   any
	anyErr  string
	asTyped struct {
		V   string          `json:"v"`
		Pad json.RawMessage `json:"pad"`
	}
	typedErr string
}

func decodeAll(body []byte) decodeResult {
	var r decodeResult
	dst := []Member{{Key: []byte(`"prefilled"`)}}
	r.members, r.ok = AppendObject(dst, body)
	r.mapErr = errText(Unmarshal(body, &r.asMap))
	r.anyErr = errText(Unmarshal(body, &r.asAny))
	r.typedErr = errText(Unmarshal(body, &r.asTyped))
	return r
}

func compareColdAndWarm(t *testing.T, body []byte) {
	t.Helper()
	forgetChecked()
	cold := decodeAll(body)
	if !Valid(body) || !remembered(body) {
		t.Fatalf("a valid body of %d bytes was not remembered", len(body))
	}
	warm := decodeAll(body)
	if !reflect.DeepEqual(cold, warm) {
		t.Fatalf("a remembered body decoded differently from a fresh one:\nfresh %+v\nremembered %+v", cold, warm)
	}
}

var countedCalls int

type countingField struct{}

func (*countingField) UnmarshalJSON([]byte) error {
	countedCalls++
	return nil
}

func TestRememberedBodyCallsFieldDecodersAsOften(t *testing.T) {
	body := []byte(`{"counted":{"x":1},"pad":"` + padding + `","n":"not a number"}`)
	decode := func() (int, string) {
		countedCalls = 0
		var v struct {
			Counted countingField `json:"counted"`
			Pad     string        `json:"pad"`
			N       int           `json:"n"`
		}
		err := Unmarshal(body, &v)
		return countedCalls, errText(err)
	}
	forgetChecked()
	freshCalls, freshErr := decode()
	if !Valid(body) || !remembered(body) {
		t.Fatal("a valid body was not remembered")
	}
	warmCalls, warmErr := decode()
	if freshErr == "<nil>" || freshErr != warmErr || freshCalls != warmCalls {
		t.Errorf("fresh: %d calls, error %q; remembered: %d calls, error %q", freshCalls, freshErr, warmCalls, warmErr)
	}
}

func TestCheckedKeepsSmallAndHugeBodiesOutAndStaysInBudget(t *testing.T) {
	forgetChecked()
	if !Valid([]byte(`{"a":1}`)) || remembered([]byte(`{"a":1}`)) {
		t.Error("a small body was remembered")
	}
	huge := []byte(`"` + strings.Repeat("x", checkedMax) + `"`)
	if !Valid(huge) || remembered(huge) {
		t.Error("a body over the size limit was remembered")
	}
	for i := range 2 * checkedBudget / (1 << 20) {
		body := []byte(fmt.Sprintf(`{"i":%d,"pad":"%s"}`, i, strings.Repeat("x", 1<<20)))
		if !Valid(body) {
			t.Fatal("valid")
		}
	}
	checkedBodies.Lock()
	size, n := checkedBodies.size, len(checkedBodies.kept)
	checkedBodies.Unlock()
	if size > checkedBudget || n == 0 {
		t.Errorf("the memo keeps %d bytes in %d bodies, want at most %d", size, n, checkedBudget)
	}
}

func TestCheckedIsSafeUnderConcurrentUse(t *testing.T) {
	forgetChecked()
	var bodies [][]byte
	var want []decodeResult
	for i := range 8 {
		body := []byte(fmt.Sprintf(`{"i":%d,"v":[1,"two",{"three":3}],"pad":"%s"}`, i, padding))
		bodies = append(bodies, body)
		want = append(want, decodeAll(body))
	}
	forgetChecked()
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for round := range 20 {
				k := (g + round) % len(bodies)
				if got := decodeAll(bodies[k]); !reflect.DeepEqual(got, want[k]) {
					t.Errorf("body %d decoded differently under concurrent use", k)
					return
				}
				if round%5 == 0 {
					forgetChecked()
				}
			}
		})
	}
	wg.Wait()
}
