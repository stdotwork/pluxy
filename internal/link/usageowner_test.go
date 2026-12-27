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

func blockUsagePosition(t *testing.T, o *outbox) func() {
	t.Helper()
	path := o.pos.path
	if err := errors.Join(os.Rename(path, path+".offline"), os.Mkdir(path, 0o700)); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := errors.Join(os.Remove(path), os.Rename(path+".offline", path)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUsageWaitsForTheSavedPositionBeforeNumberingOfflineRecords(t *testing.T) {
	for _, restart := range []string{"live", "before repair", "after repair"} {
		t.Run(restart, func(t *testing.T) {
			dir := t.TempDir()
			o := newOutbox(dir)
			o.load(homeID)
			o.add(record(1))
			wantUsageBatch(t, o, 1, 1)
			o.ack(1)
			repair := blockUsagePosition(t, o)
			o = newOutbox(dir)
			o.load(homeID)
			o.add(record(2))
			if restart == "before repair" {
				o = newOutbox(dir)
				o.load(homeID)
			}
			o.add(record(3))
			if restart == "live" {
				o.online()
				o.ack(1)
			}
			wantUsageBatch(t, o, 0)
			if o.pending() != nil {
				t.Fatal("counted records without the saved position")
			}
			repair()
			if restart == "after repair" {
				o = newOutbox(dir)
				o.load(homeID)
				o.online()
				o.ack(1)
			}
			wantUsageBatch(t, o, 2, 2, 3)
			o = newOutbox(dir)
			o.load(homeID)
			o.online()
			o.ack(3)
			wantUsageBatch(t, o, 0)
			if p := o.pending(); p == nil || *p != 0 {
				t.Fatal("missing count after confirmation")
			}
		})
	}
}

func TestUsageAppliesTheHomesConfirmationAfterReadingTheSentPosition(t *testing.T) {
	for _, seq := range []uint64{1, 7} {
		dir := t.TempDir()
		o := newOutbox(dir)
		o.load(homeID)
		o.add(record(1))
		wantUsageBatch(t, o, 1, 1)
		repair := blockUsagePosition(t, o)
		o = newOutbox(dir)
		o.load(homeID)
		o.online()
		o.ack(seq)
		o.add(record(2))
		wantUsageBatch(t, o, 0)
		repair()
		wantUsageBatch(t, o, seq+1, 2)
		o.ack(seq + 1)
		wantUsageBatch(t, o, 0)
	}
}

func TestUsageDeferredRecordsStayBoundedAndBelongToTheirHome(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	wantUsageBatch(t, o, 1, 1)
	o.ack(1)
	repair := blockUsagePosition(t, o)
	o = newOutbox(dir)
	o.most = 3
	o.load(homeID)
	for n := 2; n <= 600; n++ {
		o.add(record(n))
	}
	if n := countUsageLines(t, o.records); n > 2*o.most+compactSlack {
		t.Fatalf("kept %d lines", n)
	}
	initial := newOutbox(t.TempDir())
	initial.load(otherID)
	initial.add(record(601))
	other, err := os.ReadFile(initial.records)
	if err != nil {
		t.Fatal(err)
	}
	if err := appendLine(o.records, other); err != nil {
		t.Fatal(err)
	}
	repair()
	o = newOutbox(dir)
	o.most = 3
	o.load(homeID)
	wantUsageBatch(t, o, 2, 598, 599, 600)
	o.leave()
	o.load(otherID)
	wantUsageBatch(t, o, 0)
}

func TestUsageChecksLegacyOwnershipOnceThePositionCanBeRead(t *testing.T) {
	for _, home := range []string{homeID, otherID} {
		dir := t.TempDir()
		o := newOutbox(dir)
		if err := errors.Join(os.WriteFile(o.records, []byte(oldUsageLine), 0o600), o.pos.save(usagePosition{HomeID: homeID})); err != nil {
			t.Fatal(err)
		}
		repair := blockUsagePosition(t, o)
		o.load(home)
		o.add(record(2))
		o.leave()
		repair()
		o = newOutbox(dir)
		o.load(home)
		if home == homeID {
			wantUsageBatch(t, o, 1, 1, 2)
		} else {
			wantUsageBatch(t, o, 1, 2)
		}
	}
}

func TestUsageKeepsOfflineRecordsWhileSavingAnAcknowledgement(t *testing.T) {
	for _, restart := range []bool{false, true} {
		dir := t.TempDir()
		o := newOutbox(dir)
		o.load(homeID)
		o.add(record(1))
		wantUsageBatch(t, o, 1, 1)
		repair := blockUsagePosition(t, o)
		o.ack(1)
		o.add(record(2))
		wantUsageBatch(t, o, 0)
		if o.pending() != nil {
			t.Fatal("reported a count before saving the acknowledgement")
		}
		repair()
		if restart {
			o = newOutbox(dir)
			o.load(homeID)
			o.online()
			o.ack(1)
		}
		wantUsageBatch(t, o, 2, 2)
	}
}

func TestUsageNumbersOnlyKnownDeferredRecordsAfterTheSavedQueue(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	repair := blockUsagePosition(t, o)
	o = newOutbox(dir)
	o.load(homeID)
	o.add(record(3))
	if err := appendLine(o.records, []byte(`{"seq":2,"home_id":"`+homeID+`","record":{"n":2}}
{"seq":0,"deferred":true,"record":{"n":4}}
{"seq":0,"home_id":"`+homeID+`","record":{"n":5}}
{"seq":0,"deferred":true,"home_id":"`+otherID+`","record":{"n":6}}
`)); err != nil {
		t.Fatal(err)
	}
	repair()
	wantUsageBatch(t, o, 1, 1, 2, 3)
	o = newOutbox(dir)
	o.load(homeID)
	wantUsageBatch(t, o, 1, 1, 2, 3)
}
