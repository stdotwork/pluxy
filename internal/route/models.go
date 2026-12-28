package route

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type CatalogFunc func(ctx context.Context, a Account, credential *protocol.Credential) (*protocol.ModelList, *llm.Error)

var catalogRetry = time.Minute

var catalogRefresh = 30 * time.Minute

var catalogRefreshJitter = 3 * time.Minute

var catalogTimeout = 15 * time.Second

type catalogs struct {
	mu      sync.Mutex
	entries map[string]*catalogEntry
}

type catalogEntry struct {
	account   *Account
	list      *protocol.ModelList
	read      bool
	failedAt  time.Time
	readAt    time.Time
	refreshAt time.Time
	reading   chan struct{}
	lastKept  bool
	lastError string
}

func (e *catalogEntry) firstRead() chan struct{} {
	if e.read {
		return nil
	}
	return e.reading
}

func (e *catalogEntry) retryDue(now time.Time, after time.Duration) bool {
	return e.read && e.list == nil && e.reading == nil && now.Sub(e.failedAt) >= after
}

func (e *catalogEntry) refreshDue(now time.Time) bool {
	return e.list != nil && e.reading == nil && !now.Before(e.refreshAt)
}

type RefreshResult struct {
	Account string `json:"account"`
	Models  int    `json:"models"`
	Kept    bool   `json:"kept,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (r *Router) UseCatalog(f CatalogFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.catalog = f
	r.lists.clear()
}

type CatalogueFunc func(extension string, settings json.RawMessage, id string) (protocol.Model, bool)

func (r *Router) UseCatalogue(f CatalogueFunc) {
	r.mu.Lock()
	r.catalogue = f
	r.mu.Unlock()
}

func (c *catalogs) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = nil
}

func (c *catalogs) retain(list, changed []*Account, clearAll bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if clearAll {
		c.entries = nil
		return
	}
	for id := range c.entries {
		keep := slices.ContainsFunc(list, func(a *Account) bool { return a.ID == id }) &&
			!slices.ContainsFunc(changed, func(a *Account) bool { return a.ID == id })
		if !keep {
			delete(c.entries, id)
		}
	}
}

func (r *Router) CarryLists(prev *Router, same func(old, cur *Account) bool) {
	if prev == nil {
		return
	}
	prevAccounts, _ := prev.knownSnapshot()
	accounts, _ := r.knownSnapshot()
	r.lists.mu.Lock()
	defer r.lists.mu.Unlock()
	prev.lists.mu.Lock()
	defer prev.lists.mu.Unlock()
	for _, a := range accounts {
		i := slices.IndexFunc(prevAccounts, func(o *Account) bool { return o.ID == a.ID })
		if i < 0 || (same != nil && !same(prevAccounts[i], a)) {
			continue
		}
		pe := prev.lists.entries[a.ID]
		if pe == nil || pe.list == nil {
			continue
		}
		if r.lists.entries == nil {
			r.lists.entries = map[string]*catalogEntry{}
		}
		if _, exists := r.lists.entries[a.ID]; exists {
			continue
		}
		r.lists.entries[a.ID] = &catalogEntry{
			account:   a,
			list:      pe.list,
			read:      true,
			readAt:    pe.readAt,
			refreshAt: pe.refreshAt,
		}
	}
}

func (r *Router) nextRefresh(now time.Time) time.Time {
	var j time.Duration
	if r.rand != nil && catalogRefreshJitter > 0 {
		j = time.Duration(r.rand() * float64(catalogRefreshJitter))
	}
	return now.Add(catalogRefresh + j)
}

type listUse struct {
	configured bool
	waitFirst  bool
	wake       bool
}

var (
	useRoute  = listUse{}
	useView   = listUse{waitFirst: true}
	useModels = listUse{configured: true, waitFirst: true}
	useNoWait = listUse{configured: true}
	useWake   = listUse{waitFirst: true, wake: true}
)

type listRead struct {
	list    *protocol.ModelList
	unread  bool
	reading chan struct{}
}

func (l listRead) ids() []string {
	switch {
	case l.unread:
		return []string{}
	case l.list == nil || len(l.list.Models) == 0:
		return nil
	}
	return modelIDs(l.list)
}

func (r *Router) accountLists(ctx context.Context, accounts []*Account, creds Credentials, catalog CatalogFunc, use listUse) []listRead {
	out := r.peekLists(accounts, creds, catalog, use)
	if !awaitReads(ctx, out) {
		return out
	}
	return r.peekLists(accounts, creds, catalog, use)
}

func awaitReads(ctx context.Context, lists []listRead) bool {
	waited := false
	for _, l := range lists {
		if l.reading == nil {
			continue
		}
		waited = true
		select {
		case <-l.reading:
		case <-ctx.Done():
			return true
		}
	}
	return waited
}

func (r *Router) peekLists(accounts []*Account, creds Credentials, catalog CatalogFunc, use listUse) []listRead {
	out := make([]listRead, len(accounts))
	if catalog == nil {
		return out
	}
	now := r.now()
	c := &r.lists
	r.mu.RLock()
	defer r.mu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, a := range accounts {
		if len(a.Models) > 0 && !use.configured {
			continue
		}
		e := c.entries[a.ID]
		current := slices.Contains(r.known, a)
		if !current && e != nil && e.account != a && (r.same == nil || !r.same(e.account, a)) {
			e = nil
		}
		var woke chan struct{}
		if a.Held == "" && current {
			if e == nil {
				e = &catalogEntry{account: a}
				if c.entries == nil {
					c.entries = map[string]*catalogEntry{}
				}
				c.entries[a.ID] = e
			}
			switch {
			case e.reading != nil:
			case !e.read || e.retryDue(now, catalogRetry):
				r.startReadLocked(context.Background(), nil, e, *a, creds, catalog)
			case !e.refreshDue(now):
			default:
				if held, release, ok := r.holdLocked(context.Background(), a); ok {
					r.startReadLocked(held, release, e, *a, creds, catalog)
				} else if use.wake {
					woke = r.startReadLocked(context.Background(), nil, e, *a, creds, catalog)
				}
			}
		}
		if e == nil {
			out[i].unread = a.Held == ""
			continue
		}
		out[i].list, out[i].unread = e.list, !e.read
		switch {
		case use.waitFirst && e.firstRead() != nil:
			out[i].reading = e.reading
		case woke != nil:
			out[i].reading = woke
		}
	}
	return out
}

func (r *Router) startReadLocked(ctx context.Context, release func(), e *catalogEntry, acct Account, creds Credentials, catalog CatalogFunc) chan struct{} {
	ch := make(chan struct{})
	e.reading = ch
	timeout := catalogTimeout
	go func() {
		rctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		list, errMsg := r.readList(rctx, &acct, creds, catalog)
		if release != nil {
			release()
		}
		doneAt := r.now()
		r.lists.mu.Lock()
		r.applyReadLocked(e, list, errMsg, doneAt)
		e.read, e.reading = true, nil
		close(ch)
		r.lists.mu.Unlock()
	}()
	return ch
}

func (r *Router) applyReadLocked(e *catalogEntry, list *protocol.ModelList, errMsg string, doneAt time.Time) {
	if e.list == nil {
		if list != nil {
			e.list, e.readAt = list, doneAt
			e.refreshAt = r.nextRefresh(doneAt)
			e.lastError = ""
			r.state.notify()
		} else {
			e.failedAt = doneAt
			e.lastError = errMsg
		}
		e.lastKept = false
		return
	}
	fellBack := e.list.From == protocol.ModelListFromAccount && list != nil &&
		list.From != protocol.ModelListFromAccount && len(list.Models) > 0
	if list != nil && !fellBack && (len(list.Models) > 0 || e.list.From == protocol.ModelListFromExtension) {
		e.list, e.readAt = list, doneAt
		r.state.notify()
		e.refreshAt = r.nextRefresh(doneAt)
		e.lastError = ""
		e.lastKept = false
		return
	}
	e.refreshAt = r.nextRefresh(doneAt)
	e.lastKept = true
	if errMsg == "" && fellBack {
		errMsg = "the model list read fell back to the built-in list, so the last live list was kept"
	}
	if errMsg == "" && list != nil {
		errMsg = "extension returned an empty model list"
	}
	e.lastError = errMsg
}

func (r *Router) RefreshModels(ctx context.Context, accountID string) []RefreshResult {
	r.mu.RLock()
	catalog := r.catalog
	creds := r.creds
	var targets []*Account
	if accountID == "" {
		targets = slices.Clone(r.accounts)
	} else if i := slices.IndexFunc(r.known, func(a *Account) bool { return a.ID == accountID && a.Held == "" }); i >= 0 {
		targets = []*Account{r.known[i]}
	}
	r.mu.RUnlock()
	if len(targets) == 0 {
		return nil
	}
	if catalog == nil {
		out := make([]RefreshResult, len(targets))
		for i, a := range targets {
			out[i] = RefreshResult{Account: a.ID}
		}
		return out
	}
	out := make([]RefreshResult, len(targets))
	var wg sync.WaitGroup
	for i, a := range targets {
		wg.Go(func() {
			out[i] = r.refreshOne(ctx, a, creds, catalog)
		})
	}
	wg.Wait()
	return out
}

func (r *Router) RefreshDue(ctx context.Context) {
	now := r.now()
	r.mu.RLock()
	catalog := r.catalog
	creds := r.creds
	if catalog == nil {
		r.mu.RUnlock()
		return
	}
	c := &r.lists
	c.mu.Lock()
	var reading []chan struct{}
	for _, a := range r.accounts {
		e := c.entries[a.ID]
		if e == nil && len(a.Models) > 0 {
			continue
		}
		if e != nil && (e.reading != nil || e.read && !e.retryDue(now, catalogRefresh) && !e.refreshDue(now)) {
			continue
		}
		held, release, ok := r.holdLocked(context.Background(), a)
		if !ok {
			continue
		}
		if e == nil {
			e = &catalogEntry{account: a}
			if c.entries == nil {
				c.entries = map[string]*catalogEntry{}
			}
			c.entries[a.ID] = e
		}
		reading = append(reading, r.startReadLocked(held, release, e, *a, creds, catalog))
	}
	c.mu.Unlock()
	r.mu.RUnlock()
	for _, ch := range reading {
		select {
		case <-ch:
		case <-ctx.Done():
			return
		}
	}
}

func (r *Router) refreshOne(ctx context.Context, a *Account, creds Credentials, catalog CatalogFunc) RefreshResult {
	c := &r.lists
	r.mu.RLock()
	current := slices.Contains(r.known, a)
	c.mu.Lock()
	if !current {
		c.mu.Unlock()
		r.mu.RUnlock()
		return RefreshResult{Account: a.ID}
	}
	e := c.entries[a.ID]
	if e == nil {
		e = &catalogEntry{account: a}
		if c.entries == nil {
			c.entries = map[string]*catalogEntry{}
		}
		c.entries[a.ID] = e
	}
	waitCh := e.reading
	if waitCh == nil {
		waitCh = r.startReadLocked(context.Background(), nil, e, *a, creds, catalog)
	}
	c.mu.Unlock()
	r.mu.RUnlock()

	select {
	case <-waitCh:
	case <-ctx.Done():
		c.mu.Lock()
		n := 0
		kept := false
		if e.list != nil {
			n = len(e.list.Models)
			kept = true
		}
		c.mu.Unlock()
		return RefreshResult{Account: a.ID, Models: n, Kept: kept, Error: ctx.Err().Error()}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	if e.list != nil {
		n = len(e.list.Models)
	}
	return RefreshResult{Account: a.ID, Models: n, Kept: e.lastKept, Error: e.lastError}
}

func (r *Router) AccountList(ctx context.Context, accountID string) *protocol.ModelList {
	r.mu.RLock()
	catalog := r.catalog
	creds := r.creds
	var acct *Account
	for _, a := range r.accounts {
		if a.ID == accountID {
			acct = a
			break
		}
	}
	r.mu.RUnlock()
	if acct == nil || catalog == nil {
		return nil
	}
	return r.accountLists(ctx, []*Account{acct}, creds, catalog, useModels)[0].list
}

func (r *Router) readList(ctx context.Context, a *Account, creds Credentials, catalog CatalogFunc) (*protocol.ModelList, string) {
	if r.state.IsBanned(a.ID) {
		return nil, "the account is banned"
	}
	credential := a.Credential
	if a.Managed {
		if creds == nil {
			return nil, "no credential store"
		}
		c, _, e := creds.Credential(ctx, a.Extension, a.ID)
		if e != nil {
			log.Printf("listing the models of account %s: %s", LogName(a.ID, a.Name), e.Message)
			return nil, e.Message
		}
		credential = c
	}
	list, e := catalog(ctx, *a, credential)
	if e != nil {
		if e.Code != llm.CodeCancelled {
			log.Printf("listing the models of account %s: %s", LogName(a.ID, a.Name), e.Message)
		}
		return nil, e.Message
	}
	return list, ""
}

func (r *Router) served(ctx context.Context, accounts []*Account, creds Credentials, catalog CatalogFunc) map[string][]string {
	if catalog == nil {
		return nil
	}
	return servedBy(accounts, r.accountLists(ctx, accounts, creds, catalog, useView))
}

func (r *Router) servedNow(accounts []*Account, creds Credentials, catalog CatalogFunc) map[string][]string {
	if catalog == nil {
		return nil
	}
	return servedBy(accounts, r.peekLists(accounts, creds, catalog, useRoute))
}

func (r *Router) servedAfter(ctx context.Context, use listUse, accounts []*Account, creds Credentials, catalog CatalogFunc) map[string][]string {
	if catalog == nil {
		return nil
	}
	return servedBy(accounts, r.accountLists(ctx, accounts, creds, catalog, use))
}

func unread(served map[string][]string) bool {
	for _, ids := range served {
		if ids != nil && len(ids) == 0 {
			return true
		}
	}
	return false
}

func servedBy(accounts []*Account, lists []listRead) map[string][]string {
	out := map[string][]string{}
	for i, a := range accounts {
		if len(a.Models) > 0 {
			continue
		}
		if ids := a.listedIDs(lists[i]); ids != nil {
			out[a.ID] = ids
		}
	}
	return out
}

func modelIDs(list *protocol.ModelList) []string {
	ids := make([]string, 0, len(list.Models))
	seen := map[string]bool{}
	for _, m := range list.Models {
		if !seen[m.ID] {
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
	}
	return ids
}

func (r *Router) Models(ctx context.Context) []protocol.Model {
	served := r.ServedModels(ctx)
	out := make([]protocol.Model, len(served))
	for i, m := range served {
		out[i] = m.Model
	}
	return out
}

type ServedModel struct {
	protocol.Model
	MaxOutputTokens int      `json:"max_output_tokens,omitempty"`
	From            string   `json:"from,omitempty"`
	Upstream        string   `json:"upstream"`
	Extension       string   `json:"extension"`
	Accounts        []string `json:"accounts"`
	Virtual         bool     `json:"virtual,omitempty"`
	Chat            bool     `json:"chat"`
	NativeFormat    string   `json:"-"`
	ListUnread      bool     `json:"-"`
}

func (r *Router) ServedModels(ctx context.Context) []ServedModel {
	return r.ServedModelsTo(ctx, Everyone)
}

func (r *Router) ServedModelsTo(ctx context.Context, caller Caller) []ServedModel {
	return r.servedModels(ctx, caller, useModels, false)
}

func (r *Router) AccountsWithoutList(ctx context.Context) []string {
	accounts, creds := r.knownSnapshot()
	accounts = r.routed(accounts)
	var out []string
	for i, read := range r.accountLists(ctx, accounts, storedCredentials{creds}, r.catalogFunc(), useModels) {
		if a := accounts[i]; read.list == nil && a.Held == "" && len(a.Models) == 0 {
			out = append(out, a.ID)
		}
	}
	return out
}

func (r *Router) ServedModelsWithoutRenewal(ctx context.Context, caller Caller) []ServedModel {
	return r.servedModels(ctx, caller, useModels, true)
}

func (r *Router) servedModels(ctx context.Context, caller Caller, use listUse, stored bool) []ServedModel {
	accounts, creds := r.knownTo(caller)
	if stored {
		creds = storedCredentials{creds}
	}
	accounts = r.routed(accounts)
	catalog := r.catalogFunc()
	catalogue := r.catalogueFunc()
	read := r.accountLists(ctx, accounts, creds, catalog, use)
	l := modelLists{lists: make([]*protocol.ModelList, len(accounts)), names: make([][]Name, len(accounts))}
	if catalog != nil {
		l.served = servedBy(accounts, read)
	}
	var order []string
	seen := map[string]bool{}
	for i, a := range accounts {
		l.lists[i] = read[i].list
		l.names[i] = a.names(l.served[a.ID], r.cfg.ForceModelPrefix)
		if a.Held != "" {
			continue
		}
		for _, n := range l.names[i] {
			if !seen[modelKey(n.Public)] {
				seen[modelKey(n.Public)] = true
				order = append(order, n.Public)
			}
		}
	}
	out := []ServedModel{}
	for _, name := range order {
		if _, ok := findChain(r.cfg.Chains, name); ok {
			continue
		}
		steps := []Step{{Model: name}}
		serving, _ := split(r.targets(steps, accounts, l.served))
		if e, ok := r.servedEntry(name, steps, serving, accounts, l, catalogue, false); ok {
			out = append(out, e)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.cfg.Chains)) {
		steps := r.cfg.Chains[name]
		serving, _ := split(r.targets(steps, accounts, l.served))
		if e, ok := r.servedEntry(name, steps, serving, accounts, l, catalogue, true); ok {
			out = append(out, e)
		}
	}
	out = append(out, r.virtualServed(accounts, l.served)...)
	slices.SortFunc(out, func(a, b ServedModel) int { return strings.Compare(a.ID, b.ID) })
	for i := range out {
		out[i].Chat = out[i].AnswersChat()
	}
	return out
}

func MergeModel(acct, cat, ext *protocol.Model) (m protocol.Model, maxOutputTokens int, from string) {
	for _, src := range []*protocol.Model{acct, ext, cat} {
		if src == nil {
			continue
		}
		if m.ID == "" {
			m.ID = src.ID
		}
		if m.Name == "" {
			m.Name = src.Name
		}
		if m.DisplayName == "" {
			m.DisplayName = src.DisplayName
		}
		if m.Description == "" {
			m.Description = src.Description
		}
		if m.Version == "" {
			m.Version = src.Version
		}
		if m.Created == 0 {
			m.Created = src.Created
		}
		if m.OwnedBy == "" {
			m.OwnedBy = src.OwnedBy
		}
		if m.InputTokenLimit == 0 {
			m.InputTokenLimit = src.InputTokenLimit
		}
		if m.OutputTokenLimit == 0 {
			m.OutputTokenLimit = src.OutputTokenLimit
		}
		if len(m.GenerationMethods) == 0 && len(src.GenerationMethods) > 0 {
			m.GenerationMethods = slices.Clone(src.GenerationMethods)
		}
		if len(m.InputModalities) == 0 && len(src.InputModalities) > 0 {
			m.InputModalities = slices.Clone(src.InputModalities)
		}
		if len(m.OutputModalities) == 0 && len(src.OutputModalities) > 0 {
			m.OutputModalities = slices.Clone(src.OutputModalities)
		}
		if m.Native == nil {
			m.Native = src.Native
		}
	}

	type source struct {
		m    *protocol.Model
		from string
	}
	sources := []source{
		{acct, protocol.ModelListFromAccount},
		{cat, protocol.ModelListFromCatalogue},
		{ext, protocol.ModelListFromExtension},
	}

	var ctxLimit, outLimit int
	var ctxFrom, outFrom, capFrom string

	for _, s := range sources {
		if s.m == nil {
			continue
		}
		if v := cmp.Or(s.m.ContextLength, s.m.InputTokenLimit); v > 0 {
			if ctxLimit == 0 || v < ctxLimit {
				ctxLimit = v
				ctxFrom = s.from
			}
		}
		if v := cmp.Or(s.m.MaxCompletionTokens, s.m.OutputTokenLimit); v > 0 {
			if outLimit == 0 || v < outLimit {
				outLimit = v
				outFrom = s.from
			}
		}
		if s.m.Capabilities != nil {
			if m.Capabilities == nil {
				cp := *s.m.Capabilities
				cp.ReasoningLevels = slices.Clone(cp.ReasoningLevels)
				m.Capabilities = &cp
				if capFrom == "" {
					capFrom = s.from
				}
			} else {
				if len(m.Capabilities.ReasoningLevels) == 0 && len(s.m.Capabilities.ReasoningLevels) > 0 {
					m.Capabilities.ReasoningLevels = slices.Clone(s.m.Capabilities.ReasoningLevels)
				}
				if m.Capabilities.DeprecatedAt == 0 && s.m.Capabilities.DeprecatedAt > 0 {
					m.Capabilities.DeprecatedAt = s.m.Capabilities.DeprecatedAt
				}
			}
		}
	}

	m.ContextLength = ctxLimit
	m.MaxCompletionTokens = outLimit
	if m.InputTokenLimit != 0 || m.OutputTokenLimit != 0 {
		m.InputTokenLimit = ctxLimit
		m.OutputTokenLimit = outLimit
	}
	maxOutputTokens = outLimit
	from = cmp.Or(ctxFrom, outFrom, capFrom)
	return m, maxOutputTokens, from
}

type modelLists struct {
	lists  []*protocol.ModelList
	names  [][]Name
	served map[string][]string
}

func (r *Router) servedEntry(name string, steps []Step, targets []target, accounts []*Account, l modelLists, catalogue CatalogueFunc, chain bool) (ServedModel, bool) {
	targets = slices.Clone(targets)
	slices.SortStableFunc(targets, func(a, b target) int {
		return cmp.Or(cmp.Compare(a.step, b.step), cmp.Compare(b.a.Priority, a.a.Priority))
	})
	var e ServedModel
	found := false
	for _, t := range targets {
		if !slices.Contains(e.Accounts, t.a.ID) {
			e.Accounts = append(e.Accounts, t.a.ID)
		}
		if found {
			continue
		}
		i := slices.Index(accounts, t.a)
		j := slices.IndexFunc(l.names[i], func(n Name) bool { return SameModel(n.Public, steps[t.step].Model) && n.Upstream == t.upstream })
		if j < 0 {
			continue
		}
		found = true
		e.Model, e.MaxOutputTokens, e.From = r.listedModel(catalogue, t.a, l.names[i][j], l.lists[i], name)
		e.Upstream, e.Extension, e.NativeFormat = t.model, t.a.Extension, nativeFormat(l.lists[i])
		e.ListUnread = l.lists[i] == nil
	}
	if !found && chain && len(targets) > 0 {
		t := targets[0]
		i := slices.Index(accounts, t.a)
		n := Name{Public: steps[t.step].Model, Upstream: t.upstream, Base: t.model}
		e.Model, e.MaxOutputTokens, e.From = r.listedModel(catalogue, t.a, n, l.lists[i], name)
		e.Upstream, e.Extension, e.NativeFormat = t.model, t.a.Extension, nativeFormat(l.lists[i])
		e.ListUnread = l.lists[i] == nil
		found = true
	}
	return e, found
}

func nativeFormat(list *protocol.ModelList) string {
	if list == nil {
		return ""
	}
	return list.NativeFormat
}

func (r *Router) listedModel(catalogue CatalogueFunc, a *Account, n Name, list *protocol.ModelList, name string) (protocol.Model, int, string) {
	var acct, ext, cat *protocol.Model
	upstream, _ := llm.SplitThinkingSuffix(n.Upstream)
	if len(a.Models) == 0 && list != nil {
		if i := slices.IndexFunc(list.Models, func(x protocol.Model) bool { return x.ID == upstream }); i >= 0 {
			m := list.Models[i]
			if list.From == protocol.ModelListFromAccount {
				acct = &m
			} else {
				ext = &m
			}
		}
	}
	if catalogue != nil {
		if cm, ok := catalogue(a.Extension, a.Settings, upstream); ok {
			cat = &cm
		}
	}
	m, maxOut, from := MergeModel(acct, cat, ext)
	if len(a.Models) > 0 {
		m.DisplayName, m.Created = n.listedDisplayName(), r.created.Unix()
		if list != nil {
			if i := slices.IndexFunc(list.Models, func(x protocol.Model) bool { return x.ID == upstream }); i >= 0 {
				m.Native = list.Models[i].Native
			}
		}
	} else if m.Name != "" {
		m.Name = renameResource(m.Name, upstream, name)
	}
	m.ID = name
	if n.DisplayName != "" {
		m.DisplayName = n.DisplayName
	}
	owner := a.Extension
	if list != nil && list.OwnedBy != "" {
		owner = list.OwnedBy
	}
	if m.OwnedBy == "" {
		m.OwnedBy = owner
	}
	return m, maxOut, from
}

func (r *Router) ModelNames(ctx context.Context, caller Caller, extension string) []Name {
	accounts, creds := r.knownTo(caller)
	accounts = r.routed(accounts)
	creds = storedCredentials{creds}
	served := r.served(ctx, accounts, creds, r.catalogFunc())
	names := map[string]Name{}
	var order []string
	for _, a := range accounts {
		if a.Extension != extension {
			continue
		}
		for _, n := range a.names(served[a.ID], r.cfg.ForceModelPrefix) {
			if n.DisplayName == "" && len(a.Models) > 0 {
				n.DisplayName = n.listedDisplayName()
			}
			if _, ok := names[modelKey(n.Public)]; !ok {
				names[modelKey(n.Public)] = n
				order = append(order, modelKey(n.Public))
			}
		}
	}
	var out []Name
	for _, key := range order {
		name := names[key].Public
		if _, chain := findChain(r.cfg.Chains, name); chain {
			continue
		}
		serving := r.stepTargets(Step{Model: name}, 0, accounts, served)
		if len(serving) == 0 || serving[0].a.Extension != extension {
			continue
		}
		out = append(out, names[key])
	}
	if len(r.cfg.Chains) > 0 {
		for _, name := range slices.Sorted(maps.Keys(r.cfg.Chains)) {
			steps := r.cfg.Chains[name]
			serving, _ := split(r.targets(steps, accounts, served))
			other := slices.ContainsFunc(serving, func(t target) bool { return t.a.Extension != extension })
			i := slices.IndexFunc(serving, func(t target) bool { return t.a.Extension == extension })
			if i < 0 {
				continue
			}
			t := serving[i]
			n := Name{Upstream: t.upstream, Base: t.model}
			if base, ok := names[modelKey(steps[t.step].Model)]; ok && base.Upstream == t.upstream {
				n = base
			}
			n.Public, n.OtherExtension = name, other
			out = append(out, n)
		}
	}
	for i := range out {
		out[i].Upstream, _ = llm.SplitThinkingSuffix(out[i].Upstream)
	}
	slices.SortFunc(out, func(a, b Name) int { return strings.Compare(a.Public, b.Public) })
	return out
}

func (r *Router) NativeEntries(ctx context.Context, extension, format string) map[string]json.RawMessage {
	accounts, creds := r.knownSnapshot()
	accounts = slices.DeleteFunc(r.routed(accounts), func(a *Account) bool { return a.Extension != extension })
	out := map[string]json.RawMessage{}
	for _, read := range r.accountLists(ctx, accounts, storedCredentials{creds}, r.catalogFunc(), useModels) {
		if read.list == nil {
			continue
		}
		for _, m := range read.list.Models {
			if _, ok := out[m.ID]; !ok && m.Native != nil && m.Native.Format == format {
				out[m.ID] = m.Native.Entry
			}
		}
	}
	return out
}

type storedCredentials struct{ Credentials }

func (s storedCredentials) Credential(_ context.Context, extension, id string) (*protocol.Credential, uint64, *llm.Error) {
	if c, ok := s.Credentials.(interface {
		StoredCredential(string, string) (*protocol.Credential, *llm.Error)
	}); ok {
		credential, e := c.StoredCredential(extension, id)
		return credential, 0, e
	}
	return nil, 0, &llm.Error{Code: llm.CodeUnavailable, Message: "stored credential is unavailable"}
}

func renameResource(name, old, cur string) string {
	switch {
	case old == cur:
		return name
	case SameModel(name, old):
		return cur
	case strings.HasSuffix(name, "/"+old):
		return strings.TrimSuffix(name, old) + cur
	}
	return name
}
