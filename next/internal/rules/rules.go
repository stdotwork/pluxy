package rules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/breaker"
	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/internal/uipiece"
	"github.com/stdotwork/pluxy/next/internal/upheader"
	"github.com/stdotwork/pluxy/next/llm"
)

const (
	PhaseRequest = "request"
	PhaseReply   = "reply"
	PhaseAttempt = "attempt"

	OnErrorPass   = "pass"
	OnErrorRefuse = "refuse"
)

const (
	MaxRules         = 64
	MinLiteral       = 3
	MaxInstructions  = 512
	MaxMatchLength   = 256
	MaxReplace       = 256
	MaxRefuseMessage = 300
	MaxHeaders       = 16
	DefaultBudgetMS  = 50
	MaxBudgetMS      = 2000
	piece            = 16 << 10
	MaxEditedBody    = 24 << 20
	filterSample     = 256 << 10
	filterLimit      = 20 * time.Millisecond
	filterFactor     = 16
	maxRuleID        = 64
	refusedStatus    = http.StatusBadRequest
	uncheckedStatus  = http.StatusServiceUnavailable
)

type Decl struct {
	ID            string            `json:"id"`
	Phase         string            `json:"phase"`
	Match         string            `json:"match,omitempty"`
	Replace       *string           `json:"replace,omitempty"`
	Refuse        string            `json:"refuse,omitempty"`
	SetHeaders    map[string]string `json:"set_headers,omitempty"`
	RemoveHeaders []string          `json:"remove_headers,omitempty"`
	OnError       string            `json:"on_error,omitempty"`
}

func (d *Decl) UnmarshalJSON(b []byte) error {
	type plain Decl
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p plain
	if err := dec.Decode(&p); err != nil {
		return fmt.Errorf("a rule: %w", err)
	}
	*d = Decl(p)
	return nil
}

type Rule struct {
	ID        string
	Phase     string
	Match     string
	OnError   string
	re        *regexp.Regexp
	anchored  *regexp.Regexp
	literal   []byte
	strayable bool
	wordStart bool
	maxLen    int
	replace   []byte
	jsonRepl  []byte
	refuse    string
	set       map[string]string
	remove    []string
	stats     counters
	owner     *Set
}

type counters struct {
	requests, matches, refused, overruns, timeNS atomic.Int64
}

type Set struct {
	Package string
	Title   string
	budget  time.Duration
	request []*Rule
	reply   []*Rule
	attempt []*Rule
	breaker breaker.Breaker
	now     func() time.Time
	finder  *finder
	Count   func(counter string, n int64)
}

var ruleID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func Check(decls []Decl, budgetMS *int) error {
	_, err := compile("", "", decls, budgetMS)
	return err
}

func Compile(pkg, title string, decls []Decl, budgetMS *int) (*Set, error) {
	return compile(pkg, title, decls, budgetMS)
}

func compile(pkg, title string, decls []Decl, budgetMS *int) (*Set, error) {
	if len(decls) > MaxRules {
		return nil, fmt.Errorf("contributes.rules lists more than %d rules", MaxRules)
	}
	budget := DefaultBudgetMS
	if budgetMS != nil {
		if *budgetMS < 1 || *budgetMS > MaxBudgetMS {
			return nil, fmt.Errorf("contributes.rules_budget_ms must be 1 to %d", MaxBudgetMS)
		}
		budget = *budgetMS
	}
	s := &Set{Package: pkg, Title: title, budget: time.Duration(budget) * time.Millisecond, now: time.Now}
	seen := map[string]bool{}
	for i, d := range decls {
		r, err := compileRule(d)
		if err != nil {
			name := fmt.Sprintf("contributes.rules[%d]", i)
			if d.ID != "" {
				name += fmt.Sprintf(" (%s)", d.ID)
			}
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if seen[r.ID] {
			return nil, fmt.Errorf("contributes.rules[%d]: the id %q is used twice", i, r.ID)
		}
		seen[r.ID] = true
		r.owner = s
		switch r.Phase {
		case PhaseRequest:
			s.request = append(s.request, r)
		case PhaseReply:
			s.reply = append(s.reply, r)
		case PhaseAttempt:
			s.attempt = append(s.attempt, r)
		}
	}
	if len(s.request) > 0 {
		s.finder = newFinder(s.request)
	}
	return s, nil
}

func compileRule(d Decl) (*Rule, error) {
	if len(d.ID) > maxRuleID || !ruleID.MatchString(d.ID) {
		return nil, fmt.Errorf("id must be 1 to %d characters from a-z, 0-9, _ and -, starting with a letter or digit", maxRuleID)
	}
	r := &Rule{ID: d.ID, Phase: d.Phase, Match: d.Match, OnError: d.OnError}
	switch d.Phase {
	case PhaseAttempt:
		return r, r.compileHeaders(d)
	case PhaseRequest, PhaseReply:
	default:
		return nil, fmt.Errorf("phase must be %s, %s or %s", PhaseRequest, PhaseReply, PhaseAttempt)
	}
	if len(d.SetHeaders) > 0 || len(d.RemoveHeaders) > 0 {
		return nil, fmt.Errorf("set_headers and remove_headers belong to %s rules", PhaseAttempt)
	}
	switch d.OnError {
	case OnErrorPass, OnErrorRefuse:
	default:
		return nil, fmt.Errorf("on_error must be %s or %s: what happens to the request when the rule cannot finish within the rules budget", OnErrorPass, OnErrorRefuse)
	}
	switch {
	case d.Replace != nil && d.Refuse != "":
		return nil, errors.New("give replace or refuse, not both")
	case d.Replace != nil:
		if len(*d.Replace) > MaxReplace || !utf8.ValidString(*d.Replace) {
			return nil, fmt.Errorf("replace must be valid UTF-8 of at most %d bytes", MaxReplace)
		}
		r.replace = []byte(*d.Replace)
		q, _ := json.Marshal(*d.Replace)
		r.jsonRepl = q[1 : len(q)-1]
	case d.Refuse != "":
		if d.Phase != PhaseRequest {
			return nil, fmt.Errorf("refuse belongs to %s rules; a %s rule replaces", PhaseRequest, d.Phase)
		}
		if utf8.RuneCountInString(d.Refuse) > MaxRefuseMessage || strings.ContainsFunc(d.Refuse, unicode.IsControl) {
			return nil, fmt.Errorf("refuse must be one line of at most %d characters: the message the client gets", MaxRefuseMessage)
		}
		r.refuse = d.Refuse
	default:
		return nil, errors.New("give replace (the text that takes a match's place) or refuse (the message a request with a match is refused with)")
	}
	return r, r.compilePattern(d.Match)
}

func (r *Rule) compilePattern(pattern string) error {
	if pattern == "" {
		return errors.New("match is empty")
	}
	tree, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return fmt.Errorf("match is not a valid pattern: %v", err)
	}
	if hasAnchor(tree) {
		return errors.New("match must not use ^, $, \\A or \\z: rules run on parts of the body, where those have no fixed meaning")
	}
	if first := leading(tree); first != nil && first.Op == syntax.OpWordBoundary {
		r.wordStart = true
		tree = dropLeading(tree)
	}
	tree = tree.Simplify()
	prog, err := syntax.Compile(tree)
	if err != nil {
		return fmt.Errorf("match cannot be compiled: %v", err)
	}
	if n := len(prog.Inst); n > MaxInstructions {
		return fmt.Errorf("match compiles to %d instructions, more than %d", n, MaxInstructions)
	}
	n, bounded := maxLength(tree)
	if !bounded {
		return fmt.Errorf("match can be any length: give every repeat an upper bound (such as {20,200} instead of {20,} or +) so a match is at most %d bytes", MaxMatchLength)
	}
	if n > MaxMatchLength {
		return fmt.Errorf("match can be up to %d bytes long, more than %d", n, MaxMatchLength)
	}
	re, err := regexp.Compile(tree.String())
	if err != nil {
		return fmt.Errorf("match cannot be compiled: %v", err)
	}
	anchored, err := regexp.Compile(`^(?:` + tree.String() + `)`)
	if err != nil {
		return fmt.Errorf("match cannot be compiled: %v", err)
	}
	lit, _ := re.LiteralPrefix()
	if len(lit) < MinLiteral {
		return fmt.Errorf("match must start with at least %d fixed characters (optionally after \\b), such as sk- in sk-[A-Za-z0-9]{20,200}; it starts with %q. A pattern without a fixed start is checked at every byte of every request", MinLiteral, lit)
	}
	r.re, r.anchored, r.literal, r.maxLen = re, anchored, []byte(lit), n
	r.strayable = !strings.ContainsFunc(lit, func(c rune) bool { return !strings.ContainsRune(outsideJSONStrings, c) })
	return nil
}

func (r *Rule) compileHeaders(d Decl) error {
	if d.Match != "" || d.Replace != nil || d.Refuse != "" {
		return fmt.Errorf("%s rules set and remove upstream headers; match, replace and refuse belong to %s and %s rules", PhaseAttempt, PhaseRequest, PhaseReply)
	}
	if d.OnError != "" {
		return fmt.Errorf("%s rules cannot fail, so they take no on_error", PhaseAttempt)
	}
	if len(d.SetHeaders)+len(d.RemoveHeaders) == 0 {
		return errors.New("an attempt rule needs set_headers or remove_headers")
	}
	if len(d.SetHeaders)+len(d.RemoveHeaders) > MaxHeaders {
		return fmt.Errorf("an attempt rule sets and removes at most %d headers", MaxHeaders)
	}
	if err := upheader.Check("set_headers", d.SetHeaders); err != nil {
		return err
	}
	r.set = map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(d.SetHeaders)) {
		v := d.SetHeaders[k]
		if strings.HasPrefix(v, "$") {
			return fmt.Errorf("set_headers: header %s: a rule sets a fixed value; copying a client header ($Name) is for an account's headers", k)
		}
		if upheader.Secret(k) {
			return fmt.Errorf("set_headers: header %s carries credentials, which a rule cannot set", k)
		}
		r.set[http.CanonicalHeaderKey(k)] = v
	}
	for _, k := range d.RemoveHeaders {
		if err := upheader.Check("remove_headers", map[string]string{k: "x"}); err != nil {
			return err
		}
		if upheader.Secret(k) {
			return fmt.Errorf("remove_headers: header %s carries credentials, which a rule cannot remove", k)
		}
		c := http.CanonicalHeaderKey(k)
		if _, both := r.set[c]; both || slices.Contains(r.remove, c) {
			return fmt.Errorf("remove_headers: header %s is named twice", k)
		}
		r.remove = append(r.remove, c)
	}
	return nil
}

func hasAnchor(t *syntax.Regexp) bool {
	switch t.Op {
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText:
		return true
	}
	return slices.ContainsFunc(t.Sub, hasAnchor)
}

func leading(t *syntax.Regexp) *syntax.Regexp {
	for {
		switch t.Op {
		case syntax.OpConcat:
			if len(t.Sub) == 0 {
				return nil
			}
			t = t.Sub[0]
		case syntax.OpCapture:
			t = t.Sub[0]
		default:
			return t
		}
	}
}

func dropLeading(t *syntax.Regexp) *syntax.Regexp {
	switch t.Op {
	case syntax.OpConcat:
		c := *t
		c.Sub = slices.Clone(t.Sub)
		if leading(c.Sub[0]) == c.Sub[0] {
			c.Sub = c.Sub[1:]
		} else {
			c.Sub[0] = dropLeading(c.Sub[0])
		}
		return &c
	case syntax.OpCapture:
		c := *t
		c.Sub = []*syntax.Regexp{dropLeading(t.Sub[0])}
		return &c
	}
	return &syntax.Regexp{Op: syntax.OpEmptyMatch}
}

func maxLength(t *syntax.Regexp) (int, bool) {
	switch t.Op {
	case syntax.OpNoMatch, syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText,
		syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return 0, true
	case syntax.OpLiteral:
		n := 0
		for _, c := range t.Rune {
			n += runeMax(c, t.Flags&syntax.FoldCase != 0)
		}
		return n, true
	case syntax.OpCharClass:
		n := 0
		for i := 0; i+1 < len(t.Rune); i += 2 {
			n = max(n, utf8.RuneLen(t.Rune[i+1]))
		}
		return n, true
	case syntax.OpAnyCharNotNL, syntax.OpAnyChar:
		return utf8.UTFMax, true
	case syntax.OpCapture:
		return maxLength(t.Sub[0])
	case syntax.OpStar, syntax.OpPlus:
		return 0, false
	case syntax.OpQuest:
		return maxLength(t.Sub[0])
	case syntax.OpRepeat:
		if t.Max < 0 {
			return 0, false
		}
		n, ok := maxLength(t.Sub[0])
		return n * t.Max, ok
	case syntax.OpConcat:
		total := 0
		for _, s := range t.Sub {
			n, ok := maxLength(s)
			if !ok {
				return 0, false
			}
			total += n
		}
		return total, true
	case syntax.OpAlternate:
		most := 0
		for _, s := range t.Sub {
			n, ok := maxLength(s)
			if !ok {
				return 0, false
			}
			most = max(most, n)
		}
		return most, true
	}
	return 0, false
}

func runeMax(c rune, fold bool) int {
	n := utf8.RuneLen(c)
	if !fold {
		return n
	}
	for f := unicode.SimpleFold(c); f != c; f = unicode.SimpleFold(f) {
		n = max(n, utf8.RuneLen(f))
	}
	return n
}

var reference = mustRule(`sk-[A-Za-z0-9_-]{20,200}`)

func mustRule(pattern string) *Rule {
	r := &Rule{}
	if err := r.compilePattern(pattern); err != nil {
		panic(err)
	}
	return r
}

func (r *Rule) nearMiss() []byte {
	return []byte(strings.Repeat(string(r.literal), filterSample/len(r.literal)+1))[:filterSample]
}

func (r *Rule) timeNearMiss(limit time.Duration) (time.Duration, bool) {
	t := time.Now()
	_, _, done, _ := r.scan(r.nearMiss(), false, t.Add(limit), time.Now, false)
	return time.Since(t), done
}

func (s *Set) Filter() error {
	rules := slices.Concat(s.request, s.reply)
	if len(rules) == 0 {
		return nil
	}
	ref := time.Duration(math.MaxInt64)
	for range 3 {
		d, _ := reference.timeNearMiss(time.Hour)
		ref = min(ref, d)
	}
	limit := max(filterLimit, filterFactor*ref)
	for _, r := range rules {
		ok := false
		for range 2 {
			if _, done := r.timeNearMiss(limit); done {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("contributes.rules (%s): the rule is too slow on text that nearly matches it (%s repeated): it took more than %d times as long as a typical key pattern. Make its repeats shorter, or start it with a longer fixed text", r.ID, r.literal, filterFactor)
		}
	}
	return nil
}

func (s *Set) Steps() contrib.Steps {
	var st contrib.Steps
	if len(s.request) > 0 {
		st.Body = []contrib.BodyStep{s}
	}
	if len(s.reply) > 0 {
		st.ReplyEdit = []contrib.ReplyEditStep{s}
	}
	if len(s.attempt) > 0 {
		st.Attempt = []contrib.AttemptStep{s}
	}
	return st
}

func (s *Set) name() string {
	if s.Title != "" {
		return s.Title
	}
	return s.Package
}

func (r *Rule) noteMatches(n int64) {
	r.stats.matches.Add(n)
	r.owner.count(uipiece.CounterRuleMatches, n)
}

func (r *Rule) noteRefusal() {
	r.stats.refused.Add(1)
	r.owner.count(uipiece.CounterRuleRefusals, 1)
}

func (s *Set) count(counter string, n int64) {
	if n > 0 && s != nil && s.Count != nil {
		s.Count(counter, n)
	}
}

func (s *Set) refusal(status int, code, msg string) *llm.Error {
	return &llm.Error{Code: code, Status: status, Message: msg, RefusedBy: s.Package}
}

func (s *Set) Body(ctx context.Context, b *contrib.Body) *llm.Error {
	start := s.now()
	if until, open := s.breaker.Open(start); open {
		return s.unchecked(s.request, until.Sub(start))
	}
	out, e, overran := s.runRequest(b.Bytes, start.Add(s.budget))
	if overran {
		s.breaker.Fail(s.now())
	} else {
		s.breaker.Succeed()
	}
	if e == nil {
		b.Bytes = out
	}
	return e
}

func (s *Set) runRequest(body []byte, deadline time.Time) ([]byte, *llm.Error, bool) {
	isJSON := looksJSON(body)
	t := time.Now()
	found, done := s.anyMatch(body, isJSON, deadline)
	share := int64(time.Since(t)) / int64(len(s.request))
	for _, r := range s.request {
		r.stats.timeNS.Add(share)
		r.stats.requests.Add(1)
	}
	if !done {
		for _, r := range s.request {
			r.stats.overruns.Add(1)
		}
		return body, s.overrun(s.request), true
	}
	if !found {
		return body, nil, false
	}
	for i, r := range s.request {
		t := time.Now()
		out, n, done, refused := r.scan(body, isJSON, deadline, s.now, r.refuse != "")
		r.stats.timeNS.Add(int64(time.Since(t)))
		r.noteMatches(int64(n))
		if refused {
			r.noteRefusal()
			return nil, s.refusal(refusedStatus, llm.CodeInvalidRequest, fmt.Sprintf("%s refused this request: %s", s.name(), r.refuse)), false
		}
		body = out
		if !done {
			for _, left := range s.request[i:] {
				left.stats.overruns.Add(1)
			}
			return body, s.overrun(s.request[i:]), true
		}
	}
	return body, nil, false
}

func (s *Set) overrun(left []*Rule) *llm.Error {
	for _, r := range left {
		if r.OnError == OnErrorRefuse {
			r.noteRefusal()
			return s.refusal(refusedStatus, llm.CodeInvalidRequest, fmt.Sprintf("%s could not check this request within its %v budget (rule %s), and its rules refuse what they cannot check", s.name(), s.budget, r.ID))
		}
	}
	return nil
}

func (s *Set) unchecked(rules []*Rule, wait time.Duration) *llm.Error {
	for _, r := range rules {
		r.stats.overruns.Add(1)
	}
	for _, r := range rules {
		if r.OnError == OnErrorRefuse {
			r.noteRefusal()
			e := s.refusal(uncheckedStatus, llm.CodeUnavailable, fmt.Sprintf("%s's rules are paused for %v after running past their budget on several requests (rule %s), and its rules refuse what they cannot check", s.name(), wait.Round(time.Second), r.ID))
			e.RetryAfterMS = wait.Milliseconds()
			return e
		}
	}
	return nil
}

func (s *Set) Attempt(_ context.Context, a *contrib.Attempt) *llm.Error {
	for _, r := range s.attempt {
		r.stats.requests.Add(1)
		if a.Headers == nil {
			a.Headers = map[string]string{}
		}
		for k, v := range r.set {
			dropName(a.Headers, k)
			a.Headers[k] = v
		}
		for _, k := range r.remove {
			dropName(a.Headers, k)
			a.Headers[k] = ""
		}
		r.noteMatches(1)
	}
	return nil
}

func dropName(h map[string]string, name string) {
	for k := range h {
		if strings.EqualFold(k, name) {
			delete(h, k)
		}
	}
}

type RuleStatus struct {
	Package  string  `json:"package"`
	Rule     string  `json:"rule"`
	Phase    string  `json:"phase"`
	OnError  string  `json:"on_error,omitempty"`
	Runs     int64   `json:"runs"`
	Matches  int64   `json:"matches"`
	Refused  int64   `json:"refused"`
	Overruns int64   `json:"overruns"`
	TimeMS   float64 `json:"time_ms"`
}

type SetStatus struct {
	Package     string       `json:"package"`
	BudgetMS    int64        `json:"budget_ms"`
	Breaker     string       `json:"breaker"`
	BreakerOpen int64        `json:"breaker_opened"`
	Rules       []RuleStatus `json:"rules"`
}

const (
	BreakerClosed = "closed"
	BreakerOpen   = "open"
)

func (s *Set) Status() SetStatus {
	st := SetStatus{Package: s.Package, BudgetMS: s.budget.Milliseconds(), Breaker: BreakerClosed, BreakerOpen: s.breaker.Opened(), Rules: []RuleStatus{}}
	if s.breaker.IsOpen(s.now()) {
		st.Breaker = BreakerOpen
	}
	for _, r := range slices.Concat(s.request, s.reply, s.attempt) {
		st.Rules = append(st.Rules, RuleStatus{Package: s.Package, Rule: r.ID, Phase: r.Phase, OnError: r.OnError,
			Runs: r.stats.requests.Load(), Matches: r.stats.matches.Load(), Refused: r.stats.refused.Load(),
			Overruns: r.stats.overruns.Load(), TimeMS: float64(r.stats.timeNS.Load()) / 1e6})
	}
	return st
}
