package protocol

import (
	"bytes"
	"io"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func plainText(path string) string { return "text of " + path }

func awkwardText(path string) string { return "é\"\\/\n\t \U0001F600<&>" + path }

func TestEventWireRoundTripKeepsEveryField(t *testing.T) {
	for name, text := range map[string]func(string) string{"plain": plainText, "awkward": awkwardText} {
		t.Run(name, func(t *testing.T) {
			ev, _ := filledEvent[llm.Event](t, text)
			reply := Reply{Event: ev}

			readers := map[string]func(io.Reader, any) error{
				"ReadFrame":   ReadFrame,
				"FrameReader": func(r io.Reader, v any) error { return NewFrameReader(r).Read(v) },
			}
			for rname, read := range readers {
				t.Run(rname, func(t *testing.T) {
					var wire bytes.Buffer
					if err := WriteFrame(&wire, ev); err != nil {
						t.Fatal(err)
					}
					var gotEvent llm.Event
					if err := read(&wire, &gotEvent); err != nil {
						t.Fatal(err)
					}
					assertSameFields(t, gotEvent, ev)

					wire.Reset()
					if err := WriteFrame(&wire, reply); err != nil {
						t.Fatal(err)
					}
					var gotReply Reply
					if err := read(&wire, &gotReply); err != nil {
						t.Fatal(err)
					}
					assertSameFields(t, gotReply.Event, ev)
				})
			}
		})
	}
}

func assertSameFields(t *testing.T, got, want llm.Event) {
	t.Helper()
	g, w := reflect.ValueOf(got), reflect.ValueOf(want)
	for i := range g.NumField() {
		name := g.Type().Field(i).Name
		if !reflect.DeepEqual(g.Field(i).Interface(), w.Field(i).Interface()) {
			t.Errorf("Event.%s did not survive the wire:\n got %#v\nwant %#v", name, g.Field(i).Interface(), w.Field(i).Interface())
		}
	}
}
