package core

import (
	"context"
	"errors"
	"fmt"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type LoginMethods struct {
	Extension string                 `json:"extension"`
	Methods   []protocol.LoginMethod `json:"methods"`
}

type AccountModel = management.AccountModel

type TestResult = management.TestResult

const (
	testPrompt    = "Hi"
	testMaxTokens = 16
	testReplyMax  = 200
)

func (c *Core) handleAccounts(m *server.Management) {
	if c.quotas != nil {
		m.QuotaPace = c.quotas.Pace
	}
	m.Handle("GET /login-methods", func(w http.ResponseWriter, r *http.Request) {
		s, release := c.acquire()
		defer release()
		out := []LoginMethods{}
		for _, id := range slices.Sorted(maps.Keys(s.exts)) {
			info := s.exts[id].Info()
			if slices.Contains(info.Operations, protocol.OpLogin) {
				out = append(out, LoginMethods{Extension: id, Methods: info.LoginMethods})
			}
		}
		respond.JSON(w, http.StatusOK, map[string]any{"extensions": out})
	})
	m.Handle("POST /accounts/{id}/cooldown/reset", func(w http.ResponseWriter, r *http.Request) {
		s, release := c.acquire()
		defer release()
		a, ok := c.account(s, r.PathValue("id"))
		if !ok {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no account %q", r.PathValue("id")))
			return
		}
		cleared := c.state.Reset(a, time.Now())
		v, _ := m.View(a.ID)
		respond.JSON(w, http.StatusOK, management.CooldownResetReply{Account: v, Cleared: cleared})
	})
	m.Handle("GET /accounts/{id}/models", func(w http.ResponseWriter, r *http.Request) {
		s, release := c.acquire()
		defer release()
		reply, err := c.accountModels(r.Context(), s, r.PathValue("id"))
		if err != nil {
			writeAccountError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, reply)
	})
	m.Handle("GET /accounts/{id}/quota", func(w http.ResponseWriter, r *http.Request) {
		s, release := c.acquire()
		defer release()
		maxAge, ok := quotaMaxAge(w, r)
		if !ok {
			return
		}
		id := r.PathValue("id")
		if v, ok := m.View(id); ok && v.Disabled {
			if v.Quota != nil && v.Quota.Quota != nil {
				respond.JSON(w, http.StatusOK, v.Quota)
				return
			}
			respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf("account %q is turned off and has no usage reading kept; turn it on (pluxy account enable %s) to read its usage", id, id))
			return
		}
		reply, err := c.accountQuota(r.Context(), s, id, maxAge)
		if err != nil {
			writeAccountError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, reply)
	})
	m.Handle("GET /accounts/{id}/quota/history", c.handleQuotaHistory)
	m.Handle("POST /accounts/{id}/resets/use", func(w http.ResponseWriter, r *http.Request) {
		var req management.UseResetRequest
		if !respond.ReadJSON(w, r, &req) {
			return
		}
		s, release := c.acquire()
		defer release()
		c.useReset(w, r, s, r.PathValue("id"), req)
	})
	m.Handle("POST /accounts/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		var req management.TestRequest
		if r.ContentLength != 0 && !respond.ReadJSON(w, r, &req) {
			return
		}
		s, release := c.acquire()
		defer release()
		res, err := c.testAccount(r.Context(), s, r.PathValue("id"), strings.TrimSpace(req.Model))
		if err != nil {
			writeAccountError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, management.TestReply{Result: res})
	})
}

var (
	errNoAccount     = errors.New("no account")
	errNoModel       = errors.New("no model to test with")
	errQuotaOnly     = errors.New("only shows its quota and takes no requests")
	errQuotaDisabled = errors.New("turn the account on before checking its quota")
	errTurnedOff     = errors.New("the account is turned off, so pluxy does not read its model list: turn it on first")
)

func writeAccountError(w http.ResponseWriter, err error) {
	var le *llm.Error
	switch {
	case errors.As(err, &le):
		code := http.StatusBadGateway
		switch le.Code {
		case llm.CodeExtensionUnavailable:
			code = http.StatusServiceUnavailable
		case llm.CodeUnsupported:
			code = http.StatusUnprocessableEntity
		}
		respond.JSON(w, code, map[string]any{"error": route.Brief(le)})
	case errors.Is(err, errNoAccount):
		respond.Error(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, errNoModel):
		respond.Error(w, http.StatusUnprocessableEntity, "invalid_request", err.Error())
	case errors.Is(err, errQuotaOnly):
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, errTurnedOff), errors.Is(err, errQuotaDisabled):
		respond.Error(w, http.StatusConflict, "conflict", err.Error())
	default:
		respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

func (c *Core) accountNames() map[string]string {
	names := map[string]string{}
	for _, r := range c.creds.Records() {
		names[r.ID] = r.Name()
	}
	if s := c.cur.Load(); s != nil {
		for _, a := range s.Config.Accounts() {
			names[a.ID] = a.ID
		}
	}
	return names
}

func (c *Core) logName(id string) string {
	if r, ok := c.loginRecord(id); ok {
		return route.LogName(id, r.Name())
	}
	return route.LogName(id, "")
}

func (c *Core) loginRecord(id string) (cred.Record, bool) {
	if c.reserved(id) {
		return cred.Record{}, false
	}
	return c.creds.Record(id)
}

func (c *Core) account(s *snapshot, id string) (route.Account, bool) {
	for _, a := range s.Config.Accounts() {
		if a.ID == id {
			return c.configDefaults(s, a), true
		}
	}
	for _, rec := range c.creds.Records() {
		if rec.ID == id {
			a := rec.Account
			a.ID, a.Extension, a.Managed, a.Kind, a.Credential = rec.ID, rec.Extension, true, rec.Credential.Kind, nil
			return c.extensionConfig(s, a.Extension).AccountDefaults(a), true
		}
	}
	return route.Account{}, false
}

func (c *Core) credential(ctx context.Context, a route.Account) (*protocol.Credential, uint64, error) {
	if !a.Managed {
		return a.Credential, 0, nil
	}
	cr, v, e := c.creds.Credential(ctx, a.Extension, a.ID)
	if e != nil {
		return nil, 0, e
	}
	return cr, v, nil
}

func (c *Core) accountModels(ctx context.Context, s *snapshot, id string) (management.AccountModelsReply, error) {
	a, ok := c.account(s, id)
	if !ok {
		return management.AccountModelsReply{}, fmt.Errorf("%w %q", errNoAccount, id)
	}
	var (
		list []protocol.Model
		from string
	)
	if len(a.Models) > 0 {
		for _, m := range a.Models {
			list = append(list, protocol.Model{ID: m.Name})
		}
	} else {
		cl, err := c.listModels(ctx, s, a)
		if err != nil {
			return management.AccountModelsReply{}, err
		}
		list = cl.Models
		from = cl.From
		for i := range list {
			if list[i].OwnedBy == "" {
				list[i].OwnedBy = cl.OwnedBy
			}
		}
	}
	ids := make([]string, 0, len(list))
	seen := map[string]bool{}
	for _, m := range list {
		if !seen[m.ID] {
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
	}
	byUpstream := map[string][]string{}
	for _, n := range a.Names(ids, s.Config.Routing.ForceModelPrefix) {
		byUpstream[n.Upstream] = append(byUpstream[n.Upstream], n.Public)
	}
	out := []AccountModel{}
	seen = map[string]bool{}
	for _, m := range list {
		if seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		names := byUpstream[m.ID]
		if names == nil {
			names = []string{}
		}
		m.Native = nil
		row := AccountModel{Model: m, Names: names, Excluded: len(names) == 0}
		price, found := usage.EnteredPrice(s.Config.Models.Prices, m.ID)
		if !found && s.Price != nil {
			price, found = s.Price(a.Extension, a.Settings, m.ID)
		}
		if found {
			row.Price = &usage.AppliedPrice{Model: price.Model, Source: price.Source, Rates: price.Rates}
			row.PriceTiers = price.Tiers
		} else {
			row.PriceMissing = "No rate for this model in the provider catalogue."
			decl := catalogueOf(s.exts, a.Extension)
			if decl == nil || decl.Any {
				row.PriceMissing = "No provider rate sheet. Set a price in Usage or use the cost reported in the reply."
			}
		}
		out = append(out, row)
	}
	return management.AccountModelsReply{Models: out, From: from}, nil
}

func (c *Core) listModels(ctx context.Context, s *snapshot, a route.Account) (*protocol.ModelList, error) {
	if s.Router != nil {
		if list := s.Router.AccountList(ctx, a.ID); list != nil {
			return list, nil
		}
	}
	if rec, ok := c.creds.Record(a.ID); ok && a.Managed && rec.Disabled {
		return nil, errTurnedOff
	}
	cr, _, err := c.credential(ctx, a)
	if err != nil {
		return nil, err
	}
	list, e := catalog(s.exts)(ctx, a, cr)
	if e != nil {
		return nil, e
	}
	return list, nil
}

func quotaMaxAge(w http.ResponseWriter, r *http.Request) (time.Duration, bool) {
	v := r.URL.Query().Get("max_age")
	if v == "" {
		return 0, true
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "max_age must be a duration such as 90s or 5m")
		return 0, false
	}
	return d, true
}

func (c *Core) accountQuota(ctx context.Context, s *snapshot, id string, maxAge time.Duration) (*management.QuotaReply, error) {
	a, ok := c.account(s, id)
	if !ok {
		return nil, fmt.Errorf("%w %q", errNoAccount, id)
	}
	if maxAge > 0 {
		if r, ok := c.state.FreshQuota(a.ID, time.Now(), maxAge); ok {
			return &management.QuotaReply{FetchedAt: r.At.UTC(), Source: r.Source, Quota: r.Quota}, nil
		}
		if e := c.noQuotaFor(a.ID); e != nil {
			return nil, e
		}
	}
	g := s.exts[a.Extension]
	if g == nil {
		return nil, &llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", a.Extension)}
	}
	for try := 0; ; try++ {
		cr, version, err := c.credential(ctx, a)
		if err != nil {
			return nil, err
		}
		asked := time.Now().UTC()
		q, e := g.Quota(ctx, protocol.Account{ID: a.ID, Settings: a.Settings, Credential: cr, ProxyURL: a.ProxyURL, Headers: a.Headers})
		if e == nil || e.Code == llm.CodeUnsupported {
			c.accounts.Lock()
			defer c.accounts.Unlock()
			if c.quotaProviders[a.ID] != a.Extension || asked.Before(c.quotaSince[a.ID]) {
				return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "the account's provider changed during the quota check"}
			}
		}
		if e == nil {
			c.state.ForgetNoQuota(a.ID)
			at := time.Now().UTC()
			r := c.state.NoteQuota(a.ID, q, asked, at)
			c.keepReading(a.ID, r)
			c.publishQuota(a, r)
			return &management.QuotaReply{FetchedAt: r.At, Source: r.Source, Quota: r.Quota}, nil
		}
		if e.Code == llm.CodeAuth && a.Managed && try == 0 && c.creds.Rejected(ctx, a.ID, version) {
			continue
		}
		if e.Code == llm.CodeUnsupported {
			c.noteNoQuota(a.ID, e)
		}
		return nil, e
	}
}

func (c *Core) useReset(w http.ResponseWriter, r *http.Request, s *snapshot, id string, req management.UseResetRequest) {
	a, ok := c.account(s, id)
	if !ok {
		respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no account %q", id))
		return
	}
	req.Reset = strings.TrimSpace(req.Reset)
	switch {
	case req.Reset == "" || len(req.Reset) > protocol.MaxResetIDBytes:
		respond.Error(w, http.StatusBadRequest, "invalid_request", "reset must name one of the account's banked resets")
		return
	case req.RequestID != "" && !protocol.ValidResetRequestID(req.RequestID):
		respond.Error(w, http.StatusBadRequest, "invalid_request", "request_id must be 8 to 64 bytes of letters, digits and -")
		return
	}
	if req.RequestID == "" {
		req.RequestID = protocol.NewResetRequestID()
	}
	if rec, ok := c.loginRecord(id); ok && rec.Home != "" {
		respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf("account %q is lent by its home; use the reset on your home", id))
		return
	}
	g := s.exts[a.Extension]
	if g == nil {
		writeResetError(w, &llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", a.Extension)}, req.RequestID)
		return
	}
	if !host.UsesResets(g.Info()) {
		respond.Error(w, http.StatusUnprocessableEntity, "unsupported", fmt.Sprintf("extension %s cannot use banked resets", a.Extension))
		return
	}
	if _, running := c.resetting.LoadOrStore(id, struct{}{}); running {
		respond.Error(w, http.StatusConflict, "busy", fmt.Sprintf("a reset is already being used on account %q", id))
		return
	}
	defer c.resetting.Delete(id)
	ctx := context.WithoutCancel(r.Context())
	var res *protocol.ResetResult
	for try := 0; ; try++ {
		cr, version, err := c.credential(ctx, a)
		if err != nil {
			var le *llm.Error
			if !errors.As(err, &le) {
				respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
				return
			}
			writeResetError(w, le, req.RequestID)
			return
		}
		var e *llm.Error
		res, e = g.UseReset(ctx, protocol.Account{ID: a.ID, Settings: a.Settings, Credential: cr, ProxyURL: a.ProxyURL, Headers: a.Headers},
			protocol.ResetUse{ID: req.Reset, RequestID: req.RequestID})
		if e == nil {
			break
		}
		if e.Code == llm.CodeAuth && a.Managed && try == 0 && c.creds.Rejected(ctx, a.ID, version) {
			continue
		}
		writeResetError(w, e, req.RequestID)
		return
	}
	reply := management.UseResetReply{Outcome: res.Outcome, Message: res.Message, RequestID: req.RequestID}
	if res.Outcome == protocol.ResetUsed || res.Outcome == protocol.ResetAlreadyUsed {
		c.state.Reset(a, time.Now())
		if q, err := c.accountQuota(ctx, s, id, 0); err == nil {
			reply.Quota = q
		}
	}
	respond.JSON(w, http.StatusOK, reply)
}

func writeResetError(w http.ResponseWriter, e *llm.Error, requestID string) {
	code := http.StatusBadGateway
	switch e.Code {
	case llm.CodeExtensionUnavailable:
		code = http.StatusServiceUnavailable
	case llm.CodeUnsupported:
		code = http.StatusUnprocessableEntity
	}
	respond.JSON(w, code, map[string]any{"error": route.Brief(e), "request_id": requestID})
}

func (c *Core) testAccount(ctx context.Context, s *snapshot, id, model string) (TestResult, error) {
	a, ok := c.account(s, id)
	if !ok {
		return TestResult{}, fmt.Errorf("%w %q", errNoAccount, id)
	}
	if a.QuotaOnly || c.quotaReader(s, a.Extension) {
		return TestResult{}, fmt.Errorf("account %q %w", id, errQuotaOnly)
	}
	if model == "" && a.Extension == "pluxy/claude" && routeAccountKind(a) == protocol.CredentialOAuth {
		if rec, ok := c.creds.Record(id); ok && a.Managed && rec.Disabled {
			return TestResult{}, errQuotaDisabled
		}
		start := time.Now()
		q, err := c.accountQuota(ctx, s, id, 0)
		res := TestResult{QuotaCheck: true, LatencyMS: time.Since(start).Milliseconds(), OK: err == nil}
		if err != nil {
			var e *llm.Error
			if !errors.As(err, &e) {
				return TestResult{}, err
			}
			res.Error = route.Brief(e)
		} else {
			res.Limits = q.Quota.Limits
		}
		return res, nil
	}
	if model == "" {
		reply, err := c.accountModels(ctx, s, id)
		if err != nil {
			return TestResult{}, err
		}
		for _, m := range reply.Models {
			if !m.Excluded {
				model = m.ID
				break
			}
		}
		if model == "" {
			return TestResult{}, fmt.Errorf("%w: account %q lists no models; send model", errNoModel, id)
		}
	}
	maxTokens := testMaxTokens
	req := route.SentAs(llm.Request{Items: []llm.Item{{Type: llm.ItemMessage, Role: llm.RoleUser,
		Content: []llm.Part{{Type: llm.PartText, Text: testPrompt}}}}, Options: llm.Options{MaxOutputTokens: &maxTokens}}, model)
	res := TestResult{Model: model}
	start := time.Now()
	for try := 0; ; try++ {
		cr, version, err := c.credential(ctx, a)
		if err != nil {
			var le *llm.Error
			if !errors.As(err, &le) {
				return TestResult{}, err
			}
			res.Error = route.Brief(le)
			break
		}
		res = runTest(ctx, s, a, cr, req)
		if res.Error != nil && res.Error.Code == llm.CodeAuth && a.Managed && try == 0 && c.creds.Rejected(ctx, a.ID, version) {
			continue
		}
		break
	}
	res.Model, res.LatencyMS = model, time.Since(start).Milliseconds()
	res.OK = res.Error == nil
	if res.OK {
		c.state.Answered(a, model)
	}
	return res, nil
}

func runTest(ctx context.Context, s *snapshot, a route.Account, cr *protocol.Credential, req llm.Request) TestResult {
	var res TestResult
	st := s.Attempt(ctx, a.Extension, protocol.Account{ID: a.ID, Settings: a.Settings, Credential: cr, ProxyURL: a.ProxyURL, Headers: a.Headers}, req)
	defer st.Close()
	var reply strings.Builder
	for {
		ev := st.Next()
		switch ev.Type {
		case llm.EventResponseStart:
			if ev.Response != nil {
				res.Served = ev.Response.Model
			}
		case llm.EventTextDelta:
			if utf8.RuneCountInString(reply.String()) < testReplyMax {
				reply.WriteString(ev.Delta)
			}
		case llm.EventFinish:
			if ev.Finish != nil {
				res.FinishReason = ev.Finish.Reason
			}
			res.Usage = ev.Usage
		case llm.EventError:
			res.Error = route.Brief(ev.Error)
			if res.Error == nil {
				res.Error = &llm.Error{Code: llm.CodeInternal, Message: "the attempt failed without an error"}
			}
		}
		if ev.Terminal() {
			break
		}
	}
	res.Reply = truncateRunes(reply.String(), testReplyMax)
	if res.Usage != nil {
		u := *res.Usage
		u.Raw = nil
		res.Usage = &u
	}
	return res
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
