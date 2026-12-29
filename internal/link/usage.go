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
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/keptfile"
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
	Tagged    bool   `json:"tagged,omitempty"`
}

func (p *usagePosition) UnmarshalJSON(b []byte) error {
	var saved struct {
		HomeID    string  `json:"home_id"`
		Acked     *uint64 `json:"acked"`
		Sent      *uint64 `json:"sent"`
		Uncertain bool    `json:"uncertain"`
		Tagged    bool    `json:"tagged"`
	}
	if err := json.Unmarshal(b, &saved); err != nil {
		return err
	}
	*p = usagePosition{HomeID: saved.HomeID, Tagged: saved.Tagged, Uncertain: saved.Uncertain || saved.Acked == nil || saved.Sent == nil}
	if saved.Acked != nil && saved.Sent != nil {
		p.Acked, p.Sent = *saved.Acked, *saved.Sent
	}
	return nil
}

type queuedUsage struct {
	Deferred bool            `json:"deferred,omitempty"`
	Seq      uint64          `json:"seq"`
	HomeID   string          `json:"home_id"`
	Record   json.RawMessage `json:"record"`
}

func (q queuedUsage) valid() bool {
	if q.Deferred {
		return q.Seq == 0 && q.HomeID != "" && len(q.Record) > 0
	}
	return q.Seq > 0 && len(q.Record) > 0
}

type outbox struct {
	pos     jsonFile[usagePosition]
	records string
	most    int
	now     func() time.Time
	wake    chan struct{}

	generation atomic.Uint64
	count      atomic.Int64
	mu         sync.Mutex
	home       string
	unread     bool
	uncertain  bool
	posUnread  bool
	posDirty   bool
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
	if o.home == "" || o.unread || o.uncertain || o.posUnread || o.posDirty || o.torn || o.pendingAck > o.acked {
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
	o.generation.Add(1)
	o.home, o.acked, o.sent, o.last, o.queue, o.lines, o.inFlight, o.torn = home, 0, 0, 0, nil, 0, 0, false
	o.posDirty, o.posUnread, o.uncertain = false, false, false
	if home != "" {
		o.restore()
	}
}

func (o *outbox) restore() {
	p, found, err := o.pos.load()
	blocked := err != nil && !errors.Is(err, keptfile.ErrDamaged)
	pending := o.queue
	if o.posUnread && !o.unread {
		if blocked || o.torn && !o.rewrite() {
			return
		}
		pending = nil
	}
	o.posUnread = blocked
	valid := found && p.HomeID != "" && p.Acked <= p.Sent
	o.uncertain = err != nil || found && !valid || p.Uncertain
	if err != nil && !o.unread {
		log.Printf("error: link: cannot read the usage position in %s: %v", o.pos.path, err)
	}
	o.acked, o.sent = 0, 0
	if valid && p.HomeID == o.home {
		o.acked, o.sent = p.Acked, p.Sent
	}
	o.queue, o.last, o.lines = nil, o.acked, 0
	unterminated, err := o.readRecords(p, valid)
	if err != nil {
		if !o.unread {
			log.Printf("error: link: usage stays on this device until it can recover the queue for its home: %v", err)
		}
		o.unread, o.queue = true, pending
		return
	}
	o.unread = false
	if o.last < o.sent {
		o.uncertain = true
	}
	if !o.posUnread && (!valid || p.HomeID != o.home || !p.Tagged) {
		o.savePosition()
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

func (o *outbox) readRecords(p usagePosition, valid bool) (unterminated bool, err error) {
	f, err := private.Open(o.records)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	trimmed := 0
	var separate, migrate, deferred bool
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return false, err
		}
		if t := bytes.TrimSpace(line); len(t) > 0 {
			o.lines++
			var q queuedUsage
			if json.Unmarshal(t, &q) != nil || !q.valid() {
				o.uncertain, separate = true, true
			} else {
				if q.HomeID == "" && valid && !p.Tagged && !p.Uncertain {
					q.HomeID, migrate = p.HomeID, true
				}
				if !valid || q.HomeID != p.HomeID {
					o.uncertain = true
				}
				switch {
				case q.HomeID == "" && o.posUnread:
					o.queue = append(o.queue, q)
				case q.HomeID != o.home:
					separate = true
				case q.Deferred:
					deferred = true
					o.queue = append(o.queue, q)
				default:
					o.restoreRecord(q)
				}
			}
			if len(o.queue) > 2*o.most {
				trimmed += len(o.queue) - o.most
				o.queue = slices.Clone(o.queue[len(o.queue)-o.most:])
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
	if deferred && !o.posUnread {
		sort.SliceStable(o.queue, func(i, j int) bool { return !o.queue[i].Deferred && o.queue[j].Deferred })
		for i, q := range o.queue {
			if q.Deferred {
				o.last = max(o.last, o.sent) + 1
				o.queue[i].Seq, o.queue[i].Deferred = o.last, false
				migrate = true
			}
		}
	}
	if separate {
		if err := o.separateRecords(); err != nil {
			return false, err
		}
		unterminated = false
	} else if migrate {
		if !o.rewrite() {
			return false, errors.New("could not save the updated usage records")
		}
		unterminated = false
	}
	return unterminated, nil
}

func (o *outbox) restoreRecord(q queuedUsage) {
	if q.Seq <= o.acked {
		return
	}
	if q.Seq <= o.last {
		o.uncertain = true
		return
	}
	if q.Record[0] != '{' {
		o.uncertain = true
	}
	o.last = q.Seq
	o.queue = append(o.queue, q)
}

func (o *outbox) separateRecords() error {
	dir, active := filepath.Split(o.records)
	root, err := private.Dir{Path: dir}.OpenRoot(false)
	if err != nil {
		return err
	}
	defer root.Close()
	name, err := private.TempName("home-usage-saved-")
	if err != nil {
		return err
	}
	if err := root.Link(active, name); err != nil {
		return err
	}
	if err := private.SyncDir(root); err != nil {
		_ = root.Remove(name)
		return err
	}
	if !o.rewrite() {
		old, err := root.Stat(name)
		current, statErr := root.Stat(active)
		if err == nil && statErr == nil && os.SameFile(old, current) {
			_ = root.Remove(name)
		}
		return errors.New("could not separate the usage records by home")
	}
	log.Printf("link: the original usage queue is saved in %s because some records could not be matched to this home", filepath.Join(dir, name))
	return nil
}

func (o *outbox) compact() {
	if o.lines > 2*len(o.queue)+compactSlack {
		o.rewrite()
	}
}

func (o *outbox) savePosition() {
	if o.posDirty {
		if _, _, err := o.pos.load(); err != nil && !errors.Is(err, keptfile.ErrDamaged) {
			return
		}
	}
	err := o.pos.save(usagePosition{HomeID: o.home, Acked: o.acked, Sent: o.sent, Uncertain: o.uncertain, Tagged: true})
	if err != nil && !o.posDirty {
		log.Printf("error: %v", err)
	}
	o.posDirty = err != nil
}

func (o *outbox) enqueue(record json.RawMessage) queuedUsage {
	q := queuedUsage{HomeID: o.home, Record: record, Deferred: o.posUnread}
	if !q.Deferred {
		o.last++
		q.Seq = o.last
	}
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
	if o.unread || o.posUnread {
		o.restore()
		if o.unread || o.posUnread {
			return usageMessage{}, false
		}
		o.applyAck(o.pendingAck)
	}
	if o.posDirty {
		o.savePosition()
		if o.posDirty {
			return usageMessage{}, false
		}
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
		previous := o.sent
		o.sent = o.inFlight
		o.savePosition()
		if o.posDirty {
			o.sent, o.inFlight = previous, 0
			return usageMessage{}, false
		}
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
	if o.unread || o.posUnread {
		o.pendingAck = max(o.pendingAck, seq)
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

func (o *outbox) encodedQueue() ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	for _, q := range o.queue {
		if err := e.Encode(q); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

func (o *outbox) rewrite() bool {
	if len(o.queue) == 0 {
		if err := os.Remove(o.records); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("error: link: removing %s: %v", o.records, err)
			o.torn = true
			return false
		}
		o.lines, o.torn = 0, false
		return true
	}
	b, err := o.encodedQueue()
	if err == nil {
		err = private.WritePath(o.records, b, private.WriteOptions{})
	}
	if err != nil {
		if !o.torn {
			log.Printf("error: link: saving %s: %v", o.records, err)
		}
		o.torn = true
		return false
	}
	o.lines, o.torn = len(o.queue), false
	return true
}

func (o *outbox) leave() {
	o.mu.Lock()
	defer o.unlock()
	o.generation.Add(1)
	if o.unread || o.posUnread {
		o.restore()
	}
	if o.unread {
		if p, found, err := o.pos.load(); err == nil && found && p.HomeID == o.home && p.Sent > p.Acked {
			p.Acked = p.Sent
			if err := o.pos.save(p); err != nil {
				log.Printf("error: %v", err)
			}
		}
		if len(o.queue) > 0 {
			if err := o.saveUnsent(); err != nil {
				log.Printf("error: link: saving unsent usage while unlinking: %v", err)
			}
		}
	} else if o.posUnread {
		if o.torn {
			o.rewrite()
		}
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

func (o *outbox) saveUnsent() error {
	b, err := o.encodedQueue()
	if err != nil {
		return err
	}
	name, err := private.TempName("home-usage-saved-")
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(o.records), name)
	if err := private.WritePath(path, b, private.WriteOptions{NoReplace: true}); err != nil {
		return err
	}
	log.Printf("link: while unlinking, unsent usage was saved separately in %s", path)
	return nil
}

func (o *outbox) removeFiles() {
	if err := os.Remove(o.records); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("error: link: removing %s: %v", o.records, err)
		o.savePosition()
		return
	}
	if !o.posDirty {
		if err := o.pos.remove(); err != nil {
			log.Printf("error: %v", err)
		}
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

func (n *Node) LinkGeneration() uint64 { return n.usage.generation.Load() }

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
