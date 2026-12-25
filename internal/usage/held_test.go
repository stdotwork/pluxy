package usage

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEventsWrittenOnAFullDiskAreSavedOnceItHasRoom(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	dir := t.TempDir()
	var full atomic.Bool
	var lines []string
	s, err := openStore(Options{Dir: dir}, nil, func(_ string, line []byte) error {
		if full.Load() {
			return errors.New("no space left on device")
		}
		lines = append(lines, string(line))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	add := func(models ...string) {
		for _, m := range models {
			s.Add(Event{Timestamp: time.Now(), Model: m})
		}
		s.Flush()
	}
	unsaved := func() uint64 { return s.Summarize(Filter{}, time.Minute, 1).WriteErrors }
	add("before")
	full.Store(true)
	add("first", "second")
	if n := unsaved(); n != 2 {
		t.Errorf("on a full disk write_errors = %d, want the 2 events that wait", n)
	}
	full.Store(false)
	add("after")
	if n := unsaved(); n != 0 {
		t.Errorf("once the disk has room write_errors = %d, want 0", n)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	order := []string{"before", "first", "second", "after"}
	if len(lines) != len(order) {
		t.Fatalf("%d events are on disk, want %d:\n%s", len(lines), len(order), strings.Join(lines, ""))
	}
	for i, m := range order {
		if !strings.Contains(lines[i], `"model":"`+m+`"`) {
			t.Errorf("event %d on disk is %s, want %s", i, lines[i], m)
		}
	}
}

func TestHeldEventsKeepTheNewestAndCountTheRest(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	s, err := openStore(Options{Dir: filepath.Join(t.TempDir(), "usage")}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	h := &heldEvents{s: s, most: 2, w: &dayWriter{writeLine: func(string, []byte) error { return errors.New("no space left on device") }}}
	for _, m := range []string{"a", "b", "c"} {
		h.add(Event{Timestamp: time.Now(), Model: m})
	}
	if len(h.events) != 2 || h.events[0].Model != "b" || s.writeErrs.Load() != 1 || s.unwritten.Load() != 2 {
		t.Errorf("held %+v, %d lost, %d waiting; want b and c, 1 and 2", h.events, s.writeErrs.Load(), s.unwritten.Load())
	}
}
