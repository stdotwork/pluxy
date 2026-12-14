package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/buildinfo"
	"github.com/stdotwork/pluxy/next/management"
)

var (
	mcpModernVersions = []string{"2026-07-28"}
	mcpLegacyVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}
)

const (
	mcpMetaPrefix   = "io.modelcontextprotocol/"
	mcpMaxText      = 40 << 10
	mcpMaxLogBody   = 2000
	mcpInstructions = "pluxy is the local AI proxy that this coding tool's model requests go through. " +
		"Its tools answer: how much quota is left and when it resets (status, quota), which models can be asked for (models), " +
		"which accounts would serve a model and why others are left out (route), which requests failed and why (recent_requests, request_detail), " +
		"which coding tools are connected (clients), and they can change the model a coding tool starts with (set_client_model). " +
		"Times are RFC 3339 in UTC; resets_in is the time left from when the tool answered."
)

type mcpArgs map[string]any

func (a mcpArgs) text(name string) string {
	s, _ := a[name].(string)
	return strings.TrimSpace(s)
}

func (a mcpArgs) need(name string) (string, error) {
	if s := a.text(name); s != "" {
		return s, nil
	}
	return "", fmt.Errorf("%s is required", name)
}

type mcpTool struct {
	name, title, description string
	properties               map[string]any
	required                 []string
	readOnly, openWorld      bool
	run                      func(c *mcpCaller, a mcpArgs) (any, error)
}

func mcpString(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

var mcpTools = []mcpTool{
	{
		name: "status", title: "pluxy status", readOnly: true,
		description: "Whether anything needs the person (accounts signed out, broken, cooling or out of quota, with why, until when and the fix), and the quota left per provider with when it resets.",
		run:         mcpStatus,
	},
	{
		name: "quota", title: "Quota by account", readOnly: true,
		description: "Each account's plan, health and limits: share left and when each resets. Optionally one provider's accounts.",
		properties:  map[string]any{"provider": mcpString("only this provider's accounts, such as pluxy/claude (the provider ids are in status)")},
		run:         mcpQuota,
	},
	{
		name: "refresh_quota", title: "Read an account's quota now", readOnly: true, openWorld: true,
		description: "Ask one account's provider for its quota now instead of using the last reading. It reads quota only and sends no model request.",
		properties:  map[string]any{"account": mcpString("the account's id from quota or status")},
		required:    []string{"account"},
		run:         mcpRefreshQuota,
	},
	{
		name: "models", title: "Models", readOnly: true,
		description: "Every model a client can ask pluxy for, with its provider and the accounts that serve it. Optionally one provider's models.",
		properties:  map[string]any{"provider": mcpString("only this provider's models, such as pluxy/codex")},
		run:         mcpModels,
	},
	{
		name: "route", title: "Who would serve a model", readOnly: true,
		description: "The accounts a request for this model would try now, in order, and why each other account that offers it is left out (out of quota, cooling down, needs sign-in, turned off), with until when.",
		properties:  map[string]any{"model": mcpString("the model name as a client sends it")},
		required:    []string{"model"},
		run:         mcpRoute,
	},
	{
		name: "recent_requests", title: "Recent requests", readOnly: true,
		description: "The latest requests pluxy served, newest first: model, provider, account, status, error and when to retry. Pass failed=true for failures only. Each has an id for request_detail.",
		properties: map[string]any{
			"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "description": "how many (default 10)"},
			"failed": map[string]any{"type": "boolean", "description": "only failed requests (true) or only successful ones (false)"},
			"since":  mcpString("only requests from this long ago, such as 30m, 24h or 7d"),
		},
		run: mcpRecentRequests,
	},
	{
		name: "request_detail", title: "One request in detail", readOnly: true,
		description: "One request by its id: what the client sent pluxy, each attempt upstream with its status, and the reply or error. Request bodies are left out unless include_bodies is true.",
		properties: map[string]any{
			"id":             mcpString("the request's id from recent_requests"),
			"include_bodies": map[string]any{"type": "boolean", "description": "also return the request bodies (prompts), which can be long"},
		},
		required: []string{"id"},
		run:      mcpRequestDetail,
	},
	{
		name: "clients", title: "Coding tools", readOnly: true,
		description: "The coding tools on pluxy's computer: whether each is found and connected to pluxy, and the model it starts with.",
		run:         mcpClients,
	},
	{
		name: "set_client_model", title: "Change a coding tool's model",
		description: "Connect a coding tool to pluxy, or change the model it starts with. The tool uses it from its next start. Use a tool id from clients and a model id from models.",
		properties: map[string]any{
			"tool":  mcpString("the tool's id from clients, such as claude-code or codex"),
			"model": mcpString("a model id from models"),
		},
		required: []string{"tool", "model"},
		run:      mcpSetClientModel,
	},
}

type mcpCaller struct {
	global []string
	getenv func(string) string
	now    func() time.Time
}

type mcpCallError struct {
	command string
	code    int
	message string
	stdout  []byte
}

func (e mcpCallError) Error() string {
	return fmt.Sprintf("pluxy %s failed (exit %d): %s", e.command, e.code, e.message)
}

func (c *mcpCaller) cli(out any, words ...string) error {
	argv := append(append(slices.Clone(words), "--json"), c.global...)
	var stdout, stderr bytes.Buffer
	code := runCLIWithInput(argv, strings.NewReader(""), &stdout, &stderr, c.getenv, false)
	if code != exitOK {
		msg := strings.TrimSpace(stderr.String())
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		for line := range strings.Lines(msg) {
			if json.Unmarshal([]byte(line), &e) == nil && e.Error.Message != "" {
				msg = e.Error.Message
				break
			}
		}
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return mcpCallError{command: strings.Join(words, " "), code: code, message: msg, stdout: stdout.Bytes()}
	}
	if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
		return fmt.Errorf("pluxy %s printed no JSON: %w", strings.Join(words, " "), err)
	}
	return nil
}

func (c *mcpCaller) when(unix int64) (string, string) {
	if unix <= 0 {
		return "", ""
	}
	return c.whenTime(time.Unix(unix, 0))
}

func (c *mcpCaller) whenTime(t time.Time) (string, string) {
	if t.IsZero() {
		return "", ""
	}
	left := t.Sub(c.now())
	if left <= 0 {
		return t.UTC().Format(time.RFC3339), ""
	}
	return t.UTC().Format(time.RFC3339), left.Round(time.Minute).String()
}

type mcpLimit struct {
	Label       string   `json:"label"`
	LeftPercent *int     `json:"left_percent,omitempty"`
	Left        *float64 `json:"left,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	ResetsAt    string   `json:"resets_at,omitempty"`
	ResetsIn    string   `json:"resets_in,omitempty"`
	Models      []string `json:"models,omitempty"`
	Paid        bool     `json:"paid,omitempty"`
}

type mcpAccountHealth struct {
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
	Until string `json:"until,omitempty"`
	Fix   string `json:"fix,omitempty"`
}

func (c *mcpCaller) health(a management.Account) mcpAccountHealth {
	h := mcpAccountHealth{State: a.Health.State}
	if a.Disabled {
		h.State = "turned_off"
	}
	if w := healthWhy(a.Health); w != "-" {
		h.Why = w
	}
	if f := healthFix(a.ID, a.Extension, a.Health.Action); f != "-" {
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

func (c *mcpCaller) limits(q *management.QuotaReply) []mcpLimit {
	if q == nil || q.Quota == nil {
		return nil
	}
	out := []mcpLimit{}
	for _, l := range q.Quota.Limits {
		if l.Feature {
			continue
		}
		m := mcpLimit{Label: cmpOr(l.Label, l.ID), Models: l.Models, Paid: l.Paid}
		if p, ok := limitLeftPercent(l); ok {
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

func mcpStatus(c *mcpCaller, _ mcpArgs) (any, error) {
	var g management.GlanceReply
	if err := c.cli(&g, "glance"); err != nil {
		return nil, err
	}
	var accounts management.AccountsReply
	if err := c.cli(&accounts, "account", "list"); err != nil {
		return nil, err
	}
	type pool struct {
		Provider string     `json:"provider"`
		Title    string     `json:"title"`
		Accounts int        `json:"accounts"`
		Limits   []mcpLimit `json:"limits"`
	}
	type attention struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Provider string `json:"provider"`
		mcpAccountHealth
	}
	out := struct {
		NeedsYou  int         `json:"needs_you"`
		Providers []pool      `json:"providers"`
		Attention []attention `json:"attention"`
	}{NeedsYou: g.NeedsYou, Providers: []pool{}, Attention: []attention{}}
	for _, p := range g.Pools {
		lim := []mcpLimit{}
		for _, l := range p.Limits {
			left := l.LeftPercent
			m := mcpLimit{Label: l.Label, LeftPercent: &left}
			m.ResetsAt, m.ResetsIn = c.when(l.ResetsAt)
			lim = append(lim, m)
		}
		out.Providers = append(out.Providers, pool{Provider: p.Extension, Title: p.Title, Accounts: p.Accounts, Limits: lim})
	}
	for _, a := range accounts.Accounts {
		if a.Disabled || a.Health.State == "" || a.Health.State == "ok" {
			continue
		}
		out.Attention = append(out.Attention, attention{ID: a.ID, Name: cmpOr(a.Label, a.Name), Provider: a.Extension, mcpAccountHealth: c.health(a)})
	}
	return out, nil
}

type mcpAccountQuota struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Provider string           `json:"provider"`
	Access   string           `json:"access"`
	Plan     string           `json:"plan,omitempty"`
	Health   mcpAccountHealth `json:"health"`
	ReadAt   string           `json:"read_at,omitempty"`
	Limits   []mcpLimit       `json:"limits"`
	NoQuota  string           `json:"no_quota,omitempty"`
}

func (c *mcpCaller) accountQuota(a management.Account, q *management.QuotaReply) mcpAccountQuota {
	out := mcpAccountQuota{ID: a.ID, Name: cmpOr(a.Label, a.Name), Provider: a.Extension, Access: accessOf(a.Kind), Health: c.health(a), Limits: c.limits(q), NoQuota: a.NoQuota}
	if out.Limits == nil {
		out.Limits = []mcpLimit{}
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

func mcpQuota(c *mcpCaller, a mcpArgs) (any, error) {
	words := []string{"account", "list"}
	if p := a.text("provider"); p != "" {
		words = append(words, "--provider", p)
	}
	var r management.AccountsReply
	if err := c.cli(&r, words...); err != nil {
		return nil, err
	}
	out := struct {
		Accounts []mcpAccountQuota `json:"accounts"`
	}{Accounts: []mcpAccountQuota{}}
	for _, acc := range r.Accounts {
		out.Accounts = append(out.Accounts, c.accountQuota(acc, acc.Quota))
	}
	return out, nil
}

func mcpRefreshQuota(c *mcpCaller, a mcpArgs) (any, error) {
	id, err := a.need("account")
	if err != nil {
		return nil, err
	}
	var q management.QuotaReply
	if err := c.cli(&q, "account", "quota", id); err != nil {
		return nil, err
	}
	var r management.AccountReply
	if err := c.cli(&r, "account", "show", id); err != nil {
		return nil, err
	}
	return c.accountQuota(r.Account, &q), nil
}

func mcpModels(c *mcpCaller, a mcpArgs) (any, error) {
	var r management.ModelsReply
	if err := c.cli(&r, "model", "list"); err != nil {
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

func mcpRoute(c *mcpCaller, a mcpArgs) (any, error) {
	model, err := a.need("model")
	if err != nil {
		return nil, err
	}
	var r map[string]any
	if err := c.cli(&r, "route", model); err != nil {
		var ce mcpCallError
		if !errors.As(err, &ce) || ce.code != exitNotFound || json.Unmarshal(ce.stdout, &r) != nil || r == nil {
			return nil, err
		}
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

var mcpEventFields = []string{"id", "timestamp", "model", "served_model", "provider", "account", "account_name", "label", "status", "failed", "error_code", "error", "retry_at", "attempts", "why", "latency_ms", "endpoint"}

func mcpRecentRequests(c *mcpCaller, a mcpArgs) (any, error) {
	limit := 10
	if f, ok := a["limit"].(float64); ok && f >= 1 && f <= 50 {
		limit = int(f)
	}
	words := []string{"usage", "events", "--before", "0", "--limit", strconv.Itoa(limit)}
	if f, ok := a["failed"].(bool); ok {
		words = append(words, "--failed", strconv.FormatBool(f))
	}
	if s := a.text("since"); s != "" {
		words = append(words, "--since", s)
	}
	var r struct {
		Enabled bool             `json:"enabled"`
		Events  []map[string]any `json:"events"`
	}
	if err := c.cli(&r, words...); err != nil {
		return nil, err
	}
	out := struct {
		Recording bool             `json:"recording"`
		Requests  []map[string]any `json:"requests"`
	}{Recording: r.Enabled, Requests: []map[string]any{}}
	for _, e := range r.Events {
		kept := map[string]any{}
		for _, k := range mcpEventFields {
			if v, ok := e[k]; ok {
				kept[k] = v
			}
		}
		out.Requests = append(out.Requests, kept)
	}
	return out, nil
}

func mcpRequestDetail(c *mcpCaller, a mcpArgs) (any, error) {
	id, err := a.need("id")
	if err != nil {
		return nil, err
	}
	var r struct {
		Content string `json:"content"`
	}
	if err := c.cli(&r, "log", "request", id); err != nil {
		return nil, err
	}
	bodies, _ := a["include_bodies"].(bool)
	return map[string]any{"id": id, "log": mcpTrimLog(r.Content, bodies)}, nil
}

func mcpTrimLog(log string, bodies bool) string {
	var b strings.Builder
	section := ""
	inBody := false
	bodyBytes := 0
	flush := func() {
		if bodyBytes > 0 {
			fmt.Fprintf(&b, "[%d bytes left out; include_bodies=true returns them]\n", bodyBytes)
		}
		bodyBytes = 0
	}
	for line := range strings.Lines(log) {
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "=== ") && strings.HasSuffix(t, " ===") {
			flush()
			section = strings.Trim(t, "= ")
			inBody = section == "REQUEST BODY"
			b.WriteString(line)
			continue
		}
		if section == "UPSTREAM REQUEST" && strings.TrimSpace(line) == "" {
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
	if !bodies && len(s) > mcpMaxLogBody*4 {
		s = s[:mcpMaxLogBody*4] + "\n[cut]\n"
	}
	return s
}

func mcpClients(c *mcpCaller, _ mcpArgs) (any, error) {
	var r struct {
		Clients []map[string]any `json:"clients"`
	}
	if err := c.cli(&r, "client", "list"); err != nil {
		return nil, err
	}
	out := struct {
		Clients []map[string]any `json:"clients"`
	}{Clients: []map[string]any{}}
	for _, cl := range r.Clients {
		kept := map[string]any{}
		for _, k := range []string{"id", "name", "found", "connected", "state", "model", "config"} {
			if v, ok := cl[k]; ok {
				kept[k] = v
			}
		}
		out.Clients = append(out.Clients, kept)
	}
	return out, nil
}

func mcpSetClientModel(c *mcpCaller, a mcpArgs) (any, error) {
	tool, err := a.need("tool")
	if err != nil {
		return nil, err
	}
	model, err := a.need("model")
	if err != nil {
		return nil, err
	}
	var r map[string]any
	if err := c.cli(&r, "client", "connect", tool, "--model", model); err != nil {
		return nil, err
	}
	return r, nil
}

type mcpRequest struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type mcpReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpError       `json:"error,omitempty"`
}

func defineMCPFlags(fs *flag.FlagSet, configPath, addr, key *string) {
	fs.StringVar(configPath, "config", "", "the config file to read core's address from, and the management key for a core on this computer (default: the config in pluxy's home)")
	fs.StringVar(addr, "url", "", "core's address, such as http://127.0.0.1:7589 (default: $PLUXY_URL, else from the config)")
	fs.StringVar(key, "key", "", "the management key (default: $PLUXY_MANAGEMENT_KEY, else, for a core on this computer, core's local key)")
}

const mcpUsage = "usage: pluxy mcp [--config file | --url address --key key]  serve pluxy's tools to a coding agent over MCP on standard input and output"

func runMCP(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	var configPath, addr, key string
	fs := flag.NewFlagSet("pluxy mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	defineMCPFlags(fs, &configPath, &addr, &key)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, mcpUsage)
			fmt.Fprintln(stdout, "\nflags:")
			printFlagDefaults(stdout, fs)
			return exitOK
		}
		fmt.Fprintf(stderr, "pluxy: %v. See pluxy help mcp.\n", err)
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "pluxy: mcp takes no argument %q. See pluxy help mcp.\n", fs.Arg(0))
		return exitUsage
	}
	c := &mcpCaller{getenv: getenv, now: time.Now}
	for name, v := range map[string]string{"--config": configPath, "--url": addr, "--key": key} {
		if v != "" {
			c.global = append(c.global, name, v)
		}
	}
	serveMCP(c, stdin, stdout)
	return exitOK
}

func serveMCP(c *mcpCaller, stdin io.Reader, stdout io.Writer) {
	out := bufio.NewWriter(stdout)
	send := func(r mcpReply) {
		r.JSONRPC = "2.0"
		b, _ := json.Marshal(r)
		out.Write(append(b, '\n'))
		out.Flush()
	}
	sc := bufio.NewScanner(stdin)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var req mcpRequest
		if err := json.Unmarshal(line, &req); err != nil {
			send(mcpReply{ID: json.RawMessage("null"), Error: &mcpError{Code: -32700, Message: "parse error"}})
			continue
		}
		if len(req.ID) == 0 {
			continue
		}
		send(c.answer(req))
	}
}

func mcpSupported() []string {
	return append(slices.Clone(mcpModernVersions), mcpLegacyVersions...)
}

func (c *mcpCaller) answer(req mcpRequest) mcpReply {
	var params struct {
		Meta            map[string]json.RawMessage `json:"_meta"`
		ProtocolVersion string                     `json:"protocolVersion"`
		Name            string                     `json:"name"`
		Arguments       mcpArgs                    `json:"arguments"`
	}
	if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) != nil {
		return mcpReply{ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
	}
	modern := ""
	if raw, ok := params.Meta[mcpMetaPrefix+"protocolVersion"]; ok {
		json.Unmarshal(raw, &modern)
		if !slices.Contains(mcpModernVersions, modern) {
			return mcpReply{ID: req.ID, Error: &mcpError{Code: -32022, Message: "Unsupported protocol version",
				Data: map[string]any{"supported": mcpSupported(), "requested": modern}}}
		}
	}
	version, _, _ := buildinfo.Get()
	version = cmpOr(version, "dev")
	var result map[string]any
	switch req.Method {
	case "server/discover":
		result = map[string]any{
			"supportedVersions": mcpSupported(),
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"_meta":             map[string]any{mcpMetaPrefix + "serverInfo": map[string]any{"name": "pluxy", "version": version}},
			"instructions":      mcpInstructions,
			"ttlMs":             0,
			"cacheScope":        "private",
		}
	case "initialize":
		v := mcpLegacyVersions[0]
		if slices.Contains(mcpLegacyVersions, params.ProtocolVersion) {
			v = params.ProtocolVersion
		}
		result = map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "pluxy", "title": "pluxy", "version": version},
			"instructions":    mcpInstructions,
		}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": mcpToolList(), "ttlMs": 0, "cacheScope": "private"}
	case "tools/call":
		i := slices.IndexFunc(mcpTools, func(t mcpTool) bool { return t.name == params.Name })
		if i < 0 {
			return mcpReply{ID: req.ID, Error: &mcpError{Code: -32602, Message: "unknown tool " + strconv.Quote(params.Name)}}
		}
		result = c.call(mcpTools[i], params.Arguments)
	default:
		return mcpReply{ID: req.ID, Error: &mcpError{Code: -32601, Message: "method not found: " + req.Method}}
	}
	if modern != "" {
		result["resultType"] = "complete"
	}
	return mcpReply{ID: req.ID, Result: result}
}

func mcpToolList() []any {
	tools := make([]any, 0, len(mcpTools))
	for _, t := range mcpTools {
		props := t.properties
		if props == nil {
			props = map[string]any{}
		}
		schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(t.required) > 0 {
			schema["required"] = t.required
		}
		tools = append(tools, map[string]any{
			"name": t.name, "title": t.title, "description": t.description, "inputSchema": schema,
			"annotations": map[string]any{"title": t.title, "readOnlyHint": t.readOnly, "destructiveHint": false, "idempotentHint": true, "openWorldHint": t.openWorld},
		})
	}
	return tools
}

func (c *mcpCaller) call(t mcpTool, a mcpArgs) map[string]any {
	v, err := t.run(c, a)
	if err != nil {
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": err.Error()}}, "isError": true}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": err.Error()}}, "isError": true}
	}
	text := string(b)
	if len(text) > mcpMaxText {
		text = text[:mcpMaxText] + " [cut: narrow the question, such as with provider or limit]"
	}
	result := map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": false}
	if len(b) <= mcpMaxText {
		result["structuredContent"] = json.RawMessage(b)
	}
	return result
}
