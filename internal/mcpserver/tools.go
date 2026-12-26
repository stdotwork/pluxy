package mcpserver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
)

const (
	maxLogBody     = 2000
	scanEvery      = time.Second
	scanTries      = 10
	remoteQuotaAge = "60s"
)

type arguments map[string]any

func (a arguments) text(name string) string {
	s, _ := a[name].(string)
	return strings.TrimSpace(s)
}

func (a arguments) need(name string) (string, error) {
	if s := a.text(name); s != "" {
		return s, nil
	}
	return "", fmt.Errorf("%s is required", name)
}

func (a arguments) id(name string) (string, error) {
	s, err := a.need(name)
	if err == nil && (s == "." || s == "..") {
		return "", fmt.Errorf("%s %q is not an id", name, s)
	}
	return s, err
}

type tool struct {
	name, title, description string
	properties               map[string]any
	required                 []string
	openWorld                bool
	run                      func(c *session, a arguments) (any, error)
}

func stringProperty(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

var tools = []tool{
	{
		name: "recommend_model", title: "Choose an available model",
		description: "Compare the first account for up to 12 chat routes by remaining quota, or check one model. Supply minutes for an estimate from the selected account's recent pace. Does not assess quality, price or client key restrictions.",
		properties: map[string]any{
			"model":    stringProperty("check just this model"),
			"provider": stringProperty("only this provider id"),
			"session":  stringProperty(sessionHelp),
			"minutes":  map[string]any{"type": "integer", "minimum": 1, "maximum": 1440, "description": "expected task duration in minutes"},
		},
		run: recommend,
	},
	{
		name: "last_failure", title: "Explain the last failure",
		description: "Newest matching recorded failure and next step. Scope to the requested model and time when known. Otherwise searches across core.",
		properties:  requestFilters(),
		run:         lastFailure,
	},
	{
		name: "status", title: "pluxy status",
		description: "Whether anything needs the person (accounts signed out, broken, cooling or out of quota, with why, until when and the fix), and the quota left per provider with when it resets.",
		run:         status,
	},
	{
		name: "quota", title: "Quota by account",
		description: "Each account's plan, health and limits: share left and when each resets. Optionally one provider's accounts.",
		properties:  map[string]any{"provider": stringProperty("only this provider's accounts, such as pluxy/claude (the provider ids are in status)")},
		run:         quota,
	},
	{
		name: "refresh_quota", title: "Read an account's quota now", openWorld: true,
		description: "Ask one account's provider for its quota now instead of using the last reading. It reads quota only and sends no model request.",
		properties:  map[string]any{"account": stringProperty("the account's id from quota or status")},
		required:    []string{"account"},
		run:         refreshQuota,
	},
	{
		name: "models", title: "Models",
		description: "Every model a client can ask pluxy for, with its provider and the accounts that serve it. Optionally one provider's models.",
		properties:  map[string]any{"provider": stringProperty("only this provider's models, such as pluxy/codex")},
		run:         models,
	},
	{
		name: "route", title: "Who would serve a model",
		description: "The accounts a request for this model would try now, in order, and why each other account that offers it is left out (out of quota, cooling down, needs sign-in, turned off), with until when. " +
			"For this coding tool's own session when it tells pluxy's tools which one it is, or the session given: the account it is pinned or bound to.",
		properties: map[string]any{
			"model":   stringProperty("the model name as a client sends it"),
			"session": stringProperty(sessionHelp),
		},
		required: []string{"model"},
		run:      routeOf,
	},
	{
		name: "recent_requests", title: "Recent requests",
		description: "The latest requests pluxy served, newest first: model, provider, account, status, error and when to retry. Pass failed=true for failures only. Each has an id for request_detail.",
		properties:  recentFilters(),
		run:         recentRequests,
	},
	{
		name: "request_detail", title: "One request in detail",
		description: "One request by its id: what the client sent pluxy, each attempt upstream with its status, and the reply or error. Request bodies are left out unless include_bodies is true.",
		properties: map[string]any{
			"id":             stringProperty("the request's id from recent_requests"),
			"include_bodies": map[string]any{"type": "boolean", "description": "also return the request bodies (prompts), which can be long"},
		},
		required: []string{"id"},
		run:      requestDetail,
	},
	{
		name: "clients", title: "Coding tools",
		description: "The coding tools on pluxy's computer: whether each is found and connected to pluxy, and the model it starts with.",
		run:         clients,
	},
	{
		name: "set_client_model", title: "Change a coding tool's model",
		description: "Connect a coding tool to pluxy, or change the model it starts with. The tool uses it from its next start. Use a tool id from clients and a model id from models.",
		properties: map[string]any{
			"tool":  stringProperty("the tool's id from clients, such as claude-code or codex"),
			"model": stringProperty("a model id from models"),
		},
		required: []string{"tool", "model"},
		run:      setClientModel,
	},
	{
		name: "pin_session", title: "Keep this session on one account",
		description: "Send every request of this coding tool's session to one account, for each model that account serves (a model it does not serve, such as another provider's, routes as usual). " +
			"While the account is out of quota, cooling down or needs sign-in, the session's requests fail instead of moving to another account. " +
			"The pin ends with unpin_session, when the account is removed, when core restarts, or once the session sends no request for routing.session_affinity.ttl_ms (an hour by default). Pinning again moves it.",
		properties: map[string]any{
			"account": stringProperty("the account's id from quota or status"),
			"session": stringProperty(sessionHelp),
		},
		required: []string{"account"},
		run:      pinSession,
	},
	{
		name: "unpin_session", title: "Stop keeping this session on one account",
		description: "Route this coding tool's session as usual again, after pin_session.",
		properties:  map[string]any{"session": stringProperty(sessionHelp)},
		run:         unpinSession,
	},
	{name: "pause_account", title: "Pause an account", description: "Turn off this account for every tool until a person enables it again. Use only when explicitly asked.", properties: map[string]any{"account": stringProperty("account id from quota")}, required: []string{"account"}, run: pauseAccount},
}

func pauseAccount(c *session, a arguments) (any, error) {
	id, err := a.id("account")
	if err != nil {
		return nil, err
	}
	var r management.AccountReply
	if _, err = c.get(Command{Words: "account show", Args: []string{id}}, accountPath(id), nil, &r); err != nil {
		return nil, err
	}
	if !r.Account.Disabled {
		disabled := true
		if _, err = c.call(Command{Words: "account disable", Args: []string{id}}, http.MethodPatch, accountPath(id), nil, management.AccountPatch{Disabled: &disabled}, &r); err != nil {
			return nil, err
		}
	}
	return struct {
		Account string     `json:"account"`
		Paused  bool       `json:"paused"`
		Until   *time.Time `json:"until,omitempty"`
	}{id, r.Account.Disabled, r.Account.DisabledUntil}, nil
}

const sessionHelp = "a session ID as the coding tool sends it to pluxy (default: this coding tool's own session, when it tells pluxy's tools which one it is)"

const (
	claudeCodeClient     = "claude-code"
	claudeCodeSessionEnv = "CLAUDE_CODE_SESSION_ID"
	codexSessionMeta     = "sessionId"
	openCodeSessionMeta  = "ai.opencode/sessionID"
)

type callerSession struct {
	id, from, note string
}

func (c *session) caller(a arguments) callerSession {
	if s := a.text("session"); s != "" {
		return callerSession{id: s, from: "argument"}
	}
	for _, m := range []struct{ key, from string }{{codexSessionMeta, "codex"}, {openCodeSessionMeta, "opencode"}} {
		var s string
		if json.Unmarshal(c.meta[m.key], &s) == nil && strings.TrimSpace(s) != "" {
			return callerSession{id: strings.TrimSpace(s), from: m.from}
		}
	}
	if c.server.clientName() == claudeCodeClient {
		if s := c.server.env(claudeCodeSessionEnv); s != "" {
			return callerSession{id: s, from: "claude-code",
				note: "Claude Code gives pluxy's tools the session they started in, and keeps it after /clear, whose requests are a new session; to pin the new conversation after /clear, call pin_session again with session set to the value of $" + claudeCodeSessionEnv + " in Claude Code's shell"}
		}
	}
	return callerSession{}
}

func (c *session) needSession(a arguments) (callerSession, error) {
	if s := c.caller(a); s.id != "" {
		return s, nil
	}
	return callerSession{}, errors.New("session is required: this coding tool does not tell pluxy's tools which session is calling. " +
		"Pass the session ID it sends pluxy, such as the value of $" + claudeCodeSessionEnv + " in Claude Code's shell")
}

type session struct {
	ctx    context.Context
	server *Server
	meta   map[string]json.RawMessage
}

func (c *session) try(command Command, method, path string, query url.Values, in, out any) ([]byte, error) {
	return c.server.Management.Call(context.WithValue(c.ctx, commandKey{}, command), method, path, query, in, out)
}

func (c *session) call(command Command, method, path string, query url.Values, in, out any) ([]byte, error) {
	body, err := c.try(command, method, path, query, in, out)
	if err != nil {
		return nil, c.server.stepFailed(command, err)
	}
	return body, nil
}

func (c *session) get(command Command, path string, query url.Values, out any) ([]byte, error) {
	return c.call(command, http.MethodGet, path, query, nil, out)
}

func (c *session) when(unix int64) (string, string) {
	if unix <= 0 {
		return "", ""
	}
	return c.whenTime(time.Unix(unix, 0))
}

func (c *session) whenTime(t time.Time) (string, string) {
	if t.IsZero() {
		return "", ""
	}
	left := t.Sub(c.server.now())
	if left <= 0 {
		return t.UTC().Format(time.RFC3339), ""
	}
	return t.UTC().Format(time.RFC3339), left.Round(time.Minute).String()
}

type limit struct {
	Label       string   `json:"label"`
	LeftPercent *int     `json:"left_percent,omitempty"`
	Left        *float64 `json:"left,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	ResetsAt    string   `json:"resets_at,omitempty"`
	ResetsIn    string   `json:"resets_in,omitempty"`
	Models      []string `json:"models,omitempty"`
	Paid        bool     `json:"paid,omitempty"`
}

type accountHealth struct {
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
	Until string `json:"until,omitempty"`
	Fix   string `json:"fix,omitempty"`
}

func (c *session) health(a management.Account) accountHealth {
	h := accountHealth{State: a.Health.State}
	if a.Disabled {
		h.State = "turned_off"
	}
	if w := accountview.HealthWhy(a.Health); w != "-" {
		h.Why = w
	}
	if f := accountview.HealthFix(a.ID, a.Extension, a.Health); f != "-" {
		h.Fix = f
	}
	switch {
	case a.Health.Until != nil:
		h.Until, _ = c.whenTime(*a.Health.Until)
	case a.Health.NextCheck != nil:
		h.Until, _ = c.whenTime(*a.Health.NextCheck)
	}
	return h
}

func (c *session) limits(q *management.QuotaReply) []limit {
	if q == nil || q.Quota == nil {
		return nil
	}
	out := []limit{}
	for _, l := range q.Quota.Limits {
		if l.Feature {
			continue
		}
		m := limit{Label: cmp.Or(l.Label, l.ID), Models: l.Models, Paid: l.Paid}
		if p, ok := accountview.LeftPercent(l); ok {
			m.LeftPercent = &p
		} else if l.Remaining != nil {
			m.Left, m.Unit = l.Remaining, l.Unit
		} else if !l.Unlimited {
			continue
		}
		m.ResetsAt, m.ResetsIn = c.when(l.ResetsAt)
		out = append(out, m)
	}
	return out
}

func status(c *session, _ arguments) (any, error) {
	var g management.GlanceReply
	if _, err := c.get(Command{Words: "glance"}, "/glance", nil, &g); err != nil {
		return nil, err
	}
	var accounts management.AccountsReply
	if _, err := c.get(Command{Words: "account list"}, "/accounts", nil, &accounts); err != nil {
		return nil, err
	}
	type pool struct {
		Provider string  `json:"provider"`
		Title    string  `json:"title"`
		Accounts int     `json:"accounts"`
		Limits   []limit `json:"limits"`
	}
	type attention struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Provider string `json:"provider"`
		accountHealth
	}
	out := struct {
		Alerts    []string    `json:"alerts,omitempty"`
		NeedsYou  int         `json:"needs_you"`
		Providers []pool      `json:"providers"`
		Attention []attention `json:"attention"`
	}{Alerts: g.Alerts, NeedsYou: g.NeedsYou, Providers: []pool{}, Attention: []attention{}}
	for _, p := range g.Pools {
		lim := []limit{}
		for _, l := range p.Limits {
			left := l.LeftPercent
			m := limit{Label: l.Label, LeftPercent: &left}
			m.ResetsAt, m.ResetsIn = c.when(l.ResetsAt)
			lim = append(lim, m)
		}
		out.Providers = append(out.Providers, pool{Provider: p.Extension, Title: p.Title, Accounts: p.Accounts, Limits: lim})
	}
	for _, a := range accounts.Accounts {
		if a.Disabled || a.Health.State == "" || a.Health.State == "ok" {
			continue
		}
		out.Attention = append(out.Attention, attention{ID: a.ID, Name: cmp.Or(a.Label, a.Name), Provider: a.Extension, accountHealth: c.health(a)})
	}
	return out, nil
}

type accountQuota struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Provider string        `json:"provider"`
	Access   string        `json:"access"`
	Plan     string        `json:"plan,omitempty"`
	Health   accountHealth `json:"health"`
	ReadAt   string        `json:"read_at,omitempty"`
	Limits   []limit       `json:"limits"`
	NoQuota  string        `json:"no_quota,omitempty"`
}

func (c *session) accountQuota(a management.Account, q *management.QuotaReply) accountQuota {
	out := accountQuota{ID: a.ID, Name: cmp.Or(a.Label, a.Name), Provider: a.Extension, Access: accountview.Access(a.Kind), Health: c.health(a), Limits: c.limits(q), NoQuota: a.NoQuota}
	if out.Limits == nil {
		out.Limits = []limit{}
	}
	if q != nil {
		if q.Quota != nil {
			out.Plan = q.Quota.Plan
		}
		if !q.FetchedAt.IsZero() {
			out.ReadAt = q.FetchedAt.UTC().Format(time.RFC3339)
		}
	}
	return out
}

func quota(c *session, a arguments) (any, error) {
	command := Command{Words: "account list"}
	var query url.Values
	if p := a.text("provider"); p != "" {
		command.Flags = []string{"--provider", p}
		query = url.Values{"extension": {p}}
	}
	var r management.AccountsReply
	if _, err := c.get(command, "/accounts", query, &r); err != nil {
		return nil, err
	}
	out := struct {
		Accounts []accountQuota `json:"accounts"`
	}{Accounts: []accountQuota{}}
	for _, acc := range r.Accounts {
		out.Accounts = append(out.Accounts, c.accountQuota(acc, acc.Quota))
	}
	return out, nil
}

func accountPath(id string) string { return "/accounts/" + url.PathEscape(id) }

func refreshQuota(c *session, a arguments) (any, error) {
	id, err := a.id("account")
	if err != nil {
		return nil, err
	}
	var q management.QuotaReply
	command := Command{Words: "account quota", Args: []string{id}}
	var query url.Values
	if c.server.Remote {
		query = url.Values{"max_age": {remoteQuotaAge}}
	}
	if _, err := c.try(command, http.MethodGet, accountPath(id)+"/quota", query, nil, &q); err != nil {
		var ae *management.APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusUnprocessableEntity || ae.Code != "unsupported" {
			return nil, c.server.stepFailed(command, err)
		}
		q = management.QuotaReply{}
	}
	var r management.AccountReply
	if _, err := c.get(Command{Words: "account show", Args: []string{id}}, accountPath(id), nil, &r); err != nil {
		return nil, err
	}
	return c.accountQuota(r.Account, &q), nil
}

func models(c *session, a arguments) (any, error) {
	var r management.ModelsReply
	if _, err := c.get(Command{Words: "model list"}, "/models", nil, &r); err != nil {
		return nil, err
	}
	type model struct {
		ID       string   `json:"id"`
		Provider string   `json:"provider"`
		Accounts []string `json:"accounts"`
		Chat     bool     `json:"chat"`
	}
	provider := a.text("provider")
	out := struct {
		Models []model `json:"models"`
	}{Models: []model{}}
	for _, m := range r.Models {
		if provider != "" && m.Extension != provider {
			continue
		}
		out.Models = append(out.Models, model{ID: m.ID, Provider: m.Extension, Accounts: m.Accounts, Chat: m.Chat})
	}
	return out, nil
}

func routeOf(c *session, a arguments) (any, error) {
	model, err := a.need("model")
	if err != nil {
		return nil, err
	}
	command := Command{Words: "route", Args: []string{model}}
	query := url.Values{"model": {model}}
	if s := c.caller(a); s.id != "" {
		command.Flags = []string{"--session", s.id}
		query.Set("session", s.id)
	}
	body, err := c.get(command, "/route", query, nil)
	if err != nil {
		return nil, err
	}
	r := map[string]any{}
	if len(strings.TrimSpace(string(body))) > 0 {
		if err := json.Unmarshal(body, &r); err != nil {
			return nil, c.server.stepFailed(command, err)
		}
	}
	var reply management.RouteReply
	_ = json.Unmarshal(body, &reply)
	served := len(reply.Order) > 0 || len(reply.Chain) > 0 || reply.Virtual != "" ||
		slices.ContainsFunc(reply.LeftOut, func(l route.PlanLeftOut) bool { return l.Reason != route.MissNotOffered })
	if r == nil {
		r = map[string]any{}
	}
	if !served {
		r["served"] = false
		r["next"] = "no account can serve this model now; the models tool lists the models pluxy serves"
	}
	notOffered := 0
	if left, ok := r["left_out"].([]any); ok {
		kept := []any{}
		for _, e := range left {
			if m, ok := e.(map[string]any); ok && m["reason"] == "not_offered" {
				notOffered++
				continue
			}
			kept = append(kept, e)
		}
		r["left_out"] = kept
	}
	if notOffered > 0 {
		r["accounts_not_offering_it"] = notOffered
	}
	return r, nil
}

var eventFields = []string{"id", "timestamp", "model", "served_model", "provider", "account", "account_name", "label", "status", "failed", "error_code", "error", "retry_at", "attempts", "why", "latency_ms", "endpoint"}

func requestFilters() map[string]any {
	return map[string]any{
		"model":    stringProperty("exact model the client requested"),
		"provider": stringProperty("provider id, when a provider handled the request"),
		"account":  stringProperty("account id, when an account handled the request"),
		"since":    stringProperty("duration such as 30m, or an RFC 3339 time"),
	}
}

func recentFilters() map[string]any {
	f := requestFilters()
	f["failed"] = map[string]any{"type": "boolean", "description": "only failures (true) or successes (false)"}
	f["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "description": "how many (default 10)"}
	return f
}

type requestPage struct {
	Enabled bool             `json:"enabled"`
	Events  []map[string]any `json:"events"`
}

func readRequests(c *session, a arguments, n int, failed *bool) (requestPage, error) {
	var r requestPage
	query := url.Values{"before": {"0"}, "limit": {strconv.Itoa(n)}}
	cmd := Command{Words: "usage events", Flags: []string{"--before", "0", "--limit", strconv.Itoa(n)}}
	if failed != nil {
		query.Set("failed", strconv.FormatBool(*failed))
		cmd.Flags = append(cmd.Flags, "--failed", strconv.FormatBool(*failed))
	}
	for _, key := range []string{"model", "provider", "account", "since"} {
		if _, sent := a[key]; !sent {
			continue
		}
		value, err := a.need(key)
		if err != nil {
			return r, err
		}
		cmd.Flags = append(cmd.Flags, "--"+key, value)
		query.Set(key, value)
	}
	_, err := c.get(cmd, "/usage/events", query, &r)
	return r, err
}

func recentRequests(c *session, a arguments) (any, error) {
	n := 10
	if value, ok := a["limit"]; ok {
		f, valid := value.(float64)
		if !valid || f < 1 || f > 50 || f != float64(int(f)) {
			return nil, errors.New("limit must be a whole number from 1 to 50")
		}
		n = int(f)
	}
	var failed *bool
	if value, sent := a["failed"]; sent {
		f, ok := value.(bool)
		if !ok {
			return nil, errors.New("failed must be true or false")
		}
		failed = &f
	}
	r, err := readRequests(c, a, n, failed)
	if err != nil {
		return nil, err
	}
	requests := make([]map[string]any, 0, len(r.Events))
	for _, event := range r.Events {
		kept := map[string]any{}
		for _, k := range eventFields {
			if v, ok := event[k]; ok {
				kept[k] = v
			}
		}
		requests = append(requests, kept)
	}
	return map[string]any{"recording": r.Enabled, "requests": requests}, nil
}

func forRemote(t tool) tool {
	switch t.name {
	case "request_detail":
		t.description = "One request by its id: what the client sent pluxy and each attempt upstream, with their statuses. The bodies of the request and of the replies, the client's address and its headers are left out."
		t.properties = map[string]any{"id": t.properties["id"]}
	case "refresh_quota":
		t.description = "Read one account's quota from its provider, reusing a reading less than a minute old. It reads quota only and sends no model request."
	}
	return t
}

var errBodiesHere = errors.New("include_bodies is offered only by pluxy mcp on core's computer: the request bodies hold the prompts")

func requestDetail(c *session, a arguments) (any, error) {
	if _, sent := a["include_bodies"]; sent && c.server.Remote {
		return nil, errBodiesHere
	}
	id, err := a.id("id")
	if err != nil {
		return nil, err
	}
	var r struct {
		Content string `json:"content"`
	}
	if _, err := c.get(Command{Words: "log request", Args: []string{id}}, "/request-log-by-id/"+url.PathEscape(id), url.Values{"format": {"json"}}, &r); err != nil {
		return nil, err
	}
	bodies, _ := a["include_bodies"].(bool)
	return map[string]any{"id": id, "log": trimLog(r.Content, bodies, c.server.Remote)}, nil
}

func trimLog(log string, bodies, remote bool) string {
	hint := "; include_bodies=true returns them"
	if remote {
		hint = ""
	}
	var b strings.Builder
	section := ""
	inBody, sawStatus, dropped := false, false, false
	bodyBytes := 0
	flush := func() {
		if bodyBytes > 0 {
			fmt.Fprintf(&b, "[%d bytes left out%s]\n", bodyBytes, hint)
		}
		bodyBytes = 0
	}
	for line := range strings.Lines(log) {
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "=== ") && strings.HasSuffix(t, " ===") {
			flush()
			section = strings.Trim(t, "= ")
			inBody = section == "REQUEST BODY"
			sawStatus = false
			dropped = remote && section == "HEADERS"
			if !dropped {
				b.WriteString(line)
			}
			continue
		}
		if dropped || (remote && section == "REQUEST INFO" && strings.HasPrefix(line, "Client IP: ")) {
			continue
		}
		if strings.HasPrefix(line, "Status: ") {
			sawStatus = true
		}
		if strings.TrimSpace(line) == "" && (section == "UPSTREAM REQUEST" || remote && (section == "RESPONSE" || section == "UPSTREAM RESPONSE" && sawStatus)) {
			inBody = true
		}
		if inBody && !bodies {
			bodyBytes += len(line)
			continue
		}
		b.WriteString(line)
	}
	flush()
	s := b.String()
	if !bodies && len(s) > maxLogBody*4 {
		s = s[:maxLogBody*4] + "\n[cut]\n"
	}
	return s
}

func clients(c *session, _ arguments) (any, error) {
	command := Command{Words: "tool list"}
	var s management.Setup
	if _, err := c.call(command, http.MethodPost, "/setup/scan", nil, nil, &s); err != nil {
		return nil, err
	}
	for i := 0; s.Scanning && i < scanTries; i++ {
		select {
		case <-c.ctx.Done():
			return nil, c.server.stepFailed(command, c.ctx.Err())
		case <-time.After(scanEvery):
		}
		if _, err := c.get(command, "/setup", nil, &s); err != nil {
			return nil, err
		}
	}
	out := struct {
		Clients []map[string]any `json:"clients"`
	}{Clients: []map[string]any{}}
	for _, cl := range s.Found.Clients {
		kept := map[string]any{
			"id": cl.ID, "name": cmp.Or(cl.Name, cl.ID), "found": cl.Installed,
			"connected": cl.State == management.ClientStateConfigured, "state": cl.State, "config": cl.Config,
		}
		if cl.ConnectedByPluxy {
			var p management.ClientPaste
			if _, err := c.get(command, "/setup/clients/"+url.PathEscape(cl.ID)+"/paste", nil, &p); err != nil {
				return nil, err
			}
			if p.Model != "" {
				kept["model"] = p.Model
			}
		}
		out.Clients = append(out.Clients, kept)
	}
	return out, nil
}

func setClientModel(c *session, a arguments) (any, error) {
	name, err := a.id("tool")
	if err != nil {
		return nil, err
	}
	model, err := a.need("model")
	if err != nil {
		return nil, err
	}
	r := map[string]any{}
	command := Command{Words: "tool connect", Args: []string{name}, Flags: []string{"--model", model}}
	if _, err := c.call(command, http.MethodPost, "/setup/clients/"+url.PathEscape(name)+"/connect", nil, map[string]any{"model": model}, &r); err != nil {
		return nil, err
	}
	return r, nil
}

func pinSession(c *session, a arguments) (any, error) {
	account, err := a.need("account")
	if err != nil {
		return nil, err
	}
	s, err := c.needSession(a)
	if err != nil {
		return nil, err
	}
	var p management.SessionPin
	command := Command{Words: "session pin", Args: []string{s.id, account}}
	if _, err := c.call(command, http.MethodPut, management.SessionPinPath(s.id), nil, management.SessionPinRequest{Account: account}, &p); err != nil {
		return nil, err
	}
	until, _ := c.whenTime(p.Expires)
	out := map[string]any{
		"session": p.Session, "session_from": s.from, "account": p.ID, "public_id": p.Account, "name": p.Name,
		"until_quiet": until, "unpin": fmt.Sprintf("unpin_session, or pluxy session unpin %q", p.Session),
	}
	if s.note != "" {
		out["note"] = s.note
	}
	return out, nil
}

func unpinSession(c *session, a arguments) (any, error) {
	s, err := c.needSession(a)
	if err != nil {
		return nil, err
	}
	command := Command{Words: "session unpin", Args: []string{s.id}}
	if _, err := c.try(command, http.MethodDelete, management.SessionPinPath(s.id), nil, nil, nil); err != nil {
		var ae *management.APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
			return nil, c.server.stepFailed(command, err)
		}
		return map[string]any{"session": s.id, "session_from": s.from, "was_pinned": false}, nil
	}
	return map[string]any{"session": s.id, "session_from": s.from, "was_pinned": true}, nil
}
