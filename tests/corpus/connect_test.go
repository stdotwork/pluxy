package corpus

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestConnectRoundTrip(t *testing.T) {
	in := `{"1":{"1":"chisel","3":"token"},"3":[{"2":1,"3":"Hi"},{"2":2,"3":"Hello","12":{"bytes":"/w=="}}],"8":{"2":64000,"5":{"double":0.25},"9":{"fixed32":7}},"21":"swe-2-high"}`
	frames, err := encodeConnect([]ConnectFrame{{Message: json.RawMessage(in)}, {End: json.RawMessage(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	end := frames[len(frames)-7:]
	if end[0] != 2 || end[4] != 2 || string(end[5:]) != "{}" {
		t.Fatalf("end frame %q", end)
	}
	schema := &ProtoSchema{Messages: []string{"1", "3", "8"}, Repeated: []string{"3"}}
	got, ok := decodeConnectRequest(frames[:len(frames)-7], true, schema)
	if !ok {
		t.Fatal("the data frame did not decode")
	}
	var want any
	_ = json.Unmarshal([]byte(in), &want)
	g, _ := json.Marshal(got)
	var gotAny any
	_ = json.Unmarshal(g, &gotAny)
	if !reflect.DeepEqual(gotAny, want) {
		t.Errorf("decoded\n %s\nwant\n %s", g, in)
	}
}

func TestConnectWireTypes(t *testing.T) {
	schema := &ProtoSchema{}
	varint, _ := decodeConnectRequest([]byte{0x08, 0x01}, false, schema)
	fixed, _ := decodeConnectRequest([]byte{0x0d, 0x01, 0x00, 0x00, 0x00}, false, schema)
	a, _ := json.Marshal(varint)
	b, _ := json.Marshal(fixed)
	if string(a) == string(b) {
		t.Errorf("varint %s and fixed32 %s decode the same", a, b)
	}
}
