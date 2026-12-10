package sdk

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestBodyWriterKeepsCharactersWhole(t *testing.T) {
	var buf bytes.Buffer
	s := &Stream{w: &buf}
	if err := s.StartBody(llm.FormatOpenAIImagesGenerations, "text/event-stream"); err != nil {
		t.Fatal(err)
	}
	text := "data: café 🙂 ok\n\n"
	bw := s.BodyWriter()
	for i := 0; i < len(text); i += 3 {
		if _, err := bw.Write([]byte(text[i:min(i+3, len(text))])); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := bw.Write([]byte("\xe2\x82")); err != nil {
		t.Fatal(err)
	}
	if err := bw.Close(); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for buf.Len() > 0 {
		var r protocol.Reply
		if err := protocol.ReadFrame(&buf, &r); err != nil {
			t.Fatal(err)
		}
		if r.Event.Type != llm.EventNative {
			continue
		}
		var piece string
		if err := json.Unmarshal(r.Event.Raw, &piece); err != nil {
			t.Fatal(err)
		}
		if strings.ContainsRune(piece, '\uFFFD') && !strings.HasSuffix(got.String()+piece, "\uFFFD") {
			t.Fatalf("piece %q holds a broken character", piece)
		}
		got.WriteString(piece)
	}
	rest, ok := strings.CutPrefix(got.String(), text)
	if !ok || rest == "" || strings.Trim(rest, "\uFFFD") != "" {
		t.Fatalf("body = %q, want %q and U+FFFD", got.String(), text)
	}
}

func TestStartReplySendsStatusAndHeaders(t *testing.T) {
	var buf bytes.Buffer
	s := &Stream{w: &buf}
	reply := llm.EndpointReply{ContentType: "video/mp4", Status: 202, Headers: map[string]string{"content-disposition": "attachment"}}
	if err := s.StartReply(llm.FormatOpenAIREST, reply); err != nil {
		t.Fatal(err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(&buf, &r); err != nil {
		t.Fatal(err)
	}
	var got llm.EndpointReply
	if err := json.Unmarshal(r.Event.Response.Raw, &got); err != nil || got.Status != 202 || got.Headers["content-disposition"] != "attachment" || got.ContentType != "video/mp4" {
		t.Fatalf("raw = %s, %v", r.Event.Response.Raw, err)
	}
}

func TestStartReplyRefusesAStatusCoreDoesNotSend(t *testing.T) {
	for _, status := range []int{203, 206, 302, 500, -1} {
		var buf bytes.Buffer
		s := &Stream{w: &buf}
		if err := s.StartReply(llm.FormatOpenAIREST, llm.EndpointReply{ContentType: "a/b", Status: status}); err == nil || buf.Len() != 0 {
			t.Errorf("status %d: err = %v, %d bytes sent", status, err, buf.Len())
		}
	}
	for _, status := range []int{0, 200, 201, 202, 204} {
		var buf bytes.Buffer
		if err := (&Stream{w: &buf}).StartReply(llm.FormatOpenAIREST, llm.EndpointReply{ContentType: "a/b", Status: status}); err != nil {
			t.Errorf("status %d: %v", status, err)
		}
	}
}

func TestStartReplyLowerCasesHeaderNames(t *testing.T) {
	var buf bytes.Buffer
	s := &Stream{w: &buf}
	reply := llm.EndpointReply{ContentType: "video/mp4", Headers: map[string]string{"Content-Disposition": "attachment"}}
	if err := s.StartReply(llm.FormatOpenAIREST, reply); err != nil {
		t.Fatal(err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(&buf, &r); err != nil {
		t.Fatal(err)
	}
	var got llm.EndpointReply
	if err := json.Unmarshal(r.Event.Response.Raw, &got); err != nil || got.Headers["content-disposition"] != "attachment" || len(got.Headers) != 1 {
		t.Fatalf("raw = %s, %v", r.Event.Response.Raw, err)
	}
	if reply.Headers["Content-Disposition"] != "attachment" {
		t.Fatal("the caller's map was changed")
	}
}

func TestStartReplyPrefersTheLowerCaseName(t *testing.T) {
	for range 20 {
		var buf bytes.Buffer
		s := &Stream{w: &buf}
		reply := llm.EndpointReply{ContentType: "video/mp4", Headers: map[string]string{"Content-Disposition": "upper", "content-disposition": "lower"}}
		if err := s.StartReply(llm.FormatOpenAIREST, reply); err != nil {
			t.Fatal(err)
		}
		var r protocol.Reply
		if err := protocol.ReadFrame(&buf, &r); err != nil {
			t.Fatal(err)
		}
		var got llm.EndpointReply
		if err := json.Unmarshal(r.Event.Response.Raw, &got); err != nil || got.Headers["content-disposition"] != "lower" {
			t.Fatalf("raw = %s, %v", r.Event.Response.Raw, err)
		}
	}
}
