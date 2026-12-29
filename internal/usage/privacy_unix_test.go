//go:build !windows

package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUsageOwnerOnlyModes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "usage")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
	s, err := openStore(Options{Dir: dir}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Add(Event{Timestamp: c.now(), Account: "account", KeyID: "key"})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	sumDir := filepath.Join(dir, summarySubdir)
	sumPath := filepath.Join(sumDir, "2026-11-18"+summarySuffix)
	if err := writeSummaryFileAtomic(sumDir, sumPath, &daySummaryFile{V: summaryVersion, Day: "2026-11-18", Rows: []summaryRow{}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		path string
		want os.FileMode
	}{
		{"usage folder", dir, 0o700},
		{"day file", filepath.Join(dir, "2026-11-19"+daySuffix), 0o600},
		{"seq mark", filepath.Join(dir, seqFile), 0o600},
		{"summary folder", sumDir, 0o700},
		{"summary file", sumPath, 0o600},
	} {
		info, err := os.Stat(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != tc.want {
			t.Errorf("%s mode = %o, want %o", tc.name, got, tc.want)
		}
	}
}

func TestUnreadableLateDay(t *testing.T) {
	now := time.Date(2026, 12, 29, 23, 58, 0, 0, time.UTC)
	dir := t.TempDir()
	old := now.AddDate(0, 0, -7)
	path := filepath.Join(dir, old.Format(dayLayout)+daySuffix)
	appendEvents(t, filepath.Join(dir, now.Format(dayLayout)+daySuffix), Event{Seq: 1, Timestamp: now, Model: "today"})
	appendEvents(t, path, Event{Seq: 2, Timestamp: old, Model: "delayed"})
	if err := os.WriteFile(filepath.Join(dir, seqFile), []byte(`{"v":1,"seq":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if file, err := os.Open(path); err == nil {
		file.Close()
		t.Skip("permission changes have no effect")
	}
	s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n := s.Add(Event{Timestamp: now, Model: "next"}); n != 3 {
		t.Fatalf("next %d", n)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	p := s.EventsBefore(Filter{}, 3, 1)
	if len(p.Events) != 1 || p.Next != 2 {
		t.Fatalf("restored file seqs %v", seqs(p))
	}
}
