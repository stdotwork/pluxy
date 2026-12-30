package link

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/internal/keptfile"
)

type usageLog struct {
	mu      sync.Mutex
	devices []string
	names   []string
	records []string
	fail    bool
	limited bool
	room    int
}

func (l *usageLog) take(device, name string, records []json.RawMessage) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fail {
		return 0, fmt.Errorf("the usage store is closed")
	}
	n := len(records)
	if l.limited && n > l.room {
		n = l.room
	}
	for _, r := range records[:n] {
		l.devices = append(l.devices, device)
		l.names = append(l.names, name)
		l.records = append(l.records, string(r))
	}
	return n, nil
}

func (l *usageLog) got() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.records)
}

func record(n int) func() json.RawMessage {
	return func() json.RawMessage { return json.RawMessage(fmt.Sprintf(`{"n":%d}`, n)) }
}

func records(from, to int) []string {
	var out []string
	for n := from; n <= to; n++ {
		out = append(out, fmt.Sprintf(`{"n":%d}`, n))
	}
	return out
}

func (p *pair) restartHome(t *testing.T, log *usageLog) {
	t.Helper()
	p.home.Stop()
	p.home = NewHome(filepath.Join(p.homeDir, "devices.json"), Self{CoreID: homeID, Name: "server-x", Version: "1.0.0"})
	p.home.OnUsage(log.take)
	p.serveHome()
}

func storedUsageSeq(t *testing.T, dir string) uint64 {
	t.Helper()
	f, _, err := jsonFile[devicesFile]{path: filepath.Join(dir, "devices.json")}.load()
	if err != nil || len(f.Devices) != 1 {
		t.Fatalf("devices.json: %+v, %v", f, err)
	}
	return f.Devices[0].UsageSeq
}

func TestUsageTimestampsDoNotBlockAcknowledgements(t *testing.T) {
	n := newNodeIn(t.TempDir(), Self{CoreID: nodeID})
	defer n.Stop()
	l := &homeLink{HomeID: homeID}
	n.link = l
	n.usage.load(homeID)
	now := time.Now().Truncate(time.Second)
	n.now = func() time.Time { return now }
	n.tookLeases(l, leasesMessage{Now: now.Add(-time.Hour).Unix()})

	building, acknowledging := make(chan struct{}), make(chan struct{})
	done := make(chan time.Time, 1)
	go func() {
		var stamp time.Time
		n.SendUsage(func() json.RawMessage {
			close(building)
			<-acknowledging
			stamp = n.AtHome(now)
			return record(1)()
		})
		done <- stamp
	}()
	<-building
	n.keep(l, func() {
		close(acknowledging)
		select {
		case stamp := <-done:
			if !stamp.Equal(now.Add(-time.Hour)) {
				t.Errorf("record timestamp = %v, want the home's time", stamp)
			}
			n.usage.ack(0)
		case <-time.After(2 * time.Second):
			t.Error("the usage record needs the lock held by its acknowledgement")
		}
	})
	n.Woke()
	if !n.AtHome(now).Equal(now) || n.ClockAheadOfHome() != time.Hour {
		t.Error("waking should suspend the timestamp correction but keep the lease clock")
	}
}

func TestUsagePendingIncludesRecordsInFlight(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	received, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	t.Cleanup(resume)
	p.home.OnUsage(func(_, _ string, records []json.RawMessage) (int, error) {
		close(received)
		<-release
		return len(records), nil
	})
	if p.node.Status().UsagePending != nil {
		t.Fatal("reported a count before linking")
	}
	waiting := p.link(t)
	if waiting.UsagePending != nil {
		t.Fatal("reported a count before approval")
	}
	p.approve(t, waiting.Match)
	p.node.SendUsage(record(1))
	select {
	case <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("the home did not receive the record")
	}
	if count := p.node.Status().UsagePending; count == nil || *count != 1 {
		t.Fatal("the unconfirmed record disappeared from the count")
	}
	resume()
	eventually(t, "the acknowledgement clears the count", func() bool {
		count := p.node.Status().UsagePending
		return count != nil && *count == 0
	})
}

func TestADeviceSendsItsUsageToItsHomeOnce(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var got usageLog
	p.home.OnUsage(got.take)
	p.node.SendUsage(record(0))
	p.approve(t, p.link(t).Match)

	for n := 1; n <= 3; n++ {
		p.node.SendUsage(record(n))
	}
	eventually(t, "the home has the three records", func() bool { return len(got.got()) == 3 })
	if !slices.Equal(got.got(), records(1, 3)) {
		t.Fatalf("the home got %q, want the records made since the device linked, in order", got.got())
	}
	if got.devices[0] != nodeID || got.names[0] != "work laptop" {
		t.Errorf("the records are tagged %q %q, want the device's core id and the name it linked with", got.devices[0], got.names[0])
	}
	eventually(t, "the device keeps none once the home has them", func() bool {
		_, err := os.Stat(filepath.Join(p.nodeDir, HomeUsageRecords))
		return os.IsNotExist(err)
	})
	if seq := storedUsageSeq(t, p.homeDir); seq != 3 {
		t.Errorf("the home's devices file says it has records up to %d, want 3", seq)
	}
	eventually(t, "the device's position says home "+homeID+" acknowledged up to 3", func() bool {
		pos, _, err := jsonFile[usagePosition]{path: filepath.Join(p.nodeDir, HomeUsageFile)}.load()
		return err == nil && pos.HomeID == homeID && pos.Acked == 3
	})

	if _, err := p.node.Unlink(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{HomeUsageFile, HomeUsageRecords} {
		if _, err := os.Stat(filepath.Join(p.nodeDir, name)); !os.IsNotExist(err) {
			t.Errorf("after unlinking, %s is still there (%v)", name, err)
		}
	}
	p.node.SendUsage(record(9))
	if _, err := os.Stat(filepath.Join(p.nodeDir, HomeUsageRecords)); !os.IsNotExist(err) {
		t.Errorf("a record made after unlinking was kept for the home (%v)", err)
	}
}

func TestUsageMadeWhileTheHomeIsAwayArrivesOnceAfterBothRestart(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var got usageLog
	p.home.OnUsage(got.take)
	p.approve(t, p.link(t).Match)
	p.node.SendUsage(record(1))
	eventually(t, "the home has acknowledged the first record", func() bool {
		count := p.node.Status().UsagePending
		return len(got.got()) == 1 && count != nil && *count == 0
	})

	p.home.Stop()
	eventually(t, "the device sees its home go", func() bool { return p.node.Status().Connection != "online" })
	for n := 2; n <= 4; n++ {
		p.node.SendUsage(record(n))
	}
	if count := p.node.Status().UsagePending; count == nil || *count != 3 {
		t.Fatal("the offline device should report three records")
	}
	p.node.Stop()
	p.node = p.newNode(t)
	p.node.SendUsage(record(5))
	if count := p.node.Status().UsagePending; count == nil || *count != 4 {
		t.Fatal("the restarted device should count the three saved records and one new record")
	}
	p.restartHome(t, &got)

	eventually(t, "the device's position says the home acknowledged up to 5", func() bool {
		pos, _, err := jsonFile[usagePosition]{path: filepath.Join(p.nodeDir, HomeUsageFile)}.load()
		count := p.node.Status().UsagePending
		return err == nil && pos.Acked == 5 && count != nil && *count == 0
	})
	if !slices.Equal(got.got(), records(1, 5)) {
		t.Fatalf("the home got %q, want each record once, in order", got.got())
	}
	if seq := storedUsageSeq(t, p.homeDir); seq != 5 {
		t.Errorf("the home's devices file says it has records up to %d, want 5", seq)
	}
}

func TestTheHomeStoresAResentBatchOnceAndAcknowledgesIt(t *testing.T) {
	p := newPair(t)
	var got usageLog
	p.home.OnUsage(got.take)
	ws := dialAsDevice(t, p)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	readHelloAck(t, ctx, ws)
	send := func(seq uint64, from, to int) uint64 {
		t.Helper()
		m := usageMessage{Type: msgUsage, Seq: seq}
		for _, r := range records(from, to) {
			m.Records = append(m.Records, json.RawMessage(r))
		}
		if err := wsjson.Write(ctx, ws, m); err != nil {
			t.Fatal(err)
		}
		var ack usageAck
		if err := wsjson.Read(ctx, ws, &ack); err != nil || ack.Type != msgUsageAck {
			t.Fatalf("after a usage batch the home answered %+v, %v", ack, err)
		}
		return ack.Seq
	}
	if ack := send(1, 1, 3); ack != 3 {
		t.Fatalf("ack %d, want 3", ack)
	}
	if ack := send(1, 1, 3); ack != 3 {
		t.Fatalf("the same batch again: ack %d, want 3", ack)
	}
	if ack := send(2, 2, 4); ack != 4 {
		t.Fatalf("a batch that overlaps: ack %d, want 4", ack)
	}
	if ack := send(1, 1, 2); ack != 4 {
		t.Fatalf("an older batch again: ack %d, want 4", ack)
	}
	if !slices.Equal(got.got(), records(1, 4)) {
		t.Fatalf("the home stored %q, want each record once", got.got())
	}

	got.mu.Lock()
	got.fail = true
	got.mu.Unlock()
	m := usageMessage{Type: msgUsage, Seq: 5, Records: []json.RawMessage{json.RawMessage(`{"n":5}`)}}
	if err := wsjson.Write(ctx, ws, m); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, ws, message{Type: msgPing}); err != nil {
		t.Fatal(err)
	}
	var next message
	if err := wsjson.Read(ctx, ws, &next); err != nil || next.Type != msgPong {
		t.Fatalf("after a batch the home could not store it answered %+v, %v; want no acknowledgement", next, err)
	}
	if seq := storedUsageSeq(t, p.homeDir); seq != 4 {
		t.Errorf("the home says it has records up to %d after it could not store the last batch, want 4", seq)
	}
}

func TestTheOutboxResendsWhatTheHomeHasNotAcknowledged(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	for n := 1; n <= 3; n++ {
		o.add(record(n))
	}
	m, ok := o.batch()
	if !ok || m.Seq != 1 || len(m.Records) != 3 {
		t.Fatalf("first batch: %+v %v, want seq 1 with three records", m, ok)
	}
	if _, ok := o.batch(); ok {
		t.Fatal("a second batch went out while the first waits for its acknowledgement")
	}
	o.online()
	if _, ok := o.batch(); ok {
		t.Fatal("a batch went out before the home answered the connection")
	}
	o.ack(0)
	if m, ok := o.batch(); !ok || m.Seq != 1 || len(m.Records) != 3 {
		t.Fatalf("after reconnecting: %+v %v, want the same batch again", m, ok)
	}
	o.ack(2)

	o = newOutbox(dir)
	o.load(homeID)
	if m, ok := o.batch(); !ok || m.Seq != 3 || len(m.Records) != 1 || string(m.Records[0]) != `{"n":3}` {
		t.Fatalf("after a restart: %+v %v, want only record 3, numbered 3", m, ok)
	}
	o.add(record(4))
	o.ack(3)
	if m, ok := o.batch(); !ok || m.Seq != 4 || len(m.Records) != 1 {
		t.Fatalf("after the home has 3: %+v %v, want record 4, numbered 4", m, ok)
	}
	o.ack(4)
	if _, ok := o.batch(); ok {
		t.Fatal("a batch went out with everything acknowledged")
	}

	o = newOutbox(dir)
	o.load("33333333333333333333333333333333")
	if _, ok := o.batch(); ok {
		t.Fatal("the outbox of another home was kept")
	}
}

func TestTheOutboxIsBounded(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.most = 5
	o.load(homeID)
	for n := 1; n <= 8; n++ {
		o.add(record(n))
	}
	m, ok := o.batch()
	if !ok || m.Seq != 4 || len(m.Records) != 5 || string(m.Records[0]) != `{"n":4}` {
		t.Fatalf("past the bound: %+v %v, want the newest five from seq 4", m, ok)
	}
	if count := o.pending(); count == nil || *count != 5 {
		t.Fatal("the count must exclude the three discarded records")
	}
	o = newOutbox(dir)
	o.most = 5
	o.load(homeID)
	if m, ok := o.batch(); !ok || m.Seq != 4 || len(m.Records) != 5 {
		t.Fatalf("past the bound after a restart: %+v %v, want the newest five from seq 4", m, ok)
	}

	o = newOutbox(t.TempDir())
	o.load(homeID)
	for n := 1; n <= MaxUsageBatch+50; n++ {
		o.add(record(n))
	}
	if m, ok := o.batch(); !ok || len(m.Records) != MaxUsageBatch {
		t.Fatalf("a batch of many small records has %d, want %d", len(m.Records), MaxUsageBatch)
	}

	o = newOutbox(t.TempDir())
	o.load(homeID)
	big := json.RawMessage(`{"pad":"` + strings.Repeat("x", 1000) + `"}`)
	for range 100 {
		o.add(func() json.RawMessage { return big })
	}
	m, ok = o.batch()
	b, _ := json.Marshal(m)
	if !ok || len(m.Records) >= 100 || len(b) > maxMessage {
		t.Fatalf("a batch of large records has %d records in %d bytes, want it under the home's %d", len(m.Records), len(b), maxMessage)
	}
}

func TestADeviceWhoseHomeHasMoreRenumbersWhatItSends(t *testing.T) {
	o := newOutbox(t.TempDir())
	o.load(homeID)
	o.add(record(1))
	o.add(record(2))
	o.ack(10)
	m, ok := o.batch()
	if !ok || m.Seq != 11 || len(m.Records) != 2 {
		t.Fatalf("after the home said it has up to 10: %+v %v, want the two records numbered from 11", m, ok)
	}
}

func readHelloAck(t *testing.T, ctx context.Context, ws *websocket.Conn) {
	t.Helper()
	var ack usageAck
	if err := wsjson.Read(ctx, ws, &ack); err != nil || ack.Type != msgUsageAck {
		t.Fatalf("after hello the home answered %+v, %v; want its usage acknowledgement", ack, err)
	}
}

func copyUsageFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func countUsageLines(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(strings.Split(strings.TrimSpace(string(b)), "\n"))
}

func TestADeviceRestoredFromAnOlderCopySendsWhatItMadeAfterTheHomesNumber(t *testing.T) {
	dir, backup := t.TempDir(), t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.online()
	o.ack(0)
	for n := 1; n <= 4; n++ {
		o.add(record(n))
	}
	if m, ok := o.batch(); !ok || m.Seq != 1 || len(m.Records) != 4 {
		t.Fatalf("first batch: %+v %v, want records 1 to 4", m, ok)
	}
	o.ack(2)
	copyUsageFile(t, filepath.Join(dir, HomeUsageFile), filepath.Join(backup, HomeUsageFile))
	copyUsageFile(t, filepath.Join(dir, HomeUsageRecords), filepath.Join(backup, HomeUsageRecords))

	o.ack(4)
	o.add(record(5))
	if m, ok := o.batch(); !ok || m.Seq != 5 {
		t.Fatalf("record 5: %+v %v, want it sent as 5", m, ok)
	}
	o.ack(5)

	copyUsageFile(t, filepath.Join(backup, HomeUsageFile), filepath.Join(dir, HomeUsageFile))
	copyUsageFile(t, filepath.Join(backup, HomeUsageRecords), filepath.Join(dir, HomeUsageRecords))
	o = newOutbox(dir)
	o.load(homeID)
	o.online()
	o.add(record(6))
	if _, ok := o.batch(); ok {
		t.Fatal("a batch went out before the home answered the connection")
	}
	o.ack(5)
	if m, ok := o.batch(); !ok || m.Seq != 6 || len(m.Records) != 1 || string(m.Records[0]) != `{"n":6}` {
		t.Fatalf("after the restore, the home has up to 5: %+v %v, want only record 6, numbered 6", m, ok)
	}
}

func TestAHomeRestoredFromAnOlderCopyStoresWhatTheDeviceSendsAfterItOnce(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var got usageLog
	p.home.OnUsage(got.take)
	p.approve(t, p.link(t).Match)
	for n := 1; n <= 2; n++ {
		p.node.SendUsage(record(n))
	}
	eventually(t, "the home has records 1 and 2", func() bool { return len(got.got()) == 2 })
	eventually(t, "the home noted 2", func() bool { return storedUsageSeq(t, p.homeDir) == 2 })
	backup := filepath.Join(t.TempDir(), "devices.json")
	copyUsageFile(t, filepath.Join(p.homeDir, "devices.json"), backup)

	for n := 3; n <= 4; n++ {
		p.node.SendUsage(record(n))
	}
	eventually(t, "the home has records 3 and 4", func() bool { return len(got.got()) == 4 })
	eventually(t, "the device saw the home acknowledge 4", func() bool {
		pos, _, err := jsonFile[usagePosition]{path: filepath.Join(p.nodeDir, HomeUsageFile)}.load()
		return err == nil && pos.Acked == 4
	})

	p.home.Stop()
	eventually(t, "the device sees its home go", func() bool { return p.node.Status().Connection != "online" })
	copyUsageFile(t, backup, filepath.Join(p.homeDir, "devices.json"))
	restored := &usageLog{records: records(1, 2), devices: []string{nodeID, nodeID}, names: []string{"work laptop", "work laptop"}}
	p.node.SendUsage(record(5))
	p.restartHome(t, restored)

	eventually(t, "the restored home has record 5", func() bool { return len(restored.got()) == 3 })
	p.node.SendUsage(record(6))
	eventually(t, "the restored home has record 6", func() bool { return len(restored.got()) == 4 })
	time.Sleep(200 * time.Millisecond)
	if !slices.Equal(restored.got(), append(records(1, 2), records(5, 6)...)) {
		t.Fatalf("the restored home has %q, want what its copy had, then records 5 and 6 once each", restored.got())
	}
	eventually(t, "the restored home noted 6", func() bool { return storedUsageSeq(t, p.homeDir) == 6 })
	eventually(t, "the device keeps none once the home has them", func() bool {
		_, err := os.Stat(filepath.Join(p.nodeDir, HomeUsageRecords))
		pos, _, perr := jsonFile[usagePosition]{path: filepath.Join(p.nodeDir, HomeUsageFile)}.load()
		return os.IsNotExist(err) && perr == nil && pos.Acked == 6 && pos.Sent == 6
	})
}

func TestADeviceWhoseHomeHasLessKeepsSendingWhatItHas(t *testing.T) {
	o := newOutbox(t.TempDir())
	o.load(homeID)
	o.online()
	o.ack(0)
	for n := 1; n <= 4; n++ {
		o.add(record(n))
	}
	if m, ok := o.batch(); !ok || m.Seq != 1 {
		t.Fatalf("first batch: %+v %v", m, ok)
	}
	o.ack(4)
	o.add(record(5))
	o.add(record(6))
	if m, ok := o.batch(); !ok || m.Seq != 5 || len(m.Records) != 2 {
		t.Fatalf("second batch: %+v %v, want records 5 and 6", m, ok)
	}

	o.online()
	o.ack(2)
	if o.acked != 4 || o.sent != 6 {
		t.Fatalf("after a home that has up to 2: acknowledged %d, sent %d, want the device's own 4 and 6", o.acked, o.sent)
	}
	if m, ok := o.batch(); !ok || m.Seq != 5 || len(m.Records) != 2 {
		t.Fatalf("after a home that has up to 2: %+v %v, want records 5 and 6 sent again as 5", m, ok)
	}
	o.ack(6)
	if _, ok := o.batch(); ok {
		t.Fatal("a batch went out with everything acknowledged")
	}
}

func TestTheOutboxKeepsItsFileBounded(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.most = 10
	o.load(homeID)
	for n := 1; n <= 2000; n++ {
		o.add(record(n))
	}
	if lines := countUsageLines(t, filepath.Join(dir, HomeUsageRecords)); lines > 2*o.most+compactSlack {
		t.Fatalf("after 2000 records the file has %d lines, want at most %d", lines, 2*o.most+compactSlack)
	}

	o = newOutbox(dir)
	o.most = 10
	o.load(homeID)
	if lines := countUsageLines(t, filepath.Join(dir, HomeUsageRecords)); lines != o.most {
		t.Fatalf("loading the file left %d lines, want the %d it keeps", lines, o.most)
	}
	if m, ok := o.batch(); !ok || m.Seq != 1991 || len(m.Records) != 10 {
		t.Fatalf("after load: %+v %v, want the newest ten from 1991", m, ok)
	}
}

func TestTheHomeAcknowledgesOnlyWhatItStored(t *testing.T) {
	p := newPair(t)
	var got usageLog
	got.limited, got.room = true, 2
	p.home.OnUsage(got.take)
	ws := dialAsDevice(t, p)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	readHelloAck(t, ctx, ws)
	send := func(seq uint64, from, to int) uint64 {
		t.Helper()
		m := usageMessage{Type: msgUsage, Seq: seq}
		for _, r := range records(from, to) {
			m.Records = append(m.Records, json.RawMessage(r))
		}
		if err := wsjson.Write(ctx, ws, m); err != nil {
			t.Fatal(err)
		}
		var ack usageAck
		if err := wsjson.Read(ctx, ws, &ack); err != nil || ack.Type != msgUsageAck {
			t.Fatalf("after a usage batch the home answered %+v, %v", ack, err)
		}
		return ack.Seq
	}
	if ack := send(1, 1, 3); ack != 2 {
		t.Fatalf("a batch the home could only partly store: ack %d, want 2", ack)
	}
	got.mu.Lock()
	got.limited = false
	got.mu.Unlock()
	if ack := send(3, 3, 3); ack != 3 {
		t.Fatalf("the rest sent again: ack %d, want 3", ack)
	}
	if !slices.Equal(got.got(), records(1, 3)) {
		t.Fatalf("the home stored %q, want each record once", got.got())
	}
}

func TestAHomeThatCannotSaveStoresAResentRecordOnce(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.node.Stop()
	eventually(t, "the home finished recording the disconnect", func() bool { return !p.home.AnyOnline() })
	stored := 0
	store := func(_, _ string, records []json.RawMessage) (int, error) {
		stored += len(records)
		return len(records), nil
	}
	p.home.OnUsage(store)
	path := filepath.Join(p.homeDir, "devices.json")
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	inTheWay := filepath.Join(path, "in-the-way")
	if err := errors.Join(os.Remove(path), os.MkdirAll(inTheWay, 0o700)); err != nil {
		t.Fatal(err)
	}
	send := func(first, last uint64) (uint64, bool) {
		m := usageMessage{Type: msgUsage, Seq: first}
		for range last - first + 1 {
			m.Records = append(m.Records, json.RawMessage(`{}`))
		}
		return p.home.storeUsage(nodeID, m)
	}
	for range 3 {
		if seq, ok := send(1, 2); ok {
			t.Fatalf("a home that cannot save how far it got acknowledged %d", seq)
		}
	}
	if _, ok := send(1, 3); ok || stored != 3 {
		t.Fatalf("records 1 to 3, sent again and again, were stored %d times (acknowledged: %v)", stored, ok)
	}
	if err := errors.Join(os.RemoveAll(path), os.WriteFile(path, kept, 0o600)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.home.Rename(nodeID, "desk"); err != nil {
		t.Fatal(err)
	}
	p.home.Stop()
	p.home = NewHome(path, Self{CoreID: homeID, Name: "server-x", Version: "1.0.0", OS: "linux"})
	t.Cleanup(p.home.Stop)
	p.home.OnUsage(store)
	if seq, ok := send(1, 3); !ok || seq != 3 || stored != 3 {
		t.Fatalf("once it can save, the home acknowledges %d (%v) with %d records stored, want 3 and 3", seq, ok, stored)
	}
	if seq, ok := send(4, 4); !ok || seq != 4 || stored != 4 {
		t.Fatalf("the next record: acknowledged %d (%v), %d stored", seq, ok, stored)
	}
}

func TestARecordTheOutboxCouldNotWriteIsKeptWithTheNext(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	path := o.records
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
		t.Fatal(err)
	}
	o.add(record(2))
	if err := errors.Join(os.Remove(path), os.WriteFile(path, append(whole, `{"seq":2,"rec`...), 0o600)); err != nil {
		t.Fatal(err)
	}
	o.add(record(3))
	o.add(record(4))
	o = newOutbox(dir)
	o.load(homeID)
	var got []string
	for _, q := range o.queue {
		got = append(got, string(q.Record))
	}
	if want := []string{`{"n":1}`, `{"n":2}`, `{"n":3}`, `{"n":4}`}; !slices.Equal(got, want) {
		t.Fatalf("after a restart %v wait for the home, want %v", got, want)
	}
}

func TestUsageAppendedAfterAnInterruptedWriteSurvivesAnotherRestart(t *testing.T) {
	for _, tc := range []struct {
		name string
		cut  int64
		want []string
	}{
		{"complete", 0, records(1, 3)},
		{"missing newline", 1, records(1, 3)},
		{"torn record", 2, []string{`{"n":1}`, `{"n":3}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			o := newOutbox(dir)
			o.load(homeID)
			o.add(record(1))
			o.add(record(2))
			info, err := os.Stat(o.records)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(o.records, info.Size()-tc.cut); err != nil {
				t.Fatal(err)
			}

			o = newOutbox(dir)
			o.load(homeID)
			o.add(record(3))
			o = newOutbox(dir)
			o.load(homeID)
			m, ok := o.batch()
			var got []string
			for _, r := range m.Records {
				got = append(got, string(r))
			}
			if !ok || m.Seq != 1 || !slices.Equal(got, tc.want) {
				t.Fatalf("after two restarts got %v from %d, want %v from 1", got, m.Seq, tc.want)
			}
		})
	}
}

func unreadableOutbox(t *testing.T) (*outbox, func()) {
	t.Helper()
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	if _, ok := o.batch(); !ok {
		t.Fatal("nothing was sent")
	}
	o.add(record(2))
	saved := o.records + ".saved"
	if err := os.Rename(o.records, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(o.records, 0o700); err != nil {
		t.Fatal(err)
	}
	o = newOutbox(dir)
	o.load(homeID)
	o.online()
	return o, func() {
		t.Helper()
		if err := os.Remove(o.records); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(saved, o.records); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAnAcknowledgementCannotEraseUsageTheDeviceCouldNotRead(t *testing.T) {
	o, repair := unreadableOutbox(t)
	o.add(record(3))
	repair()
	o.ack(1)
	if n := countUsageLines(t, o.records); n != 2 {
		t.Fatalf("the acknowledgement left %d records on disk, want both until the device can read them", n)
	}

	o.online()
	o.ack(1)
	o = newOutbox(filepath.Dir(o.records))
	o.load(homeID)
	if m, ok := o.batch(); !ok || m.Seq != 2 || len(m.Records) != 2 || string(m.Records[0]) != `{"n":2}` || string(m.Records[1]) != `{"n":3}` {
		t.Fatalf("after recovery got %s from %d, want records 2 and 3 from 2", m.Records, m.Seq)
	}
}

func TestUsageRecoversWithoutReconnecting(t *testing.T) {
	o, repair := unreadableOutbox(t)
	o.add(record(3))
	o.ack(1)
	if _, ok := o.batch(); ok {
		t.Fatal("sent usage before reading the queue")
	}
	if o.pending() != nil {
		t.Fatal("reported a count while the queue was unreadable")
	}
	repair()
	if m, ok := o.batch(); !ok || m.Seq != 2 || len(m.Records) != 2 || string(m.Records[0]) != `{"n":2}` || string(m.Records[1]) != `{"n":3}` {
		t.Fatalf("after retry got %s from %d, want records 2 and 3 from 2", m.Records, m.Seq)
	}
	if count := o.pending(); count == nil || *count != 2 {
		t.Fatal("the recovered count should include only the two unconfirmed records")
	}
}

func TestUnlinkWithAnUnreadableOutboxKeepsOnlyUnsentUsage(t *testing.T) {
	for _, before := range []bool{true, false} {
		o, repair := unreadableOutbox(t)
		want := records(2, 2)
		if before {
			o.add(record(3))
			repair()
			want = records(2, 3)
		}
		o.leave()
		if !before {
			repair()
		}
		o = newOutbox(filepath.Dir(o.records))
		o.load(homeID)
		m, ok := o.batch()
		if !ok || m.Seq != 2 || !slices.EqualFunc(m.Records, want, func(r json.RawMessage, w string) bool { return string(r) == w }) {
			t.Errorf("repaired before unlink = %v, got %s from %d, want %s from 2", before, m.Records, m.Seq, want)
		}
	}
}

func TestUsagePendingNeedsAKnownPosition(t *testing.T) {
	for _, position := range []string{"", "{", `{"home_id":"` + homeID + `"}`, `{"home_id":"` + homeID + `","acked":2,"sent":1}`} {
		dir := t.TempDir()
		o := newOutbox(dir)
		o.load(homeID)
		o.add(record(1))
		o.leave()
		home := homeID
		if position == "" {
			home = otherID
			if err := os.Remove(o.pos.path); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(o.pos.path, []byte(position), 0o600); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			o = newOutbox(dir)
			o.load(home)
			if o.pending() != nil {
				t.Errorf("reported a count with position %q", position)
			}
		}
	}
}

func TestADamagedLineInTheOutboxDoesNotMakeAnotherCountTwice(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	for n := 1; n <= 4; n++ {
		o.add(record(n))
	}
	b, err := os.ReadFile(o.records)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.records, bytes.Replace(b, []byte(`{"seq":2`), []byte(`{"seq"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}

	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.node.Stop()
	var log usageLog
	p.home.OnUsage(log.take)
	o = newOutbox(dir)
	o.load(homeID)
	if o.pending() != nil {
		t.Fatal("reported a count despite a damaged record")
	}
	for range 5 {
		m, ok := o.batch()
		if !ok {
			break
		}
		seq, _ := p.home.storeUsage(nodeID, m)
		o.ack(seq)
	}
	if count := o.pending(); count == nil || *count != 0 {
		t.Fatal("a confirmed drain should restore the count")
	}
	if got, want := log.got(), []string{`{"n":1}`, `{"n":3}`, `{"n":4}`}; !slices.Equal(got, want) {
		t.Fatalf("the home stored %v, want %v", got, want)
	}
}

func TestUsageNotSentBeforeUnlinkingReachesTheSameHomeWhenLinkedAgain(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var got usageLog
	p.home.OnUsage(got.take)
	p.approve(t, p.link(t).Match)
	p.node.SendUsage(record(1))
	eventually(t, "the home has record 1", func() bool { return len(got.got()) == 1 })
	p.node.usage.mu.Lock()
	p.node.usage.awaiting = true
	p.node.usage.mu.Unlock()
	p.node.SendUsage(record(2))
	p.node.SendUsage(record(3))
	if _, err := p.node.Unlink(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.node.SendUsage(record(4))
	p.node.Stop()
	p.node = p.newNode(t)
	p.approve(t, p.link(t).Match)
	p.node.SendUsage(record(5))
	eventually(t, "the home has what was not sent and what came after", func() bool { return len(got.got()) >= 4 })
	if want := []string{`{"n":1}`, `{"n":2}`, `{"n":3}`, `{"n":5}`}; !slices.Equal(got.got(), want) {
		t.Fatalf("the home got %q, want %q", got.got(), want)
	}
}

func TestUsageSentButNotAcknowledgedIsNotSentAgainAfterUnlinking(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	o.add(record(1))
	if _, ok := o.batch(); !ok {
		t.Fatal("nothing was sent")
	}
	o.add(record(2))
	o.leave()
	o.load(homeID)
	if m, ok := o.batch(); !ok || len(m.Records) != 1 || string(m.Records[0]) != `{"n":2}` {
		t.Fatalf("linked again it sends %+v %v, want only record 2", m, ok)
	}
	o.add(record(3))
	o.leave()
	if o.pending() != nil {
		t.Fatal("reported a count after unlinking")
	}
	o.load("another-home")
	if count := o.pending(); count == nil || *count != 0 {
		t.Fatal("another home should start with an empty queue")
	}
	if m, ok := o.batch(); ok {
		t.Fatalf("another home gets %+v", m)
	}
}

func TestRecordsMadeAfterAPowerCutAreNotTakenForTheOnesSentBefore(t *testing.T) {
	dir := t.TempDir()
	o := newOutbox(dir)
	o.load(homeID)
	for n := 1; n <= 3; n++ {
		o.add(record(n))
	}
	if _, ok := o.batch(); !ok {
		t.Fatal("nothing was sent")
	}
	if err := os.Remove(o.records); err != nil {
		t.Fatal(err)
	}
	o = newOutbox(dir)
	o.load(homeID)
	o.add(record(4))
	o.online()
	o.ack(3)
	if m, ok := o.batch(); !ok || m.Seq != 4 || len(m.Records) != 1 || string(m.Records[0]) != `{"n":4}` {
		t.Fatalf("after the home has 3: %+v %v, want record 4, numbered 4", m, ok)
	}
}

func TestUsageWaitsWhileTheLinkFileCannotBeRead(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.home.Stop()
	p.node.SendUsage(record(1))
	p.node.Stop()
	path := filepath.Join(p.nodeDir, "home-link.json")
	link, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damage(t, path)
	damage(t, keptfile.Copy(path))
	p.newNode(t).Stop()
	if err := os.WriteFile(path, link, 0o600); err != nil {
		t.Fatal(err)
	}
	p.node = p.newNode(t)
	if got := p.node.usage.queue; len(got) != 1 || string(got[0].Record) != string(record(1)()) {
		t.Fatalf("once the link file is back, %d records wait for the home, want record 1", len(got))
	}
}
