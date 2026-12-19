package protocol

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestReadFrameLimitRefusesALongerFrameUnread(t *testing.T) {
	var b bytes.Buffer
	if err := WriteFrame(&b, RouteResult{Type: TypeRouteResult, ID: "c-1", Error: strings.Repeat("x", MaxRouteResult)}); err != nil {
		t.Fatal(err)
	}
	size := b.Len()
	var res RouteResult
	if err := ReadFrameLimit(&b, &res, MaxRouteResult); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if b.Len() != size-4 {
		t.Errorf("read %d bytes of the body", size-4-b.Len())
	}
	b.Reset()
	if err := WriteFrame(&b, RouteResult{Type: TypeRouteResult, ID: "c-2", Order: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	if err := ReadFrameLimit(&b, &res, MaxRouteResult); err != nil || res.ID != "c-2" {
		t.Fatalf("res %+v err %v", res, err)
	}
}
