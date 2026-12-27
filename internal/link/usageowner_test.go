package link

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func wantUsageBatch(t *testing.T, o *outbox, seq uint64, want ...int) {
	t.Helper()
	m, ok := o.batch()
	if ok != (len(want) > 0) || m.Seq != seq || len(m.Records) != len(want) {
		t.Fatalf("batch from %d with %d records, want %v from %d", m.Seq, len(m.Records), want, seq)
	}
	for i, n := range want {
		if !bytes.Equal(m.Records[i], record(n)()) {
			t.Fatalf("record %d from %d was changed or sent to the wrong home", i, seq)
		}
	}
}

func TestUsageKeepsItsHomeWithoutThePosition(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"missing", ""}, {"truncated", "{"}, {"empty", "{}"}, {"incomplete", `{"home_id":"` + homeID + `","acked":10}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, home := range []string{homeID, otherID} {
				dir := t.TempDir()
				o := newOutbox(dir)
				o.load(homeID)
				o.add(record(1))
				o.leave()
				if tc.body == "" {
					if err := os.Remove(o.pos.path); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(o.pos.path, []byte(tc.body), 0o600); err != nil {
					t.Fatal(err)
				}

				o.load(home)
				if o.pending() != nil {
					t.Fatal("reported a count with a lost position")
				}
				o.add(record(2))
				o = newOutbox(dir)
				o.load(home)
				if home == homeID {
					wantUsageBatch(t, o, 1, 1, 2)
				} else {
					wantUsageBatch(t, o, 1, 2)
				}
			}
		})
	}
}

const oldUsageLine = `{"seq":1,"record":{"n":1}}` + "\n"

func TestUsageUpgradesAnIntactLegacyQueueBeforeReplacingItsPosition(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	if err := errors.Join(os.WriteFile(o.records, []byte(oldUsageLine), 0o600),
		os.WriteFile(o.pos.path, []byte(`{"home_id":"`+homeID+`","acked":0,"sent":0}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	o.load(homeID)
	if count := o.pending(); count == nil || *count != 1 {
		t.Fatal("did not recover a known legacy queue")
	}
	if err := os.Remove(o.pos.path); err != nil {
		t.Fatal(err)
	}
	other := newOutbox(t.TempDir())
	copyUsageFile(t, o.records, other.records)
	other.load(otherID)
	wantUsageBatch(t, other, 0)

	o = newOutbox(dir)
	o.load(homeID)
	wantUsageBatch(t, o, 1, 1)
}

func TestUsageSetsAsideUnverifiedRecordsBeforeSavingANewPosition(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	for _, home := range []string{homeID, otherID} {
		if err := os.WriteFile(o.records, []byte(oldUsageLine), 0o600); err != nil {
			t.Fatal(err)
		}
		o.load(home)
		wantUsageBatch(t, o, 0)
		o.add(record(2))
		o = newOutbox(dir)
		o.load(home)
		wantUsageBatch(t, o, 1, 2)
		o.ack(1)
		o.leave()
	}
	files, err := filepath.Glob(filepath.Join(dir, "home-usage-saved-*"))
	if err != nil || len(files) != 2 {
		t.Fatalf("saved queues = %d, want two distinct files (%v)", len(files), err)
	}
	for _, file := range files {
		if b, err := os.ReadFile(file); err != nil || string(b) != oldUsageLine {
			t.Fatalf("unverified queue was changed (%v)", err)
		}
	}
}

func TestUsageRecoversWhenSeparationWasBlocked(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	o.leave()
	saved := o.records + ".saved"
	block := filepath.Join(o.records, "block")
	if err := errors.Join(os.Rename(o.records, saved), os.Mkdir(o.records, 0o700), os.Mkdir(block, 0o700)); err != nil {
		t.Fatal(err)
	}
	o.load(otherID)
	o.add(record(2))
	o.ack(7)
	wantUsageBatch(t, o, 0)
	if p, _, err := o.pos.load(); err != nil || p.HomeID != homeID {
		t.Fatalf("replaced the old position before separating its records (%v)", err)
	}
	if err := errors.Join(os.Remove(block), os.Remove(o.records), os.Rename(saved, o.records)); err != nil {
		t.Fatal(err)
	}
	wantUsageBatch(t, o, 8, 2)
	o = newOutbox(dir)
	o.load(otherID)
	wantUsageBatch(t, o, 8, 2)
}

func TestUsageRetriesAFailedPositionWriteWithoutLosingNewRecords(t *testing.T) {
	for _, reopen := range []bool{false, true} {
		dir := t.TempDir()
		o := newOutbox(dir)
		o.load(homeID)
		o.add(record(1))
		o.leave()
		if err := errors.Join(os.Remove(o.pos.path), os.Mkdir(o.pos.path, 0o700)); err != nil {
			t.Fatal(err)
		}
		o.load(otherID)
		o.add(record(2))
		wantUsageBatch(t, o, 0)
		if o.pending() != nil {
			t.Fatal("reported a count with an unreadable position")
		}
		if err := os.Remove(o.pos.path); err != nil {
			t.Fatal(err)
		}
		if reopen {
			o = newOutbox(dir)
			o.load(otherID)
		}
		wantUsageBatch(t, o, 1, 2)
	}
}

func TestUsageDoesNotTrustUntaggedRecordsThatAppearAfterMigration(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	if err := appendLine(o.records, []byte(`{"seq":2,"record":{"n":2}}`+"\n")); err != nil {
		t.Fatal(err)
	}
	o = newOutbox(dir)
	o.load(homeID)
	if o.pending() != nil {
		t.Fatal("reported a count with a record of unknown origin")
	}
	wantUsageBatch(t, o, 1, 1)
	o = newOutbox(dir)
	o.load(homeID)
	wantUsageBatch(t, o, 1, 1)
}

func TestUsageRecoversWhenRecordsAndPositionNameDifferentHomes(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	other := newOutbox(t.TempDir())
	other.load(otherID)
	other.add(record(2))
	copyUsageFile(t, other.records, o.records)
	o = newOutbox(dir)
	o.load(otherID)
	wantUsageBatch(t, o, 1, 2)
	o = newOutbox(dir)
	o.load(otherID)
	wantUsageBatch(t, o, 1, 2)
}

func TestUsageNeverMarksAnUnsentRecordSentWhenSavingFails(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	if err := errors.Join(os.Remove(o.pos.path), os.Mkdir(o.pos.path, 0o700)); err != nil {
		t.Fatal(err)
	}
	wantUsageBatch(t, o, 0)
	o.leave()
	if err := os.Remove(o.pos.path); err != nil {
		t.Fatal(err)
	}
	o = newOutbox(dir)
	o.load(homeID)
	wantUsageBatch(t, o, 1, 1)
}

func TestUsageUnlinkedWhileSeparationIsBlockedKeepsBothQueues(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	o.leave()
	old := o.records + ".old"
	if err := errors.Join(os.Rename(o.records, old), os.Mkdir(o.records, 0o700)); err != nil {
		t.Fatal(err)
	}
	o.load(otherID)
	o.add(record(2))
	o.leave()
	files, err := filepath.Glob(filepath.Join(dir, "home-usage-saved-*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("saved queues = %d, want one (%v)", len(files), err)
	}
	if err := errors.Join(os.Remove(o.records), os.Rename(old, o.records)); err != nil {
		t.Fatal(err)
	}
	o.load(homeID)
	wantUsageBatch(t, o, 1, 1)
	other := newOutbox(t.TempDir())
	copyUsageFile(t, files[0], other.records)
	other.load(otherID)
	wantUsageBatch(t, other, 1, 2)
}
