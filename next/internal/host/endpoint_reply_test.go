package host

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestEndpointReplyStatusAndHeadersNeedMinor55(t *testing.T) {
	raw := json.RawMessage(`{"content_type":"video/mp4","status":202,"headers":{"content-disposition":"attachment"}}`)
	old := &Extension{info: protocol.Info{ProtocolMinor: protocol.EndpointStatusMinor - 1}}
	got, err := old.endpointReplyRaw(raw)
	if err != nil || string(got) != `{"content_type":"video/mp4"}` {
		t.Errorf("minor %d: %s, %v; want the content type only", protocol.EndpointStatusMinor-1, got, err)
	}
	current := &Extension{info: protocol.Info{ProtocolMinor: protocol.EndpointStatusMinor}}
	got, err = current.endpointReplyRaw(raw)
	if err != nil || string(got) != string(raw) {
		t.Errorf("minor %d: %s, %v; want it unchanged", protocol.EndpointStatusMinor, got, err)
	}
}

func TestEndpointReplyWronglyTypedStatusOrHeadersFail(t *testing.T) {
	current := &Extension{info: protocol.Info{ProtocolMinor: protocol.EndpointStatusMinor}}
	for _, raw := range []string{
		`{"content_type":"a/b","status":"202"}`,
		`{"content_type":"a/b","status":202.5}`,
		`{"content_type":"a/b","headers":["x"]}`,
		`{"content_type":"a/b","headers":{"content-disposition":1}}`,
	} {
		if _, err := current.endpointReplyRaw(json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), "status") || !strings.Contains(err.Error(), "headers") {
			t.Errorf("%s: err = %v", raw, err)
		}
	}
}
