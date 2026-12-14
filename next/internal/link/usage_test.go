package link

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/next/internal/server"
)

type usageLog struct {
	mu      sync.Mutex
	devices []string
	names   []string
	records []string
	fail    bool
}

func (l *usageLog) take(device, name string, records []json.RawMessage) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fail {
		return fmt.Errorf("the usage store is closed")
	}
	for _, r := range records {
		l.devices = append(l.devices, device)
		l.names = append(l.names, name)
		l.records = append(l.records, string(r))
	}
	return nil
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
	gate := server.NewManagement(func() *server.Config { return &server.Config{} }, nil, nil)
	mux := http.NewServeMux()
	mux.Handle(Prefix, p.home.Handler(gate))
	mux.HandleFunc("GET "+WellKnown, p.home.ServeDescriptor)
	p.srv.Config.Handler = mux
}

func storedUsageSeq(t *testing.T, dir string) uint64 {
	t.Helper()
	f, _, err := jsonFile[devicesFile]{path: filepath.Join(dir, "devices.json")}.load()
	if err != nil || len(f.Devices) != 1 {
		t.Fatalf("devices.json: %+v, %v", f, err)
	}
	return f.Devices[0].UsageSeq
}

func TestADeviceSendsItsUsageToItsHomeOnce(t *testing.T) {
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
	pos, _, err := jsonFile[usagePosition]{path: filepath.Join(p.nodeDir, HomeUsageFile)}.load()
	if err != nil || pos.HomeID != homeID || pos.Acked != 3 {
		t.Errorf("the device's position: %+v, %v; want home %s acknowledged up to 3", pos, err, homeID)
	}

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
	p := newPair(t)
	var got usageLog
	p.home.OnUsage(got.take)
	p.approve(t, p.link(t).Match)
	p.node.SendUsage(record(1))
	eventually(t, "the home has the first record", func() bool { return len(got.got()) == 1 })

	p.home.Stop()
	eventually(t, "the device sees its home go", func() bool { return p.node.Status().Connection != "online" })
	for n := 2; n <= 4; n++ {
		p.node.SendUsage(record(n))
	}
	p.node.Stop()
	p.node = p.newNode(t)
	p.node.SendUsage(record(5))
	p.restartHome(t, &got)

	eventually(t, "the home has every record", func() bool { return len(got.got()) == 5 })
	time.Sleep(200 * time.Millisecond)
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
