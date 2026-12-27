package link

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

const (
	HomeUsageFile    = "home-usage.json"
	HomeUsageRecords = "home-usage.jsonl"
	msgUsage         = "usage"
	msgUsageAck      = "usage.ack"
	MaxUsageBatch    = 200
	maxUsageBytes    = 48 << 10
	MaxUsageBacklog  = 20000
	usageResend      = time.Minute
	compactSlack     = 256
)

type usageMessage struct {
	Type    string            `json:"type"`
	Seq     uint64            `json:"seq"`
	Records []json.RawMessage `json:"records"`
}

type usageAck struct {
	Type string `json:"type"`
	Seq  uint64 `json:"seq"`
}

type usagePosition struct {
	HomeID    string `json:"home_id"`
	Acked     uint64 `json:"acked"`
	Sent      uint64 `json:"sent"`
	Uncertain bool   `json:"uncertain,omitempty"`
}

func (p *usagePosition) UnmarshalJSON(b []byte) error {
	var saved struct {
		HomeID    string  `json:"home_id"`
		Acked     *uint64 `json:"acked"`
		Sent      *uint64 `json:"sent"`
		Uncertain bool    `json:"uncertain"`
	}
	if err := json.Unmarshal(b, &saved); err != nil {
		return err
	}
	*p = usagePosition{HomeID: saved.HomeID, Uncertain: saved.Uncertain || saved.Acked == nil || saved.Sent == nil}
	if saved.Acked != nil {
		p.Acked = *saved.Acked
	}
	if saved.Sent != nil {
		p.Sent = *saved.Sent
	}
	return nil
}

type queuedUsage struct {
	Seq    uint64          `json:"seq"`
	Record json.RawMessage `json:"record"`
}

type outbox struct {
	pos     jsonFile[usagePosition]
	records string
	most    int
	now     func() time.Time
	wake    chan struct{}

	count      atomic.Int64
	mu         sync.Mutex
	home       string
	unread     bool
	uncertain  bool
	pendingAck uint64
	acked      uint64
	sent       uint64
	last       uint64
	queue      []queuedUsage
	lines      int
	torn       bool
	dropping   bool
	inFlight   uint64
	sentAt     time.Time
	awaiting   bool
}

func newOutbox(dir string) *outbox {
	return &outbox{pos: jsonFile[usagePosition]{path: filepath.Join(dir, HomeUsageFile)}, records: filepath.Join(dir, HomeUsageRecords),
		most: MaxUsageBacklog, now: time.Now, wake: make(chan struct{}, 1)}
}

func (o *outbox) pending() *int {
	count := int(o.count.Load())
	if count < 0 {
		return nil
	}
	return &count
}

func (o *outbox) unlock() {
	if o.home == "" || o.unread || o.uncertain || o.torn || o.pendingAck > o.acked {
		o.count.Store(-1)
	} else {
		o.count.Store(int64(len(o.queue)))
	}
	o.mu.Unlock()
}

func (o *outbox) load(home string) {
	o.mu.Lock()
	defer o.unlock()
	o.unread, o.pendingAck = false, 0
	o.home, o.acked, o.sent, o.last, o.queue, o.lines, o.inFlight, o.torn = home, 0, 0, 0, nil, 0, 0, false
	p, found, err := o.pos.load()
	o.uncertain = err != nil || found && p.HomeID == ""
	if err != nil {
		log.Printf("error: link: %s cannot be read, so the usage records this device has not sent its home yet are sent again: %v", o.pos.path, err)
	}
	if home == "" {
		return
	}
	if found && p.HomeID != home {
		o.removeFiles()
		found, p = false, usagePosition{}
	}
	o.uncertain = o.uncertain || p.Uncertain || p.Acked > p.Sent
	o.acked, o.sent = p.Acked, p.Sent
	if !found {
		if _, err := os.Lstat(o.records); !errors.Is(err, fs.ErrNotExist) {
			o.uncertain = true
		}
		o.savePosition()
	}
	o.restore()
}

func (o *outbox) restore() {
	pending := o.queue
	o.queue, o.last, o.lines = nil, o.acked, 0
	unterminated, err := o.readRecords()
	if err != nil {
		if !o.unread {
			log.Printf("error: link: %s cannot be read, so usage stays on this device until it can read the file: %v", o.records, err)
		}
		o.unread, o.queue = true, pending
		return
	}
	o.unread = false
	if o.last < o.sent {
		o.uncertain = true
	}
	o.last = max(o.last, o.sent)
	for _, q := range pending {
		o.enqueue(q.Record)
	}
	if len(pending) > 0 || o.lines > len(o.queue) {
		o.rewrite()
	} else if unterminated {
		if err := appendLine(o.records, []byte{'\n'}); err != nil {
			log.Printf("error: link: finishing the last usage record in %s: %v", o.records, err)
			o.torn = true
		}
	}
}

func (o *outbox) readRecords() (unterminated bool, err error) {
	f, err := private.Open(o.records)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	trimmed := 0
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return false, err
		}
		if t := bytes.TrimSpace(line); len(t) > 0 {
			o.lines++
			var q queuedUsage
			if json.Unmarshal(t, &q) != nil || q.Seq == 0 || len(q.Record) == 0 || q.Seq > o.acked && q.Seq <= o.last {
				o.uncertain = true
			} else if q.Seq > o.last {
				if q.Record[0] != '{' {
					o.uncertain = true
				}
				o.last = q.Seq
				o.queue = append(o.queue, q)
				if len(o.queue) > 2*o.most {
					trimmed += len(o.queue) - o.most
					o.queue = slices.Clone(o.queue[len(o.queue)-o.most:])
				}
			}
		}
		if err == io.EOF {
			unterminated = len(line) > 0
			break
		}
	}
	if over := len(o.queue) - o.most; over > 0 {
		trimmed += over
		o.queue = o.queue[over:]
	}
	if trimmed > 0 {
		log.Printf("link: %d usage records waiting for your home are more than the %d a device keeps for it; the oldest %d are not sent, and stay in this device's usage", len(o.queue)+trimmed, o.most, trimmed)
	}
	return unterminated, nil
}

func (o *outbox) compact() {
	if o.lines > 2*len(o.queue)+compactSlack {
		o.rewrite()
	}
}

func (o *outbox) savePosition() {
	if err := o.pos.save(usagePosition{HomeID: o.home, Acked: o.acked, Sent: o.sent, Uncertain: o.uncertain}); err != nil {
		o.uncertain = true
		log.Printf("error: %v", err)
	}
}

func (o *outbox) enqueue(record json.RawMessage) queuedUsage {
	o.last++
	q := queuedUsage{Seq: o.last, Record: record}
	o.queue = append(o.queue, q)
	if len(o.queue) > o.most {
		if !o.dropping {
			log.Printf("link: more than %d usage records wait for your home; the oldest are not sent to it, and stay in this device's usage", o.most)
		}
		o.dropping = true
		o.queue = o.queue[len(o.queue)-o.most:]
	}
	return q
}

func (o *outbox) add(build func() json.RawMessage) {
	o.mu.Lock()
	defer o.unlock()
	if o.home == "" {
		return
	}
	record := build()
	if len(record) == 0 || len(record) > maxUsageBytes {
		return
	}
	q := o.enqueue(record)
	if o.unread {
		return
	}
	if o.torn {
		o.rewrite()
	} else if line, err := json.Marshal(q); err != nil {
		log.Printf("error: link: %v", err)
	} else if err := appendLine(o.records, append(line, '\n')); err != nil {
		o.torn = true
		log.Printf("error: link: keeping a usage record for your home in %s: %v; it is kept with the next record that can be saved", o.records, err)
	} else {
		o.lines++
		o.compact()
	}
	o.poke()
}

func (o *outbox) poke() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

func (o *outbox) online() {
	o.mu.Lock()
	if o.unread {
		o.restore()
	}
	o.inFlight, o.awaiting = 0, true
	o.unlock()
	o.poke()
}

func (o *outbox) batch() (usageMessage, bool) {
	o.mu.Lock()
	defer o.unlock()
	if o.home == "" || o.awaiting {
		return usageMessage{}, false
	}
	if o.unread {
		o.restore()
		if o.unread {
			return usageMessage{}, false
		}
		o.applyAck(o.pendingAck)
	}
	if len(o.queue) == 0 || (o.inFlight != 0 && o.now().Sub(o.sentAt) < usageResend) {
		return usageMessage{}, false
	}
	m := usageMessage{Type: msgUsage, Seq: o.queue[0].Seq}
	size := 0
	for i, q := range o.queue {
		if q.Seq != m.Seq+uint64(i) || len(m.Records) == MaxUsageBatch || (len(m.Records) > 0 && size+len(q.Record)+1 > maxUsageBytes) {
			break
		}
		m.Records = append(m.Records, q.Record)
		size += len(q.Record) + 1
	}
	o.inFlight, o.sentAt = m.Seq+uint64(len(m.Records))-1, o.now()
	if o.inFlight > o.sent {
		o.sent = o.inFlight
		o.savePosition()
	}
	return m, true
}

func (o *outbox) ack(seq uint64) {
	o.mu.Lock()
	defer o.unlock()
	if o.home == "" {
		return
	}
	o.inFlight, o.awaiting = 0, false
	if o.unread {
		o.pendingAck = seq
	} else {
		o.applyAck(seq)
	}
	o.poke()
}

func (o *outbox) applyAck(seq uint64) {
	o.pendingAck = 0
	switch {
	case seq > o.sent:
		var rest []queuedUsage
		for _, q := range o.queue {
			if q.Seq > o.sent {
				rest = append(rest, q)
			}
		}
		for i := range rest {
			rest[i].Seq = seq + 1 + uint64(i)
		}
		o.queue = rest
		o.acked, o.sent, o.last = seq, seq, seq+uint64(len(rest))
		o.rewrite()
	case seq > o.acked:
		o.acked = seq
		i := 0
		for i < len(o.queue) && o.queue[i].Seq <= seq {
			i++
		}
		o.queue = o.queue[i:]
		if len(o.queue) == 0 {
			o.dropping = false
		}
		if len(o.queue) == 0 {
			o.rewrite()
		} else {
			o.compact()
		}
	default:
		return
	}
	if len(o.queue) == 0 && !o.torn {
		o.uncertain = false
	}
	o.savePosition()
}

func (o *outbox) rewrite() {
	if len(o.queue) == 0 {
		if err := os.Remove(o.records); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("error: link: removing %s: %v", o.records, err)
			o.torn = true
			return
		}
		o.lines, o.torn = 0, false
		return
	}
	var b bytes.Buffer
	for _, q := range o.queue {
		line, err := json.Marshal(q)
		if err != nil {
			continue
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := private.WritePath(o.records, b.Bytes(), private.WriteOptions{}); err != nil {
		if !o.torn {
			log.Printf("error: link: saving %s: %v", o.records, err)
		}
		o.torn = true
		return
	}
	o.lines, o.torn = len(o.queue), false
}

func (o *outbox) leave() {
	o.mu.Lock()
	defer o.unlock()
	if o.unread {
		o.restore()
	}
	if o.unread {
		o.acked = o.sent
		o.savePosition()
	} else if o.home != "" {
		o.queue = slices.DeleteFunc(o.queue, func(q queuedUsage) bool { return q.Seq <= o.sent })
		o.acked = o.sent
		if len(o.queue) == 0 {
			o.removeFiles()
		} else {
			o.savePosition()
			o.rewrite()
		}
	}
	o.unread, o.pendingAck = false, 0
	o.home, o.acked, o.sent, o.last, o.queue, o.lines, o.inFlight, o.dropping, o.torn = "", 0, 0, 0, nil, 0, 0, false, false
}

func (o *outbox) removeFiles() {
	if err := o.pos.remove(); err != nil {
		log.Printf("error: %v", err)
	}
	if err := os.Remove(o.records); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("error: link: removing %s: %v", o.records, err)
	}
}

func appendLine(path string, line []byte) error {
	dir, name := filepath.Split(path)
	dir = filepath.Clean(dir)
	root, err := private.Dir{Path: dir}.OpenRoot(true)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0)
	if errors.Is(err, fs.ErrNotExist) {
		f, err = private.Create(root, dir, name)
	}
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := f.Chmod(private.FileMode); err != nil {
			f.Close()
			return err
		}
	}
	_, werr := f.Write(line)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

func (n *Node) SendUsage(record func() json.RawMessage) {
	n.usage.add(record)
}

func (n *Node) sendUsage(ctx context.Context, p *peer) {
	t := time.NewTimer(usageResend)
	defer t.Stop()
	for {
		if m, ok := n.usage.batch(); ok {
			if err := p.send(ctx, m); err != nil {
				return
			}
		}
		t.Reset(usageResend)
		select {
		case <-ctx.Done():
			return
		case <-n.usage.wake:
		case <-t.C:
		}
	}
}

func (h *Home) OnUsage(f func(device, name string, records []json.RawMessage) (int, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onUsage = f
}

func (h *Home) usageSeq(device string) (seq uint64, name, link string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i := h.devices.index(device); i >= 0 {
		d := h.devices.list[i]
		return d.UsageSeq, d.Name, d.TokenSHA256
	}
	return 0, "", ""
}

func (h *Home) setUsageSeq(device string, seq uint64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	i := h.devices.index(device)
	if i < 0 {
		return ErrNotFound
	}
	devices := slices.Clone(h.devices.list)
	devices[i].UsageSeq = seq
	return h.putDevices(devices)
}

func (h *Home) takeUsage(ctx context.Context, c *homeConn, device string, m usageMessage) error {
	seq, ok := h.storeUsage(device, m)
	if !ok {
		return nil
	}
	return c.send(ctx, usageAck{Type: msgUsageAck, Seq: seq})
}

func (h *Home) storingOf(device string) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.storing[device] == nil {
		h.storing[device] = &sync.Mutex{}
	}
	return h.storing[device]
}

func (h *Home) storeUsage(device string, m usageMessage) (seq uint64, ok bool) {
	storing := h.storingOf(device)
	storing.Lock()
	defer storing.Unlock()
	saved, name, link := h.usageSeq(device)
	if name == "" {
		return 0, false
	}
	have := max(saved, h.storedUsage(link))
	h.mu.Lock()
	f := h.onUsage
	h.mu.Unlock()
	if m.Seq == 0 || len(m.Records) == 0 || len(m.Records) > MaxUsageBatch || f == nil {
		return saved, true
	}
	last := m.Seq + uint64(len(m.Records)) - 1
	if last <= have {
		return have, have == saved || h.saveUsageSeq(device, link, have)
	}
	if m.Seq > have+1 {
		log.Printf("link: %s (%s) did not send %d usage records, which it dropped while this home was away", name, device, m.Seq-have-1)
	}
	base := len(m.Records) - len(m.Records[max(have+1, m.Seq)-m.Seq:])
	kept, err := f(device, name, m.Records[base:])
	if err != nil {
		log.Printf("error: link: the usage records %s (%s) sent were not stored, so it sends them again later: %v", name, device, err)
		return 0, false
	}
	upto := have
	if kept = min(max(kept, 0), len(m.Records)-base); kept > 0 {
		upto = m.Seq + uint64(base+kept) - 1
	}
	return upto, upto == saved || h.saveUsageSeq(device, link, upto)
}

func (h *Home) storedUsage(link string) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.usageStored[link]
}

func (h *Home) saveUsageSeq(device, link string, seq uint64) bool {
	err := h.setUsageSeq(device, seq)
	if err != nil {
		h.mu.Lock()
		h.usageStored[link] = seq
		h.mu.Unlock()
		log.Printf("error: link: %v", err)
	}
	return err == nil
}
