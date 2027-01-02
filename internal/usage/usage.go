package usage

import (
	"cmp"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
	"unique"

	"github.com/stdotwork/pluxy/internal/scrub"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	DefaultMaxEvents = 10000
	MaxMaxEvents     = 200000
	DefaultMaxAge    = 24 * time.Hour
	MaxMaxAge        = 30 * 24 * time.Hour
	DefaultQueueSize = 4096
	DefaultKeepDays  = 90
	MaxKeepDays      = 1000000
	maxSeriesBuckets = 1440
	MaxErrorRunes    = 300
)

func ErrorText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, scrub.Text(s))
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= MaxErrorRunes {
		return s
	}
	r := []rune(s)
	return string(r[:MaxErrorRunes-1]) + "…"
}

type Tokens struct {
	Input        *int64 `json:"input_tokens,omitempty"`
	Output       *int64 `json:"output_tokens,omitempty"`
	Reasoning    *int64 `json:"reasoning_tokens,omitempty"`
	Cached       *int64 `json:"cached_tokens,omitempty"`
	CacheWrite   *int64 `json:"cache_creation_tokens,omitempty"`
	CacheWrite1h *int64 `json:"cache_creation_1h_tokens,omitempty"`
	Total        *int64 `json:"total_tokens,omitempty"`
}

func TokensOf(u *llm.Usage) Tokens {
	if u == nil {
		return Tokens{}
	}
	t := Tokens{Input: u.InputTokens, Output: u.OutputTokens, Reasoning: u.ReasoningTokens,
		Cached: u.CachedInputTokens, CacheWrite: u.CacheWriteInputTokens, CacheWrite1h: u.CacheWrite1hInputTokens}
	if t.Input != nil || t.Output != nil {
		total := deref(t.Input) + deref(t.Output)
		t.Total = &total
	}
	return t
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

type Key struct {
	ID    string
	Label string
}

const (
	ReplyEmpty         = "empty"
	ReplyReasoningOnly = "reasoning_only"
)

type Event struct {
	SpendID       string `json:"-"`
	bill          billable
	ServiceTier   string        `json:"service_tier,omitempty"`
	CostReason    string        `json:"cost_reason,omitempty"`
	PaidExtra     bool          `json:"paid_extra,omitempty"`
	Seq           uint64        `json:"seq"`
	ID            string        `json:"id,omitempty"`
	Timestamp     time.Time     `json:"timestamp"`
	Endpoint      string        `json:"endpoint"`
	Stream        bool          `json:"stream"`
	Model         string        `json:"model"`
	UpstreamModel string        `json:"upstream_model,omitempty"`
	ServedModel   string        `json:"served_model,omitempty"`
	Provider      string        `json:"provider,omitempty"`
	Account       string        `json:"account,omitempty"`
	AccountName   string        `json:"account_name,omitempty"`
	ChainStep     int           `json:"chain_step,omitempty"`
	ChainModel    string        `json:"chain_model,omitempty"`
	ReplyNote     string        `json:"reply_note,omitempty"`
	Why           string        `json:"why,omitempty"`
	PinnedAccount string        `json:"pinned_account,omitempty"`
	Attempts      int           `json:"attempts,omitempty"`
	Tried         []llm.Tried   `json:"tried,omitempty"`
	LeftOut       []llm.LeftOut `json:"left_out,omitempty"`
	KeyID         string        `json:"key_id,omitempty"`
	Label         string        `json:"label,omitempty"`
	Package       string        `json:"package,omitempty"`
	Device        string        `json:"device,omitempty"`
	DeviceName    string        `json:"device_name,omitempty"`
	ClientIP      string        `json:"client_ip,omitempty"`
	Failed        bool          `json:"failed"`
	Status        int           `json:"status,omitempty"`
	ErrorCode     string        `json:"error_code,omitempty"`
	Error         string        `json:"error,omitempty"`
	RetryAt       *time.Time    `json:"retry_at,omitempty"`
	LatencyMS     int64         `json:"latency_ms"`
	TTFTMS        *int64        `json:"ttft_ms,omitempty"`
	AccountKind   string        `json:"account_kind,omitempty"`
	Tokens        Tokens        `json:"tokens"`
	CostUSD       *float64      `json:"cost_usd,omitempty"`
	CostMissing   string        `json:"cost_missing,omitempty"`
	CostSource    string        `json:"cost_source,omitempty"`
	CostEstimated bool          `json:"cost_estimated,omitempty"`
	Price         *AppliedPrice `json:"price,omitempty"`

	Reported       *float64 `json:"-"`
	PublicID       string   `json:"-"`
	LinkGeneration uint64   `json:"-"`
	HomeKey        *Key     `json:"-"`

	recorded time.Time
}

func (e *Event) homeKeyID() string {
	if e.HomeKey != nil && e.HomeKey.ID != e.KeyID {
		return e.HomeKey.ID
	}
	return ""
}

func TimedAttempt(t llm.Tried, start, begun time.Time) llm.Tried {
	if start.IsZero() || begun.IsZero() {
		return t
	}
	t.StartMS, t.TookMS = begun.Sub(start).Milliseconds(), max(1, time.Since(begun).Milliseconds())
	return t
}

type Filter struct {
	Trace        string
	Since, Until time.Time
	Model        string
	Provider     string
	Account      string
	KeyID        string
	Device       string
	ThisPluxy    bool
	Failed       *bool
	ErrorCodes   []string
	WeekHour     *WeekHour
	MinWait      time.Duration
}

func (e *Event) wait() time.Duration {
	if e.TTFTMS != nil {
		return time.Duration(*e.TTFTMS) * time.Millisecond
	}
	return time.Duration(e.LatencyMS) * time.Millisecond
}

type WeekHour struct {
	Weekday      time.Weekday
	Hour         int
	Zone         *time.Location
	UTCHourStart bool
}

func (w *WeekHour) holds(t time.Time) bool {
	if w == nil {
		return true
	}
	if w.UTCHourStart {
		t = t.Truncate(time.Hour)
	}
	t = t.In(w.Zone)
	return t.Weekday() == w.Weekday && t.Hour() == w.Hour
}

func (f Filter) match(e *Event) bool {
	return (f.Trace == "" || f.Trace == e.ID) &&
		(f.Since.IsZero() || !e.Timestamp.Before(f.Since)) && (f.Until.IsZero() || e.Timestamp.Before(f.Until)) &&
		(f.Model == "" || f.Model == e.Model) && (f.Provider == "" || f.Provider == e.Provider) &&
		(f.Account == "" || f.Account == e.Account) && (f.KeyID == "" || f.KeyID == e.KeyID) &&
		f.matchDevice(e.Device, e.DeviceName) && f.WeekHour.holds(e.Timestamp) &&
		(f.Failed == nil || *f.Failed == e.Failed) &&
		(f.MinWait == 0 || e.wait() >= f.MinWait) &&
		(len(f.ErrorCodes) == 0 || (e.ErrorCode != "" && slices.Contains(f.ErrorCodes, e.ErrorCode)))
}

func (f Filter) matchDevice(id, name string) bool {
	if f.ThisPluxy {
		return id == ""
	}
	return f.Device == "" || (id != "" && (f.Device == id || f.Device == name))
}

type Store struct {
	spendMu   sync.Mutex
	mu        sync.Mutex
	onAdd     func(Event)
	ring      []Event
	head, n   int
	seq       uint64
	evicted   uint64
	maxEvents int
	maxAge    time.Duration
	now       func() time.Time

	dir           string
	keepDays      atomic.Int64
	dropped       atomic.Uint64
	writeErrs     atomic.Uint64
	unwritten     atomic.Uint64
	writeCh       chan *Event
	flushCh       chan flushRequest
	importCh      chan importJob
	importMu      sync.Mutex
	pruneCh       chan struct{}
	done          chan struct{}
	closed        bool
	closeTimeout  time.Duration
	flushTimeout  time.Duration
	writeLine     func(day string, line []byte) error
	syncFile      func(*os.File) error
	saveSeq       func(data []byte) error
	onReadRaw     func(day string)
	rawReadMu     sync.Mutex
	openSeq       uint64
	daySeq        map[string]uint64
	queuedSeq     atomic.Uint64
	writtenSeq    atomic.Uint64
	wrote         atomic.Uint64
	incompleteDay map[string]bool

	todayMu sync.Mutex
	today   *todayRows

	deviceMu  sync.Mutex
	deviceLog deviceLog

	sumMu      sync.Mutex
	summaries  map[string]*daySummaryFile
	boundaries []*boundaryDay
	calendars  []*boundaryDay
}

func (s *Store) SetLimits(maxEvents int, maxAge time.Duration) {
	if maxEvents <= 0 {
		maxEvents = DefaultMaxEvents
	}
	maxEvents = min(maxEvents, MaxMaxEvents)
	if maxAge <= 0 {
		maxAge = DefaultMaxAge
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if maxEvents != s.maxEvents {
		kept := s.events()
		if len(kept) > maxEvents {
			cut := len(kept) - maxEvents
			for i := range cut {
				s.markIncomplete(kept[i])
			}
			s.evicted += uint64(cut)
			kept = kept[cut:]
		}
		s.ring = append(make([]Event, 0, min(maxEvents, max(len(kept), 64))), kept...)
		s.head, s.n = 0, len(kept)
	}
	s.maxEvents, s.maxAge = maxEvents, maxAge
	s.expire()
}

func (s *Store) events() []Event {
	out := make([]Event, 0, s.n)
	for i := range s.n {
		out = append(out, s.ring[(s.head+i)%len(s.ring)])
	}
	return out
}

func (s *Store) expire() {
	cutoff := s.now().Add(-s.maxAge)
	for s.n > 0 && s.ring[s.head].recorded.Before(cutoff) {
		s.markIncomplete(s.ring[s.head])
		s.ring[s.head] = Event{}
		s.head = (s.head + 1) % len(s.ring)
		s.n--
		s.evicted++
	}
}

func (s *Store) OnAdd(f func(Event)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onAdd = f
}

func (s *Store) Add(e Event) uint64 {
	seq, added, f, _ := s.add(e, false)
	if f != nil {
		f(added)
	}
	return seq
}

func (s *Store) Keep(e Event) (uint64, bool) {
	seq, added, f, ok := s.add(e, true)
	if ok && f != nil {
		f(added)
	}
	return seq, ok
}

func (s *Store) add(e Event, keep bool) (uint64, Event, func(Event), bool) {
	if e.CostUSD != nil && *e.CostUSD > 0 && !e.Subscription() {
		s.spendMu.Lock()
		defer s.spendMu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	if keep && s.writeCh != nil && (s.closed || s.unwritten.Load() > 0 || len(s.writeCh) == cap(s.writeCh)) {
		return 0, e, nil, false
	}
	s.seq++
	e.Seq = s.seq
	e.recorded = s.now()
	if s.n > 0 {
		if last := s.ring[(s.head+s.n-1)%len(s.ring)].recorded; e.recorded.Before(last) {
			e.recorded = last
		}
	}
	e.share()
	s.appendRing(e, true)
	if s.writeCh != nil && !s.closed {
		select {
		case s.writeCh <- &e:
			s.queuedSeq.Store(e.Seq)
			t := e.Timestamp
			if t.IsZero() {
				t = e.recorded
			}
			day := t.UTC().Format(dayLayout)
			s.daySeq[day] = e.Seq
		default:
			s.dropped.Add(1)
		}
	}
	return e.Seq, e, s.onAdd, true
}

func (e *Event) share() {
	for _, s := range []*string{&e.Endpoint, &e.Model, &e.ChainModel, &e.UpstreamModel, &e.ServedModel, &e.Provider, &e.Account, &e.AccountName,
		&e.Why, &e.PinnedAccount, &e.KeyID, &e.Label, &e.Package, &e.Device, &e.DeviceName, &e.ClientIP, &e.ErrorCode, &e.Error, &e.AccountKind,
		&e.CostMissing, &e.CostSource} {
		if *s != "" {
			*s = unique.Make(*s).Value()
		}
	}
}

func (s *Store) appendRing(e Event, countEviction bool) {
	switch {
	case s.n < len(s.ring):
		s.ring[(s.head+s.n)%len(s.ring)] = e
		s.n++
	case len(s.ring) < s.maxEvents:
		if s.head != 0 {
			s.ring = s.events()
			s.head = 0
		}
		s.ring = append(s.ring, e)
		s.n++
	default:
		s.markIncomplete(s.ring[s.head])
		s.ring[s.head] = e
		s.head = (s.head + 1) % len(s.ring)
		if countEviction {
			s.evicted++
		}
	}
}

func (s *Store) markIncomplete(e Event) {
	if s.dir == "" {
		return
	}
	t := e.Timestamp
	if t.IsZero() {
		t = e.recorded
	}
	if t.IsZero() {
		return
	}
	s.markIncompleteDay(t.UTC().Format(dayLayout))
}

func (s *Store) markIncompleteDay(day string) {
	if s.incompleteDay == nil {
		s.incompleteDay = map[string]bool{}
	}
	s.incompleteDay[day] = true
}

func (s *Store) incompleteToday(day string) bool {
	for d := range s.incompleteDay {
		if d < day {
			delete(s.incompleteDay, d)
		}
	}
	return s.incompleteDay[day]
}

type Page struct {
	Events []Event `json:"events"`
	Next   uint64  `json:"next"`
	More   bool    `json:"more"`
	Lost   bool    `json:"lost"`
}

func (s *Store) Events(f Filter, after uint64, limit int) Page {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	p := Page{Events: []Event{}, Next: after}
	if s.n > 0 {
		p.Lost = s.ring[s.head].Seq-1 > after
	} else {
		p.Lost = s.seq > after
	}
	for i := range s.n {
		e := &s.ring[(s.head+i)%len(s.ring)]
		if e.Seq <= after || !f.match(e) {
			continue
		}
		if len(p.Events) == limit {
			p.More = true
			break
		}
		p.Events = append(p.Events, *e)
		p.Next = e.Seq
	}
	return p
}

type Totals struct {
	Requests             int64       `json:"total_requests"`
	Success              int64       `json:"success_count"`
	Failure              int64       `json:"failure_count"`
	SuccessRate          float64     `json:"success_rate"`
	AverageLatencyMS     int64       `json:"average_latency_ms"`
	AverageTTFTMS        int64       `json:"average_ttft_ms"`
	TTFTRequests         int64       `json:"ttft_requests"`
	Tokens               TokenTotals `json:"tokens"`
	CostUSD              float64     `json:"cost_usd"`
	SubscriptionCostUSD  float64     `json:"subscription_cost_usd"`
	Unpriced             int64       `json:"unpriced_requests"`
	UnpricedSubscription int64       `json:"unpriced_subscription_requests"`

	latency, timed, ttft int64
}

type TokenTotals struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	Reasoning  int64 `json:"reasoning_tokens"`
	Cached     int64 `json:"cached_tokens"`
	CacheWrite int64 `json:"cache_creation_tokens"`
	Total      int64 `json:"total_tokens"`
}

func (t *Totals) add(e *Event) {
	t.Requests++
	if e.Failed {
		t.Failure++
	} else {
		t.Success++
	}
	if e.Account != "" {
		t.latency += e.LatencyMS
		t.timed++
	}
	if e.TTFTMS != nil {
		t.ttft += *e.TTFTMS
		t.TTFTRequests++
	}
	if e.CostUSD != nil {
		if e.Subscription() {
			t.SubscriptionCostUSD += *e.CostUSD
		} else {
			t.CostUSD += *e.CostUSD
		}
	}
	if e.CostMissing == MissingPrice {
		t.Unpriced++
		if e.Subscription() {
			t.UnpricedSubscription++
		}
	}
	k := e.Tokens
	t.Tokens.Input += deref(k.Input)
	t.Tokens.Output += deref(k.Output)
	t.Tokens.Reasoning += deref(k.Reasoning)
	t.Tokens.Cached += deref(k.Cached)
	t.Tokens.CacheWrite += deref(k.CacheWrite)
	t.Tokens.Total += deref(k.Total)
}

func (t *Totals) addRow(r *summaryRow) {
	t.Requests += r.Requests
	if r.Failed {
		t.Failure += r.Requests
	} else {
		t.Success += r.Requests
	}
	if r.Account != "" {
		t.latency += r.LatencyMS
		t.timed += r.Requests
	}
	t.ttft += r.TTFTMS
	t.TTFTRequests += r.TTFTCount
	t.CostUSD += r.CostUSD
	t.SubscriptionCostUSD += r.SubscriptionCostUSD
	t.Unpriced += r.Unpriced
	t.UnpricedSubscription += r.UnpricedSubscription
	t.Tokens.Input += r.Input
	t.Tokens.Output += r.Output
	t.Tokens.Reasoning += r.Reasoning
	t.Tokens.Cached += r.Cached
	t.Tokens.CacheWrite += r.CacheWrite
	t.Tokens.Total += r.Total
}

func (t *Totals) finish() {
	if t.Requests > 0 {
		t.SuccessRate = float64(t.Success) / float64(t.Requests)
	}
	if t.timed > 0 {
		t.AverageLatencyMS = t.latency / t.timed
	}
	if t.TTFTRequests > 0 {
		t.AverageTTFTMS = t.ttft / t.TTFTRequests
	}
	t.CostUSD, t.SubscriptionCostUSD = roundUSD(t.CostUSD), roundUSD(t.SubscriptionCostUSD)
}

type Group struct {
	Name     string `json:"name"`
	Label    string `json:"label,omitempty"`
	Provider string `json:"provider,omitempty"`
	Totals
}

type Bucket struct {
	Start                time.Time `json:"start"`
	Requests             int64     `json:"requests"`
	Failure              int64     `json:"failure_count"`
	Tokens               int64     `json:"total_tokens"`
	CostUSD              float64   `json:"cost_usd"`
	SubscriptionCostUSD  float64   `json:"subscription_cost_usd"`
	Unpriced             int64     `json:"unpriced_requests,omitempty"`
	UnpricedSubscription int64     `json:"unpriced_subscription_requests,omitempty"`
}

type Dimension string

const (
	ByModel    Dimension = "model"
	ByProvider Dimension = "provider"
	ByAccount  Dimension = "account"
	ByKey      Dimension = "key"
	ByDevice   Dimension = "device"
)

var dimensions = [5]Dimension{ByModel, ByProvider, ByAccount, ByKey, ByDevice}

type Detail struct {
	OmitGroups bool
	spending   bool
	Calendar   bool
	Split      Dimension
	Flows      bool
	Clock      bool
	Zone       *time.Location
}

const maxSplit = 24

type SplitSeries struct {
	Name     string   `json:"name"`
	Label    string   `json:"label,omitempty"`
	Provider string   `json:"provider,omitempty"`
	Series   []Bucket `json:"series"`
}

type Flow struct {
	Device   string `json:"device,omitempty"`
	Key      string `json:"key,omitempty"`
	Provider string `json:"provider,omitempty"`
	Requests int64  `json:"requests"`
	Failure  int64  `json:"failure_count"`
	Tokens   int64  `json:"total_tokens"`
}

const ClockBasis = "utc_hour"

type ClockHour struct {
	Weekday              int     `json:"weekday"`
	Hour                 int     `json:"hour"`
	Requests             int64   `json:"requests"`
	Failure              int64   `json:"failure_count"`
	Tokens               int64   `json:"total_tokens"`
	CostUSD              float64 `json:"cost_usd"`
	SubscriptionCostUSD  float64 `json:"subscription_cost_usd"`
	Unpriced             int64   `json:"unpriced_requests,omitempty"`
	UnpricedSubscription int64   `json:"unpriced_subscription_requests,omitempty"`
}

type Snapshot struct {
	Summary
	Through     uint64
	sharedSpend map[string]float64
}

func (s Snapshot) Spent(by, id string) float64 {
	groups := s.Accounts
	var usd float64
	if by == "key" {
		groups = s.Keys
		usd = s.sharedSpend[id]
	}
	for _, group := range groups {
		if group.Name == id {
			usd += group.CostUSD
			break
		}
	}
	return roundUSD(usd)
}

type Summary struct {
	Totals
	By            string        `json:"by,omitempty"`
	Breakdown     []Group       `json:"breakdown,omitzero"`
	Models        []Group       `json:"models"`
	Providers     []Group       `json:"providers"`
	Accounts      []Group       `json:"accounts"`
	Keys          []Group       `json:"keys"`
	Devices       []Group       `json:"devices"`
	BucketSeconds int64         `json:"bucket_seconds"`
	Series        []Bucket      `json:"series"`
	Split         []SplitSeries `json:"split,omitzero"`
	Flows         []Flow        `json:"flows,omitzero"`
	Clock         []ClockHour   `json:"clock,omitzero"`
	DayBasis      string        `json:"day_basis,omitempty"`
	ClockBasis    string        `json:"clock_basis,omitempty"`
	Oldest        *time.Time    `json:"oldest,omitempty"`
	Evicted       uint64        `json:"evicted"`
	Dropped       uint64        `json:"dropped"`
	WriteErrors   uint64        `json:"write_errors"`
}

func (s *Store) Summarize(f Filter, bucket time.Duration, buckets int) Summary {
	return s.SummarizeDetail(f, bucket, buckets, Detail{})
}

func (s *Store) SummarizeDetail(f Filter, bucket time.Duration, buckets int, detail Detail) Summary {
	return s.snapshot(f, bucket, buckets, detail).Summary
}

func (s *Store) SpendSnapshot(f Filter) Snapshot {
	s.spendMu.Lock()
	defer s.spendMu.Unlock()
	return s.snapshot(f, time.Hour, 0, Detail{spending: true})
}

func (s *Store) snapshot(f Filter, bucket time.Duration, buckets int, detail Detail) Snapshot {
	for mark := s.summarizedToday(); ; mark = (todayMark{}) {
		if sum, ok := s.summarize(f, bucket, buckets, detail, mark); ok {
			return sum
		}
	}
}

func (s *Store) summarize(f Filter, bucket time.Duration, buckets int, detail Detail, mark todayMark) (Snapshot, bool) {
	s.mu.Lock()
	s.expire()
	now := s.now()
	nowUTC := now.UTC()
	todayStart := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)
	todayDay := todayStart.Format(dayLayout)

	dir := s.dir
	through := s.seq
	evicted := s.evicted
	incompleteToday := s.incompleteToday(todayDay)
	if detail.Calendar && f.Until.IsZero() && nowUTC.In(detail.Zone).Day() != nowUTC.Add(maxFutureSkew).In(detail.Zone).Day() {
		f.Until = nowUTC.Add(time.Nanosecond)
	}
	readsToday := dir != "" && (f.Until.IsZero() || f.Until.After(todayStart))
	byHour := readsToday && f.wholeHours(todayStart, bucket)
	if !byHour {
		mark = todayMark{}
	}
	var todayEvents []Event
	var snap ringSnapshot
	if dir == "" {
		todayEvents = s.events()
	} else if readsToday {
		snap = s.snapshotRing(todayDay, todayStart, incompleteToday, mark)
	}
	s.mu.Unlock()

	var oldest *time.Time
	updateOldest := func(t time.Time) {
		if t.IsZero() {
			return
		}
		if oldest == nil || t.Before(*oldest) {
			cp := t
			oldest = &cp
		}
	}

	var window seriesWindow
	var midnights []time.Time
	var dayBasis string
	if detail.Calendar {
		window = calendarWindow(f, nowUTC, detail.Zone)
		midnights = window.starts[1:]
		dayBasis = "local"
	}
	boundaries := f.boundaries(midnights)
	var daySummaries []*daySummaryFile
	var today todayView
	if dir != "" {
		daySummaries = s.summaryDaysWithBoundaries(f, todayDay, incompleteToday, boundaries)
	}
	if byHour {
		if b := boundaries[todayDay]; b != nil {
			snap.midnights = b.clipped.midnights
		}
		s.todayMu.Lock()
		defer s.todayMu.Unlock()
		var ok bool
		if today, ok = s.viewTodayLocked(f, snap); !ok {
			return Snapshot{}, false
		}
		daySummaries = append(daySummaries, today.summary)
		todayEvents = today.unread
	} else if readsToday {
		todayEvents = s.collectTodayEvents(snap)
	}
	for _, ds := range daySummaries {
		if ds.Oldest != nil {
			updateOldest(*ds.Oldest)
		}
	}
	for i := range todayEvents {
		updateOldest(todayEvents[i].Timestamp)
	}

	if !detail.Calendar {
		window = resolveWindow(f, nowUTC, oldest, bucket, buckets, detail.Zone)
	}
	state := summaryState{Series: make([]Bucket, len(window.starts)), window: window,
		groups: [5]map[string]*Group{{}, {}, {}, {}, {}}, omitGroups: detail.OmitGroups, detail: newDetailState(detail)}
	for i, start := range window.starts {
		state.Series[i].Start = start.UTC()
	}

	for _, ds := range daySummaries {
		dayStart, err := time.Parse(dayLayout, ds.Day)
		if err != nil {
			continue
		}
		var edge *boundaryDay
		if detail.Calendar {
			edge = boundaries[ds.Day]
		}
		var hour reportHour
		for i := range ds.Rows {
			r := &ds.Rows[i]
			if i == 0 || r.Hour != ds.Rows[i-1].Hour {
				hour = state.reportHour(&f, dayStart, r.Hour, edge, ds.Day == todayDay)
			}
			if !hour.matches || !f.matchSummaryFields(r) {
				continue
			}
			if hour.approximate {
				dayBasis = "approximate"
			}
			state.Totals.addRow(r)
			names := [5]string{r.Model, r.Provider, r.Account, r.KeyID, r.Device}
			if !state.omitGroups {
				for g, name := range names {
					if name == "" {
						continue
					}
					state.groupFor(g, name, r.Provider, r.DeviceName).addRow(r)
				}
			}
			b := hour.bucket
			if r.afterMidnight {
				b = hour.afterMidnight
			}
			state.addDetail(names, r.HomeKeyID, b, hour.clock, r.bucket())
		}
	}

	if !state.omitGroups {
		for device, name := range today.deviceNames {
			state.groups[4][device].Label = name
		}
	}
	for i := range todayEvents {
		if e := &todayEvents[i]; f.match(e) {
			state.addEvent(e)
		}
	}

	sum := Summary{
		DayBasis:      dayBasis,
		BucketSeconds: int64(window.bucket / time.Second),
		Totals:        state.Totals,
		Series:        state.Series,
		Oldest:        oldest,
		Evicted:       evicted,
		Dropped:       s.dropped.Load(),
		WriteErrors:   s.writeErrs.Load() + s.unwritten.Load(),
	}

	sum.Totals.finish()
	for i := range sum.Series {
		sum.Series[i].CostUSD = roundUSD(sum.Series[i].CostUSD)
		sum.Series[i].SubscriptionCostUSD = roundUSD(sum.Series[i].SubscriptionCostUSD)
	}
	out := [5][]Group{}
	for g := range state.groups {
		out[g] = make([]Group, 0, len(state.groups[g]))
		for _, grp := range state.groups[g] {
			grp.finish()
			out[g] = append(out[g], *grp)
		}
		slices.SortFunc(out[g], func(a, b Group) int {
			return cmp.Or(cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.Name, b.Name))
		})
	}
	sum.Models, sum.Providers, sum.Accounts, sum.Keys, sum.Devices = out[0], out[1], out[2], out[3], out[4]
	sum.Split, sum.Flows, sum.Clock = state.detail.split(out, sum.Series), state.detail.flowList(), state.detail.clockList()
	if detail.Clock {
		sum.ClockBasis = ClockBasis
	}
	return Snapshot{Summary: sum, Through: through, sharedSpend: state.detail.sharedSpend}, true
}

type summaryState struct {
	Totals
	Series     []Bucket
	window     seriesWindow
	groups     [5]map[string]*Group
	lastGroup  [5]*Group
	omitGroups bool
	detail     detailState
}

type reportHour struct {
	matches, approximate  bool
	bucket, afterMidnight int
	clock                 *Bucket
}

func (state *summaryState) reportHour(f *Filter, day time.Time, hour int, edge *boundaryDay, today bool) reportHour {
	start := day.Add(time.Duration(hour) * time.Hour)
	end := start.Add(time.Hour)
	if !f.matchSummaryHour(start, end) {
		return reportHour{}
	}
	b := state.window.at(start)
	if b < 0 && end.After(state.window.starts[0]) {
		b = 0
	}
	h := reportHour{matches: true, bucket: b, afterMidnight: b, clock: state.detail.clockAt(start)}
	if edge != nil && edge.includes(hour) {
		if edge.info == nil && !today {
			h.approximate = true
		} else if cut := edge.clipped.midnight(hour); !cut.IsZero() {
			h.afterMidnight = state.window.at(cut)
		}
	}
	return h
}

func (state *summaryState) groupFor(g int, name, provider, device string) *Group {
	grp := state.lastGroup[g]
	if grp == nil || grp.Name != name {
		grp = state.groups[g][name]
		if grp == nil {
			grp = &Group{Name: name}
			if g == 2 {
				grp.Provider = provider
			}
			state.groups[g][name] = grp
		}
		state.lastGroup[g] = grp
	}
	if g == 4 && device != "" {
		grp.Label = device
	}
	return grp
}

func (state *summaryState) addEvent(e *Event) {
	state.Totals.add(e)
	names := [5]string{e.Model, e.Provider, e.Account, e.KeyID, e.Device}
	if !state.omitGroups {
		for g, name := range names {
			if name == "" {
				continue
			}
			state.groupFor(g, name, e.Provider, e.DeviceName).add(e)
		}
	}
	state.addDetail(names, e.homeKeyID(), state.window.at(e.Timestamp), state.detail.clockAt(e.Timestamp), e.bucket())
}

func (state *summaryState) addDetail(names [5]string, homeKeyID string, b int, clock *Bucket, part Bucket) {
	if state.detail.sharedSpend != nil && homeKeyID != "" {
		state.detail.sharedSpend[homeKeyID] += part.CostUSD
	}
	state.detail.addFlow(names, part)
	if clock != nil {
		clock.add(part)
	}
	if b >= 0 && b < len(state.Series) {
		state.Series[b].add(part)
		state.detail.addSplit(names, b, part)
	}
}

func (f Filter) matchSummaryRow(r *summaryRow, hourStart, hourEnd time.Time) bool {
	return f.matchSummaryHour(hourStart, hourEnd) && f.matchSummaryFields(r)
}

func (f *Filter) matchSummaryHour(hourStart, hourEnd time.Time) bool {
	return len(f.ErrorCodes) == 0 &&
		(f.Since.IsZero() || hourEnd.After(f.Since)) &&
		(f.Until.IsZero() || hourStart.Before(f.Until)) && f.WeekHour.holds(hourStart)
}

func (f *Filter) matchSummaryFields(r *summaryRow) bool {
	return (f.Model == "" || f.Model == r.Model) &&
		(f.Provider == "" || f.Provider == r.Provider) &&
		(f.Account == "" || f.Account == r.Account) &&
		(f.KeyID == "" || f.KeyID == r.KeyID) &&
		f.matchDevice(r.Device, r.DeviceName) &&
		(f.Failed == nil || *f.Failed == r.Failed)
}
