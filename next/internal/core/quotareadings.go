package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/quotastore"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const maxQuotaHistory = 5000

func (c *Core) openQuotaReadings() {
	c.quotas = quotastore.Open(quotastore.Options{Dir: StateDir(c.opts.ConfigPath)})
	kept := map[string]route.QuotaReading{}
	for _, r := range c.quotas.Latest() {
		kept[r.Account] = route.QuotaReading{At: r.At, Checked: r.Checked, Quota: r.Quota, Source: r.Source}
	}
	c.state.RestoreReadings(kept)
}

func (c *Core) replyQuota(extension, account string, q *protocol.Quota, read time.Time) {
	now := time.Now().UTC()
	asked := now
	if !read.IsZero() && read.Before(now) {
		asked = read
	}
	r, kept, changed := c.state.NoteReplyQuota(account, q, asked, now)
	if !kept {
		return
	}
	c.keepReading(account, r)
	if changed {
		c.publishQuota(route.Account{ID: account, Extension: extension}, r)
	}
}

func (c *Core) keepReading(account string, r route.QuotaReading) {
	if c.quotas != nil {
		c.quotas.Note(quotastore.Reading{Account: account, At: r.At, Checked: r.Checked, Source: r.Source, Quota: r.Quota})
	}
}

func (c *Core) quotaHistory(account string, since, until time.Time) ([]quotastore.Reading, error) {
	if c.quotas == nil {
		return nil, nil
	}
	return c.quotas.History(account, since, until, maxQuotaHistory)
}

func (c *Core) handleQuotaHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s, release := c.acquire()
	_, ok := c.account(s, id)
	release()
	if !ok {
		writeAccountError(w, fmt.Errorf("%w %q", errNoAccount, id))
		return
	}
	since, until, err := historyRange(r.URL.Query(), time.Now())
	if err != nil {
		writeUsageError(w, err)
		return
	}
	kept, err := c.quotaHistory(id, since, until)
	if err != nil {
		respond.Error(w, http.StatusInternalServerError, "internal", "reading the quota history: "+err.Error())
		return
	}
	out := management.QuotaHistoryReply{Account: id, Readings: make([]management.QuotaReply, 0, len(kept))}
	for _, k := range kept {
		out.Readings = append(out.Readings, management.QuotaReply{FetchedAt: k.At.UTC(), Source: k.Source, Quota: k.Quota})
	}
	respond.JSON(w, http.StatusOK, out)
}

func historyRange(q url.Values, now time.Time) (since, until time.Time, err error) {
	if v := q.Get("since"); v != "" {
		if d, ok := parseSinceDuration(v); ok {
			since = now.Add(-d)
		} else if since, err = time.Parse(time.RFC3339, v); err != nil {
			return since, until, fmt.Errorf("since %q must be an RFC 3339 time or a duration such as 24h or 7d", v)
		}
	}
	if v := q.Get("until"); v != "" {
		if until, err = time.Parse(time.RFC3339, v); err != nil {
			return since, until, fmt.Errorf("until %q must be an RFC 3339 time", v)
		}
	}
	return since, until, nil
}

func (h *hostCalls) quotaHistoryCall(params json.RawMessage) (any, *llm.Error) {
	var p protocol.QuotaHistoryQuery
	if e := decodeParams(params, &p); e != nil {
		return nil, e
	}
	if p.Account == "" {
		return nil, invalid("account is missing")
	}
	v, ok := h.accountView(p.Account)
	if !ok {
		return nil, notFound(p.Account)
	}
	var since, until time.Time
	if p.Since > 0 {
		since = time.Unix(p.Since, 0)
	}
	if p.Until > 0 {
		until = time.Unix(p.Until, 0)
	}
	kept, err := h.c.quotaHistory(v.ID, since, until)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInternal, Message: "reading the quota history failed"}
	}
	out := protocol.QuotaReadings{Readings: make([]protocol.QuotaReading, 0, len(kept))}
	for _, k := range kept {
		out.Readings = append(out.Readings, protocol.QuotaReading{Account: v.ID, PublicID: v.PublicID, Label: v.Label, Provider: v.Extension,
			FetchedAt: k.At.UTC(), Source: k.Source, Quota: k.Quota})
	}
	return out, nil
}
