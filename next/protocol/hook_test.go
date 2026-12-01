package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRawFrameRoundTrip(t *testing.T) {
	for _, n := range []int{1, 2, 4095, 4096, 1 << 20} {
		body := bytes.Repeat([]byte{'a', 0, '\n', 0xff}, n/4+1)[:n]
		var buf bytes.Buffer
		if err := WriteRaw(&buf, body); err != nil {
			t.Fatalf("%d bytes: WriteRaw: %v", n, err)
		}
		if buf.Len() != 4+n || binary.BigEndian.Uint32(buf.Bytes()) != uint32(n) {
			t.Fatalf("%d bytes: wrote %d bytes with header %x, want a 4-byte length and the body as it is", n, buf.Len(), buf.Bytes()[:4])
		}
		got, err := ReadRaw(&buf, n)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("%d bytes: ReadRaw = %d bytes, %v", n, len(got), err)
		}
		if buf.Len() != 0 {
			t.Errorf("%d bytes: %d bytes left after the frame", n, buf.Len())
		}
	}
}

func TestRawFramesFollowJSONFramesOnOneStream(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFrame(&buf, HookCall{Type: TypeHookCall, ID: "1", BodyBytes: 3}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRaw(&buf, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := WriteFrame(&buf, HookResult{Type: TypeHookResult, ID: "1", Action: HookContinue}); err != nil {
		t.Fatal(err)
	}
	var call HookCall
	if err := ReadFrame(&buf, &call); err != nil || call.BodyBytes != 3 {
		t.Fatalf("ReadFrame = %+v, %v", call, err)
	}
	if body, err := ReadRaw(&buf, call.BodyBytes); err != nil || string(body) != "abc" {
		t.Fatalf("ReadRaw = %q, %v", body, err)
	}
	var res HookResult
	if err := ReadFrame(&buf, &res); err != nil || res.Action != HookContinue {
		t.Fatalf("ReadFrame = %+v, %v", res, err)
	}
}

func TestReadRawRefusesWhatWasNotAnnounced(t *testing.T) {
	frame := func(n uint32, body string) *bytes.Reader {
		var head [4]byte
		binary.BigEndian.PutUint32(head[:], n)
		return bytes.NewReader(append(head[:], body...))
	}
	for _, tc := range []struct {
		name string
		r    io.Reader
		want int
		is   error
		text string
	}{
		{"a longer frame", frame(5, "abcde"), 3, nil, "5 bytes where 3 were announced"},
		{"a shorter frame", frame(2, "ab"), 3, nil, "2 bytes where 3 were announced"},
		{"a frame over the limit", frame(MaxFrame+1, ""), MaxFrame + 1, ErrFrameTooLarge, ""},
		{"a body cut short", frame(5, "ab"), 5, io.ErrUnexpectedEOF, "truncated raw frame"},
		{"no body at all", frame(5, ""), 5, io.ErrUnexpectedEOF, "truncated raw frame"},
		{"a header cut short", strings.NewReader("\x00\x00"), 5, io.ErrUnexpectedEOF, ""},
		{"nothing", strings.NewReader(""), 5, io.EOF, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadRaw(tc.r, tc.want)
			if err == nil {
				t.Fatal("ReadRaw returned no error")
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("error %v, want %v", err, tc.is)
			}
			if tc.text != "" && !strings.Contains(err.Error(), tc.text) {
				t.Errorf("error %q, want it to say %q", err, tc.text)
			}
		})
	}
}

func TestReadRawDoesNotAllocateForAnUnannouncedSize(t *testing.T) {
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], MaxFrame)
	allocs := testing.AllocsPerRun(5, func() {
		if _, err := ReadRaw(bytes.NewReader(head[:]), 10); err == nil {
			t.Fatal("ReadRaw accepted a frame of another size")
		}
	})
	if allocs > 10 {
		t.Errorf("a refused frame cost %v allocations", allocs)
	}
}

func TestWriteRawRefusesWhatIsOverTheLimit(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteRaw(&buf, make([]byte, MaxFrame+1)); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("WriteRaw of MaxFrame+1 bytes = %v, want ErrFrameTooLarge", err)
	}
	if buf.Len() != 0 {
		t.Errorf("WriteRaw wrote %d bytes before refusing", buf.Len())
	}
}

func TestWriteRawAllowsAFrameOfTheLimit(t *testing.T) {
	body := make([]byte, MaxFrame)
	got, err := ReadRaw(func() io.Reader {
		var buf bytes.Buffer
		if err := WriteRaw(&buf, body); err != nil {
			t.Fatalf("WriteRaw of MaxFrame bytes: %v", err)
		}
		return &buf
	}(), MaxFrame)
	if err != nil || len(got) != MaxFrame {
		t.Fatalf("ReadRaw = %d bytes, %v", len(got), err)
	}
}

func TestWriteRawOfNothingIsAnEmptyFrame(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteRaw(&buf, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadRaw(&buf, 0); err != nil || len(got) != 0 {
		t.Fatalf("ReadRaw = %q, %v", got, err)
	}
}
