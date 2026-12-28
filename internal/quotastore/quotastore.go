package quotastore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	latestName  = "quota.json"
	historyName = "quota-history.jsonl"
	fileVersion = 1

	defaultKeep      = 30 * 24 * time.Hour
	defaultGap       = 5 * time.Minute
	defaultSaveEvery = 10 * time.Second
	defaultMaxBytes  = 64 << 20
	pruneEvery       = 24 * time.Hour
)

type Reading struct {
	Account  string          `json:"account"`
	Provider string          `json:"provider,omitempty"`
	At       time.Time       `json:"at"`
	Source   string          `json:"source"`
	Checked  time.Time       `json:"checked_at,omitzero"`
	Quota    *protocol.Quota `json:"quota"`
}

type Options struct {
	Dir       string
	Now       func() time.Time
	Keep      time.Duration
	Gap       time.Duration
	SaveEvery time.Duration
	MaxBytes  int64
}

type Store struct {
	dir      string
	now      func() time.Time
	keep     time.Duration
	gap      time.Duration
	every    time.Duration
	maxBytes int64

	closing sync.Once
	saving  sync.Mutex
	pruned  time.Time
	failing bool

	mu        sync.Mutex
	providers map[string]string
	recent    map[string]providerSeries
	latest    map[string]Reading
	changes   uint64
	saved     uint64
	written   map[string]point
	held      map[string]Reading
	queue     []queued
	seq       uint64
	forgotten map[string]uint64
	onDisk    map[string]bool
	pending   bool
	timer     *time.Timer
	closed    bool
}

type point struct {
	reading Reading
	made    time.Time
}

type queued struct {
	seq     uint64
	reading Reading
}

type latestDoc struct {
	V    int       `json:"v"`
	Data []Reading `json:"data"`
}

func Open(o Options) *Store {
	s := &Store{
		dir: o.Dir, now: o.Now, keep: o.Keep, gap: o.Gap, every: o.SaveEvery, maxBytes: o.MaxBytes,
		recent: map[string]providerSeries{}, latest: map[string]Reading{}, written: map[string]point{}, held: map[string]Reading{},
		forgotten: map[string]uint64{}, onDisk: map[string]bool{},
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.keep <= 0 {
		s.keep = defaultKeep
	}
	if s.gap <= 0 {
		s.gap = defaultGap
	}
	if s.every <= 0 {
		s.every = defaultSaveEvery
	}
	if s.maxBytes <= 0 {
		s.maxBytes = defaultMaxBytes
	}
	if err := s.loadLatest(); err != nil {
		log.Printf("quota readings: %s cannot be read, so core starts without it and writes it again: %v", s.path(latestName), err)
	}
	s.pruned = s.now()
	accounts, err := s.rewriteHistory(s.pruned, nil, nil, true)
	if err != nil {
		log.Printf("error: quota history: pruning %s: %v", s.path(historyName), err)
	}
	maps.Copy(s.onDisk, accounts)
	return s
}

func (s *Store) Latest() []Reading {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latestLocked()
}

func (s *Store) Note(r Reading) {
	if r.Account == "" || r.Quota == nil {
		return
	}
	r = clone(r)
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if old, ok := s.latest[r.Account]; !ok || !r.At.Before(old.At) {
		s.sample(r)
		s.latest[r.Account] = r
		s.changes++
		s.scheduleLocked()
	}
	last, ok := s.written[r.Account]
	if !ok {
		s.appendLocked(r, now)
		return
	}
	newest, holding := s.held[r.Account]
	if !holding {
		newest = last.reading
	}
	switch {
	case r.At.Before(newest.At):
	case boundary(last.reading.Quota, r.Quota) || now.Sub(last.made) >= s.gap:
		s.appendLocked(r, now)
	case valuesChanged(last.reading.Quota, r.Quota):
		s.held[r.Account] = r
		s.scheduleLocked()
	default:
		delete(s.held, r.Account)
	}
}

func (s *Store) History(account string, since, until time.Time, max int) ([]Reading, error) {
	s.mu.Lock()
	var pending []Reading
	for _, q := range s.queue {
		if q.reading.Account == account {
			pending = append(pending, q.reading)
		}
	}
	if h, ok := s.held[account]; ok {
		pending = append(pending, h)
	}
	_, forgotten := s.forgotten[account]
	provider, scoped := s.providers[account]
	s.mu.Unlock()

	type id struct {
		at     int64
		source string
	}
	seen := map[id]bool{}
	var out []Reading
	add := func(r Reading) {
		if scoped && r.Provider != "" && r.Provider != provider {
			return
		}
		if r.Account != account || r.At.Before(since) || !until.IsZero() && r.At.After(until) {
			return
		}
		if k := (id{r.At.UnixNano(), r.Source}); !seen[k] {
			seen[k] = true
			out = append(out, r)
		}
	}
	if !forgotten {
		if err := readHistory(s.path(historyName), account, add); err != nil {
			return nil, fmt.Errorf("quota history: %w", err)
		}
	}
	for _, r := range pending {
		add(clone(r))
	}
	slices.SortStableFunc(out, func(a, b Reading) int { return a.At.Compare(b.At) })
	if max > 0 && len(out) > max {
		out = out[len(out)-max:]
	}
	return out, nil
}

func (s *Store) Forget(account string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgetLocked(account)
}

func (s *Store) Retain(providers map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.providers = maps.Clone(providers)
	accounts := map[string]bool{}
	for a := range s.latest {
		accounts[a] = true
	}
	for a := range s.written {
		accounts[a] = true
	}
	for _, q := range s.queue {
		accounts[q.reading.Account] = true
	}
	maps.Copy(accounts, s.onDisk)
	for a := range accounts {
		provider, ok := providers[a]
		if !ok {
			s.forgetLocked(a)
			continue
		}
		maps.DeleteFunc(s.recent[a], func(p string, _ map[string]series) bool { return p != provider })
		if latest, ok := s.latest[a]; ok && latest.Provider != provider {
			delete(s.latest, a)
			s.changes++
			s.scheduleLocked()
		}
		if last, ok := s.written[a]; ok && last.reading.Provider != provider {
			if held, ok := s.held[a]; ok {
				s.appendLocked(held, s.now())
			}
			delete(s.written, a)
		}
	}
}

func (s *Store) Close() {
	s.closing.Do(func() {
		s.mu.Lock()
		s.closed = true
		if s.timer != nil {
			s.timer.Stop()
		}
		s.mu.Unlock()
		s.save(true)
	})
}

func (s *Store) forgetLocked(account string) {
	if s.closed {
		return
	}
	if _, ok := s.latest[account]; ok {
		delete(s.latest, account)
		s.changes++
	}
	delete(s.recent, account)
	delete(s.written, account)
	delete(s.held, account)
	s.queue = slices.DeleteFunc(s.queue, func(q queued) bool { return q.reading.Account == account })
	s.seq++
	s.forgotten[account] = s.seq
	s.scheduleLocked()
}

func (s *Store) appendLocked(r Reading, now time.Time) {
	delete(s.held, r.Account)
	s.written[r.Account] = point{reading: r, made: now}
	s.seq++
	s.queue = append(s.queue, queued{seq: s.seq, reading: r})
	s.scheduleLocked()
}

func (s *Store) latestLocked() []Reading {
	out := make([]Reading, 0, len(s.latest))
	for _, r := range s.latest {
		out = append(out, clone(r))
	}
	slices.SortFunc(out, func(a, b Reading) int { return strings.Compare(a.Account, b.Account) })
	return out
}

func (s *Store) scheduleLocked() {
	if s.pending || s.closed {
		return
	}
	s.pending = true
	s.timer = time.AfterFunc(s.every, s.flush)
}

func (s *Store) flush() {
	s.mu.Lock()
	s.pending = false
	s.mu.Unlock()
	s.save(false)
}

func (s *Store) save(final bool) {
	s.saving.Lock()
	defer s.saving.Unlock()
	now := s.now()

	s.mu.Lock()
	if s.closed && !final {
		s.mu.Unlock()
		return
	}
	for account, r := range s.held {
		if final || now.Sub(s.written[account].made) >= s.gap {
			s.appendLocked(r, now)
		}
	}
	changes := s.changes
	var latest []Reading
	writeLatest := changes != s.saved
	if writeLatest {
		latest = s.latestLocked()
	}
	points := slices.Clone(s.queue)
	forgotten := maps.Clone(s.forgotten)
	s.mu.Unlock()

	var errs []error
	if writeLatest {
		if err := s.writeLatest(latest); err != nil {
			errs = append(errs, err)
		} else {
			s.mu.Lock()
			s.saved = changes
			s.mu.Unlock()
		}
	}
	data, sizes := encodePoints(points)
	written := false
	if len(forgotten) > 0 || now.Sub(s.pruned) >= pruneEvery || s.historySize()+int64(len(data)) > s.maxBytes {
		accounts, err := s.rewriteHistory(now, forgotten, data, false)
		if err != nil {
			errs = append(errs, err)
		} else {
			written = true
			s.pruned = now
			s.mu.Lock()
			s.onDisk = accounts
			for account, seq := range forgotten {
				if s.forgotten[account] == seq {
					delete(s.forgotten, account)
				}
			}
			s.mu.Unlock()
		}
	} else if len(points) > 0 {
		if err := s.appendHistory(data); err != nil {
			errs = append(errs, err)
		} else {
			written = true
			s.mu.Lock()
			for _, q := range points {
				s.onDisk[q.reading.Account] = true
			}
			s.mu.Unlock()
		}
	}
	done := map[uint64]bool{}
	if written {
		for _, q := range points {
			done[q.seq] = true
		}
	} else if size := int64(len(data)); size > s.maxBytes {
		for i, q := range points {
			if size <= s.trimmedBytes() {
				break
			}
			done[q.seq] = true
			size -= sizes[i]
		}
	}
	if len(done) > 0 {
		s.mu.Lock()
		s.queue = slices.DeleteFunc(s.queue, func(q queued) bool { return done[q.seq] })
		s.mu.Unlock()
	}

	if err := errors.Join(errs...); err != nil {
		if !s.failing || final {
			log.Printf("error: quota readings: saving in %s: %v", s.dir, err)
		}
		s.failing = true
	} else {
		s.failing = false
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changes != s.saved || len(s.queue) > 0 || len(s.held) > 0 || len(s.forgotten) > 0 {
		s.scheduleLocked()
	}
}

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

func (s *Store) loadLatest() error {
	b, err := private.ReadFile(s.path(latestName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var doc latestDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	if doc.V != fileVersion {
		return fmt.Errorf("it is version %d of the file, and this core reads version %d", doc.V, fileVersion)
	}
	for _, r := range doc.Data {
		if r.Account != "" && r.Quota != nil {
			s.latest[r.Account] = clone(r)
		}
	}
	return nil
}

func (s *Store) writeLatest(latest []Reading) error {
	b, err := json.Marshal(latestDoc{V: fileVersion, Data: latest})
	if err != nil {
		return err
	}
	return private.WritePath(s.path(latestName), append(b, '\n'), private.WriteOptions{Mode: private.FileMode})
}

func encodePoints(points []queued) ([]byte, []int64) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	sizes := make([]int64, len(points))
	for i, q := range points {
		before := buf.Len()
		if err := enc.Encode(q.reading); err != nil {
			log.Printf("error: quota history: a reading of %s cannot be written: %v", q.reading.Account, err)
		}
		sizes[i] = int64(buf.Len() - before)
	}
	return buf.Bytes(), sizes
}

func (s *Store) trimmedBytes() int64 { return s.maxBytes - s.maxBytes/8 }

func (s *Store) historySize() int64 {
	st, err := os.Stat(s.path(historyName))
	if err != nil {
		return 0
	}
	return st.Size()
}

func (s *Store) appendHistory(data []byte) (err error) {
	root, err := private.Dir{Path: s.dir}.OpenRoot(true)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := private.Create(root, s.dir, historyName)
	if errors.Is(err, fs.ErrExist) {
		f, err = root.OpenFile(historyName, os.O_RDWR|os.O_APPEND, 0)
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if size := st.Size(); size > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], size-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

func (s *Store) rewriteHistory(now time.Time, forgotten map[string]uint64, added []byte, opening bool) (map[string]bool, error) {
	b, err := private.ReadFile(s.path(historyName))
	if errors.Is(err, fs.ErrNotExist) && len(added) == 0 {
		return map[string]bool{}, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	type line struct {
		raw     []byte
		account string
		at      time.Time
		dropped bool
	}
	cutoff := now.Add(-s.keep)
	var lines []line
	var size int64
	keep := func(data []byte, skip map[string]uint64) {
		for raw := range bytes.Lines(data) {
			r, ok := parse(raw)
			if _, gone := skip[r.Account]; !ok || gone || r.At.Before(cutoff) {
				continue
			}
			if raw[len(raw)-1] != '\n' {
				raw = append(slices.Clip(raw), '\n')
			}
			lines = append(lines, line{raw: raw, account: r.Account, at: r.At})
			size += int64(len(raw))
		}
	}
	keep(b, forgotten)
	keep(added, nil)
	if size > s.maxBytes {
		target := s.trimmedBytes()
		oldest := make([]int, len(lines))
		for i := range oldest {
			oldest[i] = i
		}
		slices.SortStableFunc(oldest, func(i, j int) int { return lines[i].at.Compare(lines[j].at) })
		for _, i := range oldest {
			if size <= target {
				break
			}
			lines[i].dropped = true
			size -= int64(len(lines[i].raw))
		}
	}
	out := make([]byte, 0, size)
	accounts := map[string]bool{}
	for _, l := range lines {
		if !l.dropped {
			if opening && now.Sub(l.at) <= 24*time.Hour {
				if r, ok := parse(l.raw); ok {
					s.sample(r)
				}
			}
			out = append(out, l.raw...)
			accounts[l.account] = true
		}
	}
	if !bytes.Equal(out, b) {
		if err := private.WritePath(s.path(historyName), out, private.WriteOptions{Mode: private.FileMode}); err != nil {
			return nil, err
		}
	}
	return accounts, nil
}

func readHistory(path, account string, add func(Reading)) error {
	f, err := private.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	mention := accountMention(account)
	in := bufio.NewReader(f)
	for {
		raw, err := in.ReadBytes('\n')
		if mention == nil || bytes.Contains(raw, mention) {
			if r, ok := parse(raw); ok {
				add(r)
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

func accountMention(account string) []byte {
	quoted, err := json.Marshal(account)
	if err != nil || len(account) == 0 || string(quoted) != `"`+account+`"` || strings.ContainsFunc(account, func(r rune) bool { return r >= utf8.RuneSelf }) {
		return nil
	}
	return quoted
}

func parse(raw []byte) (Reading, bool) {
	var r Reading
	if err := json.Unmarshal(raw, &r); err != nil || r.Account == "" || r.Quota == nil {
		return Reading{}, false
	}
	r.Quota.Raw, r.Quota.Resets = nil, nil
	return r, true
}

func clone(r Reading) Reading {
	r.At, r.Checked = r.At.Round(0), r.Checked.Round(0)
	q := *r.Quota
	q.Raw, q.Resets = nil, nil
	q.Limits = slices.Clone(q.Limits)
	for i := range q.Limits {
		l := &q.Limits[i]
		l.UsedPercent, l.Used = amount(l.UsedPercent), amount(l.Used)
		l.Limit, l.Remaining = amount(l.Limit), amount(l.Remaining)
		l.Models = slices.Clone(l.Models)
	}
	r.Quota = &q
	return r
}

func amount(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	c := *v
	return &c
}

func byID(q *protocol.Quota) []protocol.QuotaLimit {
	limits := slices.Clone(q.Limits)
	slices.SortStableFunc(limits, func(a, b protocol.QuotaLimit) int { return strings.Compare(a.ID, b.ID) })
	return limits
}

func boundary(a, b *protocol.Quota) bool {
	return a.Plan != b.Plan || a.PlanTier != b.PlanTier ||
		!slices.EqualFunc(byID(a), byID(b), func(x, y protocol.QuotaLimit) bool {
			return x.ID == y.ID && sameReset(x.ResetsAt, y.ResetsAt) && usedUp(x) == usedUp(y)
		})
}

const resetDrift = 120

func sameReset(a, b int64) bool {
	return a == b || a != 0 && b != 0 && max(a-b, b-a) <= resetDrift
}

func valuesChanged(a, b *protocol.Quota) bool {
	return !slices.EqualFunc(byID(a), byID(b), func(x, y protocol.QuotaLimit) bool {
		return same(x.UsedPercent, y.UsedPercent) && same(x.Used, y.Used) &&
			same(x.Limit, y.Limit) && same(x.Remaining, y.Remaining)
	})
}

func same(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func usedUp(l protocol.QuotaLimit) bool {
	return l.UsedPercent != nil && *l.UsedPercent >= 100 || l.Remaining != nil && *l.Remaining <= 0
}
