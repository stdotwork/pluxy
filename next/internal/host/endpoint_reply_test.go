package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func endpointReplyFake(minor int) {
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	exitWhenStdinCloses()
	for {
		conn, err := ln.Accept()
		if err != nil {
			os.Exit(0)
		}
		go func() {
			defer conn.Close()
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult},
					Info: &protocol.Info{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor,
						Operations: []string{protocol.OpGenerate, protocol.OpEndpoint}}})
			case protocol.OpEndpoint:
				raw := `{"content_type":"video/mp4","status":202,"headers":{"content-disposition":"attachment"}}`
				if call.Request.Model == "bad" {
					raw = `{"content_type":"video/mp4","status":"202"}`
				}
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventResponseStart,
					Response: &llm.ResponseInfo{Format: llm.FormatOpenAIREST, Raw: json.RawMessage(raw)}}})
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventNative, Raw: json.RawMessage(`"mp4"`)}})
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}})
			}
		}()
	}
}

func endpointReplyStart(t *testing.T, minor int, model string) llm.Event {
	t.Helper()
	ext, err := Start(filepath.Join(fakePackage(t, fmt.Sprintf("endpoint-reply-%d", minor)), ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	req := llm.Request{Model: model, Native: &llm.Native{Format: llm.FormatOpenAIREST, Body: []byte(`{}`)}}
	s := ext.Endpoint(context.Background(), protocol.Account{ID: "a"}, req)
	defer s.Close()
	return s.Next()
}

func TestEndpointCallStripsStatusAndHeadersBelowMinor55(t *testing.T) {
	ev := endpointReplyStart(t, protocol.EndpointStatusMinor-1, "ok")
	if ev.Type != llm.EventResponseStart || string(ev.Response.Raw) != `{"content_type":"video/mp4"}` {
		t.Fatalf("minor 54: %+v", ev)
	}
	ev = endpointReplyStart(t, protocol.EndpointStatusMinor, "ok")
	if ev.Type != llm.EventResponseStart || !strings.Contains(string(ev.Response.Raw), `"status":202`) || !strings.Contains(string(ev.Response.Raw), "content-disposition") {
		t.Fatalf("minor %d: %+v", protocol.EndpointStatusMinor, ev)
	}
}

func TestEndpointCallRefusesAWronglyTypedStatusFromMinor55(t *testing.T) {
	ev := endpointReplyStart(t, protocol.EndpointStatusMinor, "bad")
	if ev.Type != llm.EventError || ev.Error.Code != llm.CodeExtensionProtocol || !strings.Contains(ev.Error.Message, "status") {
		t.Fatalf("got %+v", ev)
	}
}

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
