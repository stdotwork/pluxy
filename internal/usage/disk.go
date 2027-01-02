package usage

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

const (
	recordVersion       = 1
	summaryVersion      = 1
	seqMarkVersion      = 1
	defaultCloseTimeout = 5 * time.Second
	defaultFlushTimeout = 2 * time.Second
	heldRetry           = 5 * time.Second
	maxHeldEvents       = 20_000
	dayLayout           = "2006-01-02"
	daySuffix           = ".jsonl"
	summarySubdir       = "summary"
	summarySuffix       = ".json"
	seqFile             = "seq.json"
)

var ErrCloseTimeout = errors.New("usage: writer drain timed out on close")

type Options struct {
	Dir       string
	MaxEvents int
	MaxAge    time.Duration
	KeepDays  *int
	QueueSize int
}

type diskEvent struct {
	V         int    `json:"v"`
	HomeKeyID string `json:"home_key_id,omitempty"`
	Event
}

type summaryKey struct {
	Hour          int    `json:"hour"`
	Model         string `json:"model,omitempty"`
	Provider      string `json:"provider,omitempty"`
	Account       string `json:"account,omitempty"`
	KeyID         string `json:"key_id,omitempty"`
	HomeKeyID     string `json:"home_key_id,omitempty"`
	Device        string `json:"device,omitempty"`
	DeviceName    string `json:"device_name,omitempty"`
	Failed        bool   `json:"failed,omitempty"`
	afterMidnight bool
}

type summaryRow struct {
	summaryKey
	Requests   int64 `json:"requests"`
	LatencyMS  int64 `json:"latency_ms,omitempty"`
	Input      int64 `json:"input_tokens,omitempty"`
	Output     int64 `json:"output_tokens,omitempty"`
	Reasoning  int64 `json:"reasoning_tokens,omitempty"`
	Cached     int64 `json:"cached_tokens,omitempty"`
	CacheWrite int64 `json:"cache_creation_tokens,omitempty"`
	Total      int64 `json:"total_tokens,omitempty"`

	TTFTMS               int64   `json:"ttft_ms,omitempty"`
	TTFTCount            int64   `json:"ttft_count,omitempty"`
	CostUSD              float64 `json:"cost_usd,omitempty"`
	SubscriptionCostUSD  float64 `json:"subscription_cost_usd,omitempty"`
	Unpriced             int64   `json:"unpriced_requests,omitempty"`
	UnpricedSubscription int64   `json:"unpriced_subscription_requests,omitempty"`
}

type daySummaryFile struct {
	V        int          `json:"v"`
	Day      string       `json:"day"`
	RawBytes int64        `json:"raw_bytes,omitempty"`
	Oldest   *time.Time   `json:"oldest,omitempty"`
	Rows     []summaryRow `json:"rows"`
}

type seqMark struct {
	V   int    `json:"v"`
	Seq uint64 `json:"seq"`
}

func Open(opts Options) (*Store, error) {
	return openStore(opts, time.Now, nil)
}

func openStore(opts Options, now func() time.Time, writeLine func(day string, line []byte) error) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	maxEvents := opts.MaxEvents
	if maxEvents <= 0 {
		maxEvents = DefaultMaxEvents
	}
	maxEvents = min(maxEvents, MaxMaxEvents)
	maxAge := opts.MaxAge
	if maxAge <= 0 {
		maxAge = DefaultMaxAge
	}
	keepDays := DefaultKeepDays
	if opts.KeepDays != nil {
		keepDays = max(0, *opts.KeepDays)
	}
	queueSize := opts.QueueSize
	if queueSize <= 0 {
		queueSize = DefaultQueueSize
	}

	s := &Store{
		maxEvents:    maxEvents,
		maxAge:       maxAge,
		now:          now,
		dir:          opts.Dir,
		closeTimeout: defaultCloseTimeout,
		flushTimeout: defaultFlushTimeout,
		writeLine:    writeLine,
		syncFile:     (*os.File).Sync,
		saveSeq:      func(data []byte) error { return writeFileAtomic(opts.Dir, seqFile, data) },
	}
	s.keepDays.Store(int64(keepDays))

	if s.dir != "" {
		checked, err := private.Dir{Path: s.dir}.Open(false)
		if err == nil {
			if runtime.GOOS != "windows" {
				if err := checked.Chmod(private.DirMode); err != nil {
					checked.Close()
					return nil, err
				}
			}
			checked.Close()
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		initialDay := s.now().UTC().Format(dayLayout)
		if err := s.refill(); err != nil {
			return nil, err
		}
		s.summaries = map[string]*daySummaryFile{}
		s.prune()
		s.writeSeqMark()
		s.writeCh = make(chan *Event, queueSize)
		s.flushCh = make(chan flushRequest, 16)
		s.importCh = make(chan importJob)
		s.pruneCh = make(chan struct{}, 1)
		s.done = make(chan struct{})
		go s.writerLoop(initialDay)
	}
	return s, nil
}

func (s *Store) SetKeepDays(days int) {
	if days < 0 {
		days = DefaultKeepDays
	}
	prev := s.keepDays.Swap(int64(days))
	if days > 0 && (prev == 0 || int64(days) < prev) && s.pruneCh != nil {
		select {
		case s.pruneCh <- struct{}{}:
		default:
		}
	}
}

func (s *Store) Close() error {
	if s.writeCh == nil {
		return nil
	}
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.writeCh)
	}
	s.mu.Unlock()

	stall := s.closeTimeout
	if stall <= 0 {
		stall = defaultCloseTimeout
	}
	drained := false
	s.awaitWriter(stall, func(stalled <-chan time.Time) bool {
		select {
		case <-s.done:
			drained = true
			return true
		case <-stalled:
			return false
		}
	})
	if !drained {
		return ErrCloseTimeout
	}
	return nil
}

func (s *Store) refill() error {
	now := s.now()
	nowUTC := now.UTC()
	cutoff := now.Add(-s.maxAge)
	today := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)
	first := today.AddDate(0, 0, -1)
	if c := cutoff.UTC(); c.Before(first) {
		first = time.Date(c.Year(), c.Month(), c.Day(), 0, 0, 0, 0, time.UTC)
	}
	var days []string
	for day := first; !day.After(today); day = day.AddDate(0, 0, 1) {
		days = append(days, day.Format(dayLayout))
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if ahead := nowUTC.Add(maxFutureSkew); ahead.Day() != nowUTC.Day() {
		day := ahead.Format(dayLayout)
		if _, err := os.Lstat(filepath.Join(s.dir, day+daySuffix)); err == nil {
			s.markIncompleteDay(day)
		}
	}
	s.daySeq = make(map[string]uint64)
	var prevRec time.Time
	restore := func(e Event) {
		rec := e.Timestamp
		if e.LatencyMS > 0 {
			rec = rec.Add(time.Duration(e.LatencyMS) * time.Millisecond)
		}
		if rec.Before(prevRec) {
			rec = prevRec
		}
		prevRec = rec
		if rec.Before(cutoff) {
			s.markIncomplete(e)
			return
		}
		e.recorded = rec
		s.appendRing(e, false)
	}
	for _, day := range days {
		path := filepath.Join(s.dir, day+daySuffix)
		var prior []Event
		var last uint64
		err := readDayFile(path, func(e Event) {
			if e.Seq == 0 {
				s.markIncomplete(e)
				return
			}
			if last == 0 && e.Seq < s.seq && s.n != 0 {
				prior = s.events()
				s.head, s.n = 0, 0
				prevRec = time.Time{}
			}
			last = e.Seq
			s.seq = max(s.seq, e.Seq)
			for len(prior) > 0 && prior[0].Seq < e.Seq {
				restore(prior[0])
				prior = prior[1:]
			}
			restore(e)
		})
		if err != nil {
			return err
		}
		s.daySeq[day] = last
		for _, e := range prior {
			restore(e)
		}
	}
	for i := range s.ring {
		s.ring[i].share()
	}
	seqPath := filepath.Join(s.dir, seqFile)
	mark, err := readSeqMark(seqPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("usage: %s: %v", seqPath, err)
	}
	var marked time.Time
	if mark > 0 {
		if info, err := os.Stat(seqPath); err == nil {
			marked = info.ModTime()
		}
	}
	if err := s.refillOtherDays(days[0], days[len(days)-1], mark, marked); err != nil {
		return err
	}
	s.seq = max(s.seq, mark)
	s.openSeq = s.seq
	return nil
}

func readSeqMark(path string) (uint64, error) {
	raw, err := private.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var m seqMark
	if err := json.Unmarshal(raw, &m); err != nil {
		return 0, err
	}
	if m.V != seqMarkVersion {
		return 0, fmt.Errorf("version %d, want %d", m.V, seqMarkVersion)
	}
	return m.Seq, nil
}

func (s *Store) writeSeqMark() {
	s.mu.Lock()
	seq := s.seq
	s.mu.Unlock()
	if seq == 0 {
		return
	}
	b, err := json.Marshal(seqMark{V: seqMarkVersion, Seq: seq})
	if err == nil {
		err = s.saveSeq(append(b, '\n'))
	}
	if err != nil {
		log.Printf("error: usage: recording seq %d in %s failed: %v", seq, filepath.Join(s.dir, seqFile), err)
	}
}

func (s *Store) refillOtherDays(first, last string, mark uint64, marked time.Time) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var tail [4096]byte
	for _, entry := range entries {
		day, ok := strings.CutSuffix(entry.Name(), daySuffix)
		if !ok || (day >= first && day <= last) || !entry.Type().IsRegular() {
			continue
		}
		if _, err := time.Parse(dayLayout, day); err != nil {
			continue
		}
		path := filepath.Join(s.dir, entry.Name())
		seq, err := daySequenceBound(path, tail[:], mark, marked)
		if err != nil {
			if mark == 0 && s.seq == 0 {
				return err
			}
			log.Printf("usage: reading the last request on %s: %v", day, err)
			continue
		}
		s.daySeq[day] = seq
		s.seq = max(s.seq, seq)
	}
	return nil
}

func daySequenceBound(path string, tail []byte, mark uint64, marked time.Time) (uint64, error) {
	f, err := private.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	start := max(int64(0), info.Size()-int64(len(tail)))
	n, err := f.ReadAt(tail, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	lines := bytes.Split(tail[:n], []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		if i == 0 && start > 0 {
			break
		}
		if e, ok := decodeRecord(lines[i]); ok && e.Seq > 0 {
			return e.Seq, nil
		}
	}
	if start == 0 {
		return 0, nil
	}
	if info.ModTime().Before(marked) {
		return mark, nil
	}
	var seq uint64
	keep := func(line []byte) bool { return !bytes.Contains(line, []byte(`"seq":0,`)) }
	err = readDayRecords(f, keep, func(e Event) { seq = max(seq, e.Seq) })
	return seq, err
}

func readDayFile(path string, fn func(Event)) error { return readDayFileLines(path, 0, nil, fn) }

func readDayFileLines(path string, after uint64, keep func([]byte) bool, fn func(Event)) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("usage: %s is not a regular file", path)
	}
	f, err := private.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer f.Close()

	if after != 0 {
		return readDayTail(f, after, fn)
	}
	return readDayRecords(f, keep, fn)
}

const recordBatch = 4096

func readDayRecords(f io.Reader, keep func([]byte) bool, fn func(Event)) error {
	r := bufio.NewReaderSize(f, 64<<10)
	lines := make([][]byte, 0, 64)
	for {
		lines = lines[:0]
		var err error
		for err == nil && len(lines) < recordBatch {
			var line []byte
			line, err = r.ReadSlice('\n')
			if err == bufio.ErrBufferFull {
				line = bytes.Clone(line)
				var tail []byte
				tail, err = r.ReadBytes('\n')
				line = append(line, tail...)
			}
			if keep == nil || keep(line) {
				lines = append(lines, bytes.Clone(line))
			}
		}
		for _, e := range decodeRecords(lines) {
			if e.V == recordVersion {
				fn(e.Event)
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func decodeRecords(lines [][]byte) []diskEvent {
	out := make([]diskEvent, len(lines))
	const each = 128
	var next atomic.Int64
	decode := func() {
		for {
			end := int(next.Add(each))
			for i := end - each; i < min(end, len(lines)); i++ {
				if e, ok := decodeRecord(lines[i]); ok {
					out[i] = diskEvent{V: recordVersion, Event: e}
				}
			}
			if end >= len(lines) {
				return
			}
		}
	}
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 8, (len(lines)-1)/each) {
		wg.Go(decode)
	}
	decode()
	wg.Wait()
	return out
}

func decodeRecord(line []byte) (Event, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return Event{}, false
	}
	var row diskEvent
	err := json.Unmarshal(line, &row)
	if row.HomeKeyID != "" {
		row.Event.HomeKey = &Key{ID: row.HomeKeyID}
	}
	return row.Event, err == nil && row.V == recordVersion
}

func (s *Store) writerLoop(initialDay string) {
	defer close(s.done)
	defer s.writeSeqMark()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	w := &dayWriter{dir: s.dir, lastPrunedDay: initialDay, writeLine: s.writeLine, prune: s.prune, syncFile: func(f *os.File) error { return s.syncFile(f) }}
	defer w.close()
	held := &heldEvents{s: s, w: w, most: maxHeldEvents}
	defer held.giveUp()
	retry := time.NewTicker(heldRetry)
	defer retry.Stop()

	for {
		select {
		case ev, ok := <-s.writeCh:
			if !ok {
				return
			}
			held.add(*ev)
		case req := <-s.flushCh:
			for draining := true; draining; {
				select {
				case ev, ok := <-s.writeCh:
					if !ok {
						close(req.done)
						return
					}
					held.add(*ev)
				default:
					draining = false
				}
			}
			held.write()
			if req.sync {
				w.sync()
			}
			close(req.done)
		case job := <-s.importCh:
			held.write()
			s.writeImport(w, job)
		case <-retry.C:
			held.write()
		case <-s.pruneCh:
			w.close()
			s.prune()
		case <-ticker.C:
			w.close()
			s.prune()
		}
	}
}

func (s *Store) countWriteError(ev Event, err error) {
	if err == nil {
		return
	}
	s.writeErrs.Add(1)
	log.Printf("error: usage: writing event %d failed: %v", ev.Seq, err)
}

type heldEvents struct {
	s      *Store
	w      *dayWriter
	events []Event
	most   int
}

func (h *heldEvents) add(ev Event) {
	h.events = append(h.events, ev)
	h.write()
	if len(h.events) > h.most {
		h.events = h.events[1:]
		h.s.writeErrs.Add(1)
	}
	h.s.unwritten.Store(uint64(len(h.events)))
}

func (h *heldEvents) write() {
	waited := h.s.unwritten.Load()
	for len(h.events) > 0 {
		err := h.s.writeEvent(h.w, h.events[0])
		var unwritable *json.UnsupportedValueError
		if errors.As(err, &unwritable) {
			h.s.countWriteError(h.events[0], err)
		} else if err != nil {
			if waited == 0 {
				log.Printf("error: usage: event %d is not saved; core keeps it and what follows in memory and tries again: %v", h.events[0].Seq, err)
			}
			break
		}
		h.events = h.events[1:]
	}
	if waited > 0 && len(h.events) == 0 {
		log.Printf("usage: the events that waited to be saved are saved")
	}
	h.s.unwritten.Store(uint64(len(h.events)))
}

func (h *heldEvents) giveUp() {
	h.write()
	if n := len(h.events); n > 0 {
		log.Printf("error: usage: %d events could not be saved and are lost", n)
	}
}

func (s *Store) writeEvent(w *dayWriter, e Event) error {
	defer s.wrote.Add(1)
	t := e.Timestamp
	if t.IsZero() {
		t = e.recorded
	}
	day := t.UTC().Format(dayLayout)
	b, err := json.Marshal(diskEvent{V: recordVersion, HomeKeyID: e.homeKeyID(), Event: e})
	if err != nil {
		return err
	}
	b = append(b, '\n')
	now := s.now().UTC()
	today := now.Format(dayLayout)
	if w.prune != nil && w.lastPrunedDay != today {
		w.close()
		w.prune()
		w.lastPrunedDay = today
	}
	closed := day < today
	counted := false
	if closed && e.Seq != 0 {
		if counted, err = s.addToOnlySummary(day, &e, now); err != nil {
			return err
		}
	}
	if !counted {
		if err := w.append(day, b); err != nil {
			return err
		}
		if closed {
			s.invalidateClosedSummary(day)
		}
	}
	if e.Seq > s.writtenSeq.Load() {
		s.writtenSeq.Store(e.Seq)
	}
	return nil
}

type dayWriter struct {
	dir           string
	day           string
	file          *os.File
	root          *os.Root
	lastPrunedDay string
	writeLine     func(day string, line []byte) error
	prune         func()
	unsynced      []string
	syncFile      func(*os.File) error
}

func (w *dayWriter) sync() {
	if len(w.unsynced) == 0 {
		return
	}
	root, err := private.Dir{Path: w.dir}.OpenRoot(false)
	if err == nil {
		defer root.Close()
		for _, day := range w.unsynced {
			f, openErr := root.OpenFile(day+daySuffix, os.O_RDWR, 0)
			if errors.Is(openErr, fs.ErrNotExist) {
				continue
			}
			if openErr == nil {
				openErr = errors.Join(w.syncFile(f), f.Close())
			}
			err = errors.Join(err, openErr)
		}
		err = errors.Join(err, private.SyncDir(root))
	}
	if err != nil {
		log.Printf("error: usage: records just saved may be lost if the power fails now: %v", err)
		return
	}
	w.unsynced = nil
}

func (w *dayWriter) close() {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	if w.root != nil {
		_ = w.root.Close()
		w.root = nil
	}
	w.day = ""
}

func (w *dayWriter) append(day string, line []byte) error {
	if w.writeLine != nil {
		return w.writeLine(day, line)
	}
	if w.file == nil || w.day != day {
		w.close()
		f, root, err := openAppendFile(w.dir, day+daySuffix)
		if err != nil {
			return err
		}
		w.file, w.root, w.day = f, root, day
	}
	n, err := w.file.Write(line)
	if err != nil || n != len(line) {
		if st, serr := w.file.Stat(); serr == nil && n > 0 {
			_ = w.file.Truncate(st.Size() - int64(n))
		}
		w.close()
		if err != nil {
			return err
		}
		return io.ErrShortWrite
	}
	if !slices.Contains(w.unsynced, day) {
		w.unsynced = append(w.unsynced, day)
	}
	return nil
}

func openAppendFile(dir, name string) (*os.File, *os.Root, error) {
	d := private.Dir{Path: dir}
	checked, err := d.Open(true)
	if err != nil {
		return nil, nil, err
	}
	if runtime.GOOS != "windows" {
		if err := checked.Chmod(private.DirMode); err != nil {
			checked.Close()
			return nil, nil, err
		}
	}
	root, err := d.Root(checked)
	checked.Close()
	if err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, name)
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		root.Close()
		return nil, nil, fmt.Errorf("usage: %s is not a regular file", path)
	}
	f, err := private.Create(root, dir, name)
	if errors.Is(err, fs.ErrExist) {
		f, err = root.OpenFile(name, os.O_RDWR|os.O_APPEND, 0)
		if err == nil && runtime.GOOS != "windows" {
			if err = f.Chmod(private.FileMode); err != nil {
				f.Close()
			}
		}
	}
	if err != nil {
		root.Close()
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil {
		var at os.FileInfo
		if at, err = root.Lstat(name); err == nil && (!at.Mode().IsRegular() || !os.SameFile(st, at)) {
			err = fmt.Errorf("usage: %s is not a regular file", path)
		}
	}
	if err == nil {
		var ok bool
		var owner string
		if ok, owner, err = private.Owner(f); err == nil && !ok {
			err = fmt.Errorf("usage: %s is owned by %s, not by this user; move it away", path, owner)
		}
	}
	if err != nil {
		f.Close()
		root.Close()
		return nil, nil, err
	}
	if st.Size() > 0 && !endsWithNewline(f, st.Size()) {
		_, _ = f.Write([]byte{'\n'})
	}
	return f, root, nil
}

func endsWithNewline(f *os.File, size int64) bool {
	var buf [1]byte
	if _, err := f.ReadAt(buf[:], size-1); err != nil {
		return true
	}
	return buf[0] == '\n'
}

func (s *Store) rawCutoff(now time.Time) string {
	keep := int(s.keepDays.Load())
	if keep <= 0 {
		return ""
	}
	return now.UTC().AddDate(0, 0, 1-keep).Format(dayLayout)
}

func (s *Store) prune() {
	cutoff := s.rawCutoff(s.now())
	if s.dir == "" || cutoff == "" {
		return
	}

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	s.writeSeqMark()
	for _, e := range entries {
		if e.IsDir() || !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		stem, ok := strings.CutSuffix(name, daySuffix)
		if !ok || len(stem) != len(dayLayout) {
			continue
		}
		if _, err := time.Parse(dayLayout, stem); err != nil || stem >= cutoff {
			continue
		}
		s.loadDaySummaries([]string{stem})
		if rawPath := filepath.Join(s.dir, name); readSummaryFile(filepath.Join(s.dir, summarySubdir, stem+summarySuffix), stem, rawPath) != nil {
			s.sumMu.Lock()
			if os.Remove(rawPath) == nil {
				s.forgetBoundaries(stem)
			}
			s.sumMu.Unlock()
		}
	}
}

type flushRequest struct {
	done chan struct{}
	sync bool
}

func (s *Store) Flush() { s.flush(false) }

func (s *Store) Sync() { s.flush(true) }

func (s *Store) flush(sync bool) {
	if s.writeCh == nil {
		return
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		s.awaitWriter(s.flushTimeout, func(stalled <-chan time.Time) bool {
			select {
			case <-s.done:
				return true
			case <-stalled:
				return false
			}
		})
		return
	}
	ack := make(chan struct{})
	queued := false
	s.awaitWriter(s.flushTimeout, func(stalled <-chan time.Time) bool {
		select {
		case s.flushCh <- flushRequest{done: ack, sync: sync}:
			queued = true
			return true
		case <-s.done:
			return true
		case <-stalled:
			return false
		}
	})
	if !queued {
		return
	}
	s.awaitWriter(s.flushTimeout, func(stalled <-chan time.Time) bool {
		select {
		case <-ack:
			return true
		case <-s.done:
			return true
		case <-stalled:
			return false
		}
	})
}

func (s *Store) awaitWriter(stall time.Duration, wait func(stalled <-chan time.Time) (finished bool)) {
	seen := s.wrote.Load()
	for {
		timer := time.NewTimer(stall)
		finished := wait(timer.C)
		timer.Stop()
		if finished {
			return
		}
		now := s.wrote.Load()
		if now == seen {
			return
		}
		seen = now
	}
}

func (s *Store) invalidateClosedSummary(day string) {
	s.sumMu.Lock()
	defer s.sumMu.Unlock()
	if s.summaries != nil {
		delete(s.summaries, day)
		s.forgetBoundaries(day)
	}
	_ = os.Remove(filepath.Join(s.dir, summarySubdir, day+summarySuffix))
}

func (s *Store) onlySummary(day string) bool {
	rawPath := filepath.Join(s.dir, day+daySuffix)
	if _, err := os.Lstat(rawPath); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return readSummaryFile(filepath.Join(s.dir, summarySubdir, day+summarySuffix), day, rawPath) != nil
}

func (s *Store) addToOnlySummary(day string, e *Event, now time.Time) (bool, error) {
	rawPath := filepath.Join(s.dir, day+daySuffix)
	if _, err := os.Lstat(rawPath); !errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	s.sumMu.Lock()
	defer s.sumMu.Unlock()
	sumPath := filepath.Join(s.dir, summarySubdir, day+summarySuffix)
	kept := readSummaryFile(sumPath, day, rawPath)
	if kept == nil {
		if day >= s.rawCutoff(now) {
			return false, nil
		}
		if _, err := os.Lstat(sumPath); !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("usage: cannot read the summary of %s", day)
		}
		kept = &daySummaryFile{V: summaryVersion, Day: day}
	}
	var one hourRows
	one.add(e, e.Timestamp.UTC().Hour())
	i := slices.IndexFunc(kept.Rows, func(r summaryRow) bool { return r.summaryKey == one.rows[0].summaryKey })
	if i < 0 {
		kept.Rows = append(kept.Rows, one.rows[0])
		slices.SortFunc(kept.Rows, compareRows)
	} else {
		kept.Rows[i].add(e)
	}
	if one.oldest != nil && (kept.Oldest == nil || one.oldest.Before(*kept.Oldest)) {
		kept.Oldest = one.oldest
	}
	if err := writeSummaryFileAtomic(filepath.Dir(sumPath), sumPath, kept); err != nil {
		return false, err
	}
	s.summaries[day] = kept
	return true, nil
}

func (f Filter) includesDay(day string) bool {
	start, err := time.Parse(dayLayout, day)
	return err == nil && (f.Since.IsZero() || start.AddDate(0, 0, 1).After(f.Since)) && (f.Until.IsZero() || start.Before(f.Until))
}

func (s *Store) needsDayFlush(f Filter, todayDay string, incompleteToday bool) bool {
	written := max(s.openSeq, s.writtenSeq.Load())
	if written >= s.queuedSeq.Load() {
		return false
	}
	if incompleteToday {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for day, seq := range s.daySeq {
		if seq > written && day < todayDay && f.includesDay(day) {
			return true
		}
	}
	return false
}

func (s *Store) listClosedDays(f Filter, todayDay string, incompleteToday bool) []string {
	if s.needsDayFlush(f, todayDay, incompleteToday) {
		s.Flush()
	}
	daySet := map[string]struct{}{}
	addFromDir := func(dir, suffix string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() || !e.Type().IsRegular() {
				continue
			}
			stem, ok := strings.CutSuffix(e.Name(), suffix)
			if !ok || len(stem) != len(dayLayout) || stem >= todayDay {
				continue
			}
			if f.includesDay(stem) {
				daySet[stem] = struct{}{}
			}
		}
	}
	addFromDir(s.dir, daySuffix)
	addFromDir(filepath.Join(s.dir, summarySubdir), summarySuffix)
	days := make([]string, 0, len(daySet))
	for d := range daySet {
		days = append(days, d)
	}
	slices.Sort(days)
	return days
}

func (s *Store) summaryDays(f Filter, todayDay string, incompleteToday bool) []*daySummaryFile {
	return s.summaryDaysWithBoundaries(f, todayDay, incompleteToday, f.boundaries(nil))
}

func (s *Store) summaryDaysWithBoundaries(f Filter, todayDay string, incompleteToday bool, boundaries map[string]*boundaryDay) []*daySummaryFile {
	days := s.listClosedDays(f, todayDay, incompleteToday)
	if len(days) == 0 {
		return nil
	}
	return s.loadSummaries(days, boundaries)
}

func (s *Store) loadDaySummaries(days []string) []*daySummaryFile {
	return s.loadSummaries(days, nil)
}

func (s *Store) loadSummaries(days []string, boundaries map[string]*boundaryDay) []*daySummaryFile {
	s.sumMu.Lock()
	defer s.sumMu.Unlock()
	found := make([]*daySummaryFile, len(days))
	var wg sync.WaitGroup
	turns := make(chan struct{}, min(8, runtime.GOMAXPROCS(0)))
	for i, day := range days {
		rawPath := filepath.Join(s.dir, day+daySuffix)
		b := boundaries[day]
		var cached *daySummaryFile
		if ds := s.summaries[day]; ds != nil && summaryFitsDayFile(ds, rawPath) {
			if b == nil || !b.populated(ds.Rows) || b.reuse(s, rawPath) {
				found[i] = ds
				continue
			}
			cached = ds
		}
		wg.Go(func() {
			turns <- struct{}{}
			defer func() { <-turns }()
			found[i] = s.readDaySummary(day, rawPath, cached, b)
		})
	}
	wg.Wait()
	out := make([]*daySummaryFile, 0, len(days)+len(boundaries))
	for i, ds := range found {
		if ds == nil {
			delete(s.summaries, days[i])
			continue
		}
		s.summaries[days[i]] = ds
		out = s.appendDay(out, ds, boundaries[days[i]])
	}
	return out
}

func (s *Store) readDaySummary(day, rawPath string, ds *daySummaryFile, b *boundaryDay) *daySummaryFile {
	sumPath := filepath.Join(s.dir, summarySubdir, day+summarySuffix)
	if ds == nil {
		ds = readSummaryFile(sumPath, day, rawPath)
	}
	if ds != nil && (b == nil || !b.populated(ds.Rows)) {
		return ds
	}
	at, err := os.Lstat(rawPath)
	if err != nil || !at.Mode().IsRegular() {
		return ds
	}
	file, err := private.Open(rawPath)
	if err != nil {
		return ds
	}
	defer file.Close()
	rawFile, err := file.Stat()
	if err != nil || !os.SameFile(at, rawFile) {
		return ds
	}
	rawBytes := rawFile.Size()
	if ds != nil && ds.RawBytes != rawBytes {
		ds = nil
	}
	if s.onReadRaw != nil {
		s.rawReadMu.Lock()
		s.onReadRaw(day)
		s.rawReadMu.Unlock()
	}
	var hours hourRows
	snapshot := &io.LimitedReader{R: file, N: rawBytes}
	var keep func([]byte) bool
	if ds != nil && len(b.clipped.midnights) > 0 {
		keep = b.mayHold
	}
	if err := readDayRecords(snapshot, keep, func(e Event) {
		hour := e.Timestamp.UTC().Hour()
		if ds == nil {
			hours.add(&e, hour)
		}
		if b != nil {
			b.add(&e, hour)
		}
	}); err != nil || snapshot.N != 0 {
		return ds
	}
	if b != nil {
		b.finish(rawFile)
	}
	if ds != nil {
		return ds
	}
	rows := append([]summaryRow{}, hours.rows...)
	slices.SortFunc(rows, compareRows)
	ds = &daySummaryFile{V: summaryVersion, Day: day, RawBytes: rawBytes, Oldest: hours.oldest, Rows: rows}
	if err := writeSummaryFileAtomic(filepath.Join(s.dir, summarySubdir), sumPath, ds); err != nil {
		log.Printf("error: usage: writing the summary of %s failed: %v", day, err)
	}
	return ds
}

func readSummaryFile(sumPath, day, rawPath string) *daySummaryFile {
	raw, err := private.ReadFile(sumPath)
	if err != nil {
		return nil
	}
	var ds daySummaryFile
	if json.Unmarshal(raw, &ds) != nil || ds.V != summaryVersion || ds.Day != day || ds.Rows == nil || !summaryFitsDayFile(&ds, rawPath) {
		return nil
	}
	return &ds
}

func compareRows(a, b summaryRow) int {
	return cmp.Or(
		cmp.Compare(a.Hour, b.Hour),
		cmp.Compare(a.Model, b.Model),
		cmp.Compare(a.Provider, b.Provider),
		cmp.Compare(a.Account, b.Account),
		cmp.Compare(a.KeyID, b.KeyID),
		cmp.Compare(a.HomeKeyID, b.HomeKeyID),
		cmp.Compare(a.Device, b.Device),
		cmp.Compare(a.DeviceName, b.DeviceName),
		cmp.Compare(boolInt(a.Failed), boolInt(b.Failed)),
	)
}

func summaryFitsDayFile(ds *daySummaryFile, rawPath string) bool {
	info, err := os.Lstat(rawPath)
	if err != nil {
		return true
	}
	return !info.Mode().IsRegular() || info.Size() == ds.RawBytes
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func writeSummaryFileAtomic(sumDir, finalPath string, ds *daySummaryFile) error {
	b, err := json.Marshal(ds)
	if err != nil {
		return err
	}
	return writeFileAtomic(sumDir, filepath.Base(finalPath), append(b, '\n'))
}

func writeFileAtomic(dir, name string, b []byte) error {
	d := private.Dir{Path: dir}
	checked, err := d.Open(true)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := checked.Chmod(private.DirMode); err != nil {
			checked.Close()
			return err
		}
	}
	root, err := d.Root(checked)
	checked.Close()
	if err != nil {
		return err
	}
	defer root.Close()
	return private.Write(root, dir, "."+name+".tmp-", name, b, private.WriteOptions{})
}

func (s *Store) readToday(day string, start time.Time, visit func(Event)) (uint64, bool) {
	path := filepath.Join(s.dir, day+daySuffix)
	if _, err := os.Lstat(path); err != nil {
		return 0, false
	}
	if s.onReadRaw != nil {
		s.onReadRaw(day)
	}
	var last uint64
	err := readDayFile(path, func(e Event) {
		last = max(last, e.Seq)
		if !e.Timestamp.Before(start) {
			visit(e)
		}
	})
	return last, err == nil
}

func (s *Store) collectTodayEvents(snap ringSnapshot) []Event {
	if !snap.incomplete {
		return snap.events
	}
	var out []Event
	maxFileSeq, ok := s.readToday(snap.day, snap.start, func(e Event) {
		out = append(out, e)
	})
	if !ok {
		return snap.events
	}
	for _, e := range snap.events {
		if e.Seq > snap.openSeq && e.Seq > maxFileSeq {
			out = append(out, e)
		}
	}
	return out
}
