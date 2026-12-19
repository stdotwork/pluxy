package usage

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func failedEvent(ts time.Time, message string, retry *time.Time) Event {
	return Event{ID: "20261119120000-9f2c0a5b7d4e1830", Timestamp: ts, Endpoint: "/v1/chat/completions", Model: "m", Failed: true,
		Status: 429, ErrorCode: "quota", Error: message, RetryAt: retry, LatencyMS: 5}
}

func TestErrorTextScrubsFlattensAndCaps(t *testing.T) {
	if got := ErrorText("  rate limited\r\n  try \t later \n"); got != "rate limited try later" {
		t.Errorf("flattened = %q", got)
	}
	if got := ErrorText("bad key sk-abcdefghijklmnop1234 given"); strings.Contains(got, "abcdefghijkl") || !strings.Contains(got, "bad key") {
		t.Errorf("scrubbed = %q", got)
	}
	long := strings.Repeat("é", MaxErrorRunes+50)
	got := ErrorText(long)
	if n := len([]rune(got)); n != MaxErrorRunes || !strings.HasSuffix(got, "…") {
		t.Errorf("capped to %d runes, %q", n, got[len(got)-8:])
	}
	if got := ErrorText(strings.Repeat("a", MaxErrorRunes)); len([]rune(got)) != MaxErrorRunes || strings.HasSuffix(got, "…") {
		t.Errorf("a message of exactly the cap was cut: %d runes", len([]rune(got)))
	}
	if got := ErrorText("bad \x1b[2J\x1b]0;pwned\a thing \u202eevil\u200b\u2028end"); got != "bad [2J]0;pwned thing evil end" {
		t.Errorf("control and format characters kept: %q", got)
	}
	if got := ErrorText(""); got != "" {
		t.Errorf("empty = %q", got)
	}
}

func TestFailureDetailSurvivesRestartExportAndImport(t *testing.T) {
	dir := t.TempDir()
	c := &clock{t: transferNow}
	s, err := openStore(Options{Dir: dir}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	retry := transferDay(0, 11).Add(2 * time.Hour)
	s.Add(failedEvent(transferDay(0, 9), "All credentials for model m are cooling down", &retry))
	s.Add(failedEvent(transferDay(0, 10), "", nil))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openTransferStore(t, dir, nil)
	exported := exportLines(t, s, Filter{})
	got := decodeLines(t, exported)
	if len(got) != 2 || got[0].Error != "All credentials for model m are cooling down" || got[0].RetryAt == nil || !got[0].RetryAt.Equal(retry) {
		t.Fatalf("after reopening: %+v", got)
	}
	if got[1].Error != "" || got[1].RetryAt != nil {
		t.Errorf("an event with no detail gained some: %+v", got[1])
	}
	if !strings.Contains(string(exported), `"retry_at":"`+retry.UTC().Format(time.RFC3339)+`"`) {
		t.Errorf("export does not carry retry_at in RFC 3339: %s", exported)
	}
	if lines := strings.Split(strings.TrimSpace(string(exported)), "\n"); strings.Contains(lines[1], `"error":`) || strings.Contains(lines[1], "retry_at") {
		t.Errorf("empty detail is not omitted: %s", lines[1])
	}

	dst := openTransferStore(t, t.TempDir(), nil)
	if res, err := dst.Import(got); err != nil || res.Imported != 2 {
		t.Fatalf("import %+v, %v", res, err)
	}
	if again := decodeLines(t, exportLines(t, dst, Filter{})); !reflect.DeepEqual(withoutSeq(again), withoutSeq(got)) {
		t.Errorf("imported records differ\n got %+v\nwant %+v", again, got)
	}
}

func TestImportCleansAnErrorTheWayRecordingDoes(t *testing.T) {
	dst := openTransferStore(t, t.TempDir(), nil)
	in := failedEvent(transferDay(0, 9), "bad key sk-abcdefghijklmnop1234\nsecond line "+strings.Repeat("x ", 400), nil)
	if res, err := dst.Import([]Event{in}); err != nil || res.Imported != 1 {
		t.Fatalf("import %+v, %v", res, err)
	}
	got := decodeLines(t, exportLines(t, dst, Filter{}))
	if len(got) != 1 || got[0].Error != ErrorText(in.Error) || strings.Contains(got[0].Error, "abcdefghijkl") || strings.Contains(got[0].Error, "\n") ||
		len([]rune(got[0].Error)) > MaxErrorRunes {
		t.Errorf("imported error = %q", got[0].Error)
	}
}
