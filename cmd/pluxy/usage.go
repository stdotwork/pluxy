package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

type usageDeviceNames map[string]map[string]bool

func (names usageDeviceNames) record(id, name string) {
	if id == "" || name == "" {
		return
	}
	if names[name] == nil {
		names[name] = make(map[string]bool)
	}
	names[name][id] = true
}

func (names usageDeviceNames) label(id, name string, compact bool) string {
	ids := names[name]
	if id == "" || len(ids) < 2 {
		return name
	}
	if !compact || len(id) != 32 {
		return accountShown(id, name)
	}
	n := 6
	for other := range ids {
		for other != id && n < len(id) && strings.HasPrefix(other, id[:n]) {
			n++
		}
	}
	return id[:n] + " · " + name
}

func runUsage(x *invocation) error {
	if x.opts.buckets < 0 {
		return usageError{"--buckets must be 0 or greater (0 uses core's default)"}
	}
	if err := refuseAmbiguousDevice(x); err != nil {
		return err
	}
	q := url.Values{}
	for k, v := range map[string]string{
		"since":    x.opts.since,
		"until":    x.opts.until,
		"by":       x.opts.by,
		"model":    x.opts.model,
		"account":  x.opts.account,
		"provider": x.opts.provider,
		"key":      x.opts.clientKey,
		"device":   x.opts.device,
		"failed":   x.opts.failed,
		"bucket":   x.opts.bucket,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if x.opts.buckets > 0 {
		q.Set("buckets", strconv.Itoa(x.opts.buckets))
	}
	var u management.UsageReply
	return x.call(http.MethodGet, "/usage", q, nil, &u, func() {
		header := "MODEL"
		groups := u.Models
		switch u.By {
		case "account":
			header = "ACCOUNT"
			groups = withRemainder(u, noAccount)
		case "key":
			header = "KEY"
			groups = withRemainder(u, noClientKey)
		case "provider":
			header = "PROVIDER"
			groups = withRemainder(u, noProvider)
		case "device":
			header = "DEVICE"
			groups = withRemainder(u, thisPluxy)
			names := usageDeviceNames{}
			for _, g := range groups {
				names.record(g.Name, g.Label)
			}
			compact := x.screen().drawn()
			for i, g := range groups {
				groups[i].Label = names.label(g.Name, g.Label, compact)
			}
		case "model":
			header = "MODEL"
			groups = u.Breakdown
		}
		if x.draw(func(width int) []line { return usageLines(u, cmp.Or(u.By, "model"), groups, x.opts.since, width) }) {
			return
		}
		if !u.Enabled {
			x.printf("usage is not recorded (usage.enabled is off)\n")
		}
		x.printf("%d requests, %d failed, %d input and %d output tokens\n", u.Requests, u.Failure, u.Tokens.Input, u.Tokens.Output)
		x.printf("%s\n", costLine(u.Totals))
		if len(groups) == 0 {
			return
		}
		var rows [][]string
		if header == "ACCOUNT" {
			rows = [][]string{{"ACCOUNT", "PROVIDER", "REQUESTS", "FAILED", "INPUT", "OUTPUT", "COST", "SUB AT API PRICES", "FIRST TOKEN"}}
			for _, g := range groups {
				rows = append(rows, append([]string{accountShown(g.Name, g.Label), dash(g.Provider), strconv.FormatInt(g.Requests, 10), strconv.FormatInt(g.Failure, 10),
					strconv.FormatInt(g.Tokens.Input, 10), strconv.FormatInt(g.Tokens.Output, 10)}, spendCells(g.Totals)...))
			}
		} else {
			rows = [][]string{{header, "REQUESTS", "FAILED", "INPUT", "OUTPUT", "COST", "SUB AT API PRICES", "FIRST TOKEN"}}
			for _, g := range groups {
				name := g.Name
				switch header {
				case "KEY":
					name = accountShown(g.Name, g.Label)
				case "DEVICE":
					name = cmp.Or(g.Label, g.Name)
				}
				rows = append(rows, append([]string{name, strconv.FormatInt(g.Requests, 10), strconv.FormatInt(g.Failure, 10),
					strconv.FormatInt(g.Tokens.Input, 10), strconv.FormatInt(g.Tokens.Output, 10)}, spendCells(g.Totals)...))
			}
		}
		x.table(rows)
	})
}

const (
	noClientKey = "(no client key)"
	noAccount   = "(no account)"
	noProvider  = "(no provider)"
	thisPluxy   = "(this pluxy)"
)

const deviceFlagHelp = "only this device's requests, by its name or ID; this pluxy's own name or core id for the requests it served itself"

func withRemainder(u management.UsageReply, name string) []usage.Group {
	groups := slices.Clone(u.Breakdown)
	var rest usage.Totals
	rest.Requests, rest.Failure, rest.Success = u.Requests, u.Failure, u.Success
	rest.Tokens = u.Tokens
	rest.CostUSD, rest.SubscriptionCostUSD = u.CostUSD, u.SubscriptionCostUSD
	rest.Unpriced, rest.UnpricedSubscription = u.Unpriced, u.UnpricedSubscription
	for _, g := range groups {
		rest.Requests -= g.Requests
		rest.Failure -= g.Failure
		rest.Success -= g.Success
		rest.Tokens.Input -= g.Tokens.Input
		rest.Tokens.Output -= g.Tokens.Output
		rest.CostUSD -= g.CostUSD
		rest.SubscriptionCostUSD -= g.SubscriptionCostUSD
		rest.Unpriced -= g.Unpriced
		rest.UnpricedSubscription -= g.UnpricedSubscription
	}
	if rest.Requests <= 0 {
		return groups
	}
	rest.Failure, rest.Success = max(rest.Failure, 0), max(rest.Success, 0)
	rest.Tokens.Input, rest.Tokens.Output = max(rest.Tokens.Input, 0), max(rest.Tokens.Output, 0)
	rest.CostUSD, rest.SubscriptionCostUSD = max(rest.CostUSD, 0), max(rest.SubscriptionCostUSD, 0)
	rest.Unpriced = max(rest.Unpriced, 0)
	rest.UnpricedSubscription = max(rest.UnpricedSubscription, 0)
	return append(groups, usage.Group{Name: name, Totals: rest})
}

func (o *opts) setTrace(id string) error {
	if !server.IsTraceID(id) {
		return errors.New("use a full trace ID such as 20261109061500-3f9a0c2e5b7d4e18")
	}
	o.requestTrace = id
	return nil
}

func runUsageEvents(x *invocation) error {
	if x.opts.limit < 0 {
		return usageError{"--limit must be 0 or greater (0 uses core's default of 100)"}
	}
	if x.opts.last.set && x.opts.last.n < 1 {
		return usageError{"--last must be 1 or greater"}
	}
	if x.opts.last.set && (x.opts.after != "" || x.opts.before != "" || x.opts.limit > 0) {
		return usageError{"--last is the newest events, newest first: use it without --after, --before and --limit"}
	}
	if err := refuseAmbiguousDevice(x); err != nil {
		return err
	}
	q := url.Values{}
	addUsageFilterQuery(q, x.opts)
	for k, v := range map[string]string{
		"after":  x.opts.after,
		"before": x.opts.before,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if x.opts.limit > 0 {
		q.Set("limit", strconv.Itoa(x.opts.limit))
	}
	if x.opts.last.set {
		q.Set("before", "0")
		q.Set("limit", strconv.Itoa(x.opts.last.n))
	}
	if x.screen().drawn() && !x.opts.last.set && x.opts.after == "" && x.opts.before == "" {
		q.Set("before", "0")
		q.Set("limit", strconv.Itoa(cmp.Or(x.opts.limit, eventsOnTerminal)))
	}
	var r management.UsageEventsReply
	show := func() {
		names := usageDeviceNames{}
		for _, e := range r.Events {
			names.record(e.Device, e.DeviceName)
		}
		compact := x.screen().drawn()
		for i, e := range r.Events {
			r.Events[i].DeviceName = names.label(e.Device, e.DeviceName, compact)
		}
		if x.draw(func(width int) []line { return x.around(false, true).pastRequests(r, width) }) {
			return
		}
		if !r.Enabled {
			x.printf("usage is not recorded (usage.enabled is off)\n")
		}
		if len(r.Events) == 0 {
			x.printf("no matching events\n")
			return
		}
		devices := slices.ContainsFunc(r.Events, func(e usage.Event) bool { return e.Device != "" })
		retry := slices.ContainsFunc(r.Events, func(ev usage.Event) bool { return ev.RetryAt != nil })
		failure := slices.ContainsFunc(r.Events, func(ev usage.Event) bool { return ev.Error != "" })
		head := []string{"SEQ", "TRACE", "TIME", "MODEL", "ACCOUNT", "KEY", "STATUS", "TRIES", "WHY", "LATENCY", "FIRST TOKEN", "TOKENS", "COST"}
		if devices {
			head = slices.Insert(head, 3, "DEVICE")
		}
		if retry {
			head = append(head, "RETRY AT")
		}
		if failure {
			head = append(head, "ERROR")
		}
		rows := [][]string{head}
		for _, ev := range r.Events {
			status := strconv.Itoa(ev.Status)
			if ev.Status == 0 {
				status = "-"
			}
			if ev.Failed {
				if ev.ErrorCode != "" {
					status = status + " (" + ev.ErrorCode + ")"
				} else {
					status = status + " (failed)"
				}
			}
			tries := "-"
			if ev.Attempts > 0 {
				tries = strconv.Itoa(ev.Attempts)
			}
			tokens := "-"
			if ev.Tokens.Total != nil {
				tokens = strconv.FormatInt(*ev.Tokens.Total, 10)
			}
			why := ev.Why
			if ev.PinnedAccount != "" {
				why = "pinned"
			}
			row := []string{
				strconv.FormatUint(ev.Seq, 10),
				dash(ev.ID),
				ev.Timestamp.Local().Format(time.DateTime),
				dash(ev.Model),
				dash(accountShown(ev.Account, ev.AccountName)),
				dash(sourceShown(ev.KeyID, ev.Label, ev.Package)),
				status,
				tries,
				dash(why),
				fmt.Sprintf("%dms", ev.LatencyMS),
				millis(ev.TTFTMS),
				tokens,
				costShown(ev),
			}
			if devices {
				row = slices.Insert(row, 3, cmp.Or(ev.DeviceName, ev.Device, thisPluxy))
			}
			if retry {
				at := "-"
				if ev.RetryAt != nil {
					at = ev.RetryAt.Local().Format(time.DateTime)
				}
				row = append(row, at)
			}
			if failure {
				row = append(row, dash(ev.Error))
			}
			rows = append(rows, row)
		}
		x.table(rows)
	}
	trace := x.opts.requestTrace
	if trace == "" {
		return x.call(http.MethodGet, "/usage/events", q, nil, &r, show)
	}
	q.Set("trace", trace)
	if !q.Has("after") && !q.Has("before") {
		q.Set("before", "0")
	}
	body, err := x.client.Call(x.ctx, http.MethodGet, "/usage/events", q, nil, &r)
	if err != nil {
		return err
	}
	if r.Trace != trace || slices.ContainsFunc(r.Events, func(e usage.Event) bool { return e.ID != trace }) {
		return errors.New("this core did not filter by trace ID. Please update it to use --trace")
	}
	if x.json {
		return x.writeBody(body)
	}
	show()
	return nil
}

const usageExportPage = 1000

func refuseAmbiguousDevice(x *invocation) error {
	key := strings.TrimSpace(x.opts.device)
	if key == "" {
		return nil
	}
	var r management.DevicesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/devices", nil, nil, &r); err != nil {
		return err
	}
	var ids []string
	for _, d := range r.Devices {
		if d.ID == key {
			return nil
		}
		if strings.EqualFold(d.Name, key) {
			ids = append(ids, d.ID)
		}
	}
	if len(ids) > 1 {
		return usageError{fmt.Sprintf("%d devices are named %q: pass one of their core IDs with --device: %s", len(ids), key, strings.Join(ids, ", "))}
	}
	return nil
}

func usageFilterFlags(fs *flag.FlagSet, o *opts) {
	fs.StringVar(&o.since, "since", "", "from this time (RFC 3339) or this long ago (such as 24h or 7d)")
	fs.StringVar(&o.until, "until", "", "up to this time (RFC 3339)")
	fs.StringVar(&o.model, "model", "", "only this model")
	fs.StringVar(&o.account, "account", "", "only this account")
	fs.StringVar(&o.provider, "provider", "", "only this provider (extension)")
	fs.StringVar(&o.clientKey, "client-key", "", "only this client key ID")
	fs.StringVar(&o.device, "device", "", deviceFlagHelp)
	fs.StringVar(&o.failed, "failed", "", "which requests to keep, `true|false`: only failed ones (true) or only successful ones (false)")
	fs.StringVar(&o.errorCode, "error-code", "", "only requests that failed with this error code, such as rate_limit (separate several with commas)")
}

func addUsageFilterQuery(q url.Values, o opts) {
	for k, v := range map[string]string{
		"since":    o.since,
		"until":    o.until,
		"model":    o.model,
		"account":  o.account,
		"provider": o.provider,
		"key":      o.clientKey,
		"device":   o.device,
		"failed":   o.failed,

		"error_code": o.errorCode,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
}

var usageExportCommand = command{words: "usage export", routes: []string{"GET /usage/events", "GET /usage/export"},
	summary: "the recorded requests on standard output: as CSV, newest first, as the panel's Export writes them, or with --format jsonl every record core keeps, oldest first, for pluxy usage import",
	flags: func(fs *flag.FlagSet, o *opts) {
		usageFilterFlags(fs, o)
		fs.StringVar(&o.format, "format", "csv", "csv, or jsonl for every kept record as JSON lines")
	},
	run: func(x *invocation) error {
		if x.opts.format != "csv" && x.opts.format != "jsonl" {
			return usageError{fmt.Sprintf("--format %q must be csv or jsonl", x.opts.format)}
		}
		if x.opts.format == "csv" && x.json {
			return usageError{"usage export writes CSV; for the recorded requests as JSON use pluxy usage events --json, or --format jsonl"}
		}
		if err := refuseAmbiguousDevice(x); err != nil {
			return err
		}
		q := url.Values{}
		addUsageFilterQuery(q, x.opts)
		if x.opts.format == "jsonl" {
			return x.client.Stream(x.ctx, http.MethodGet, "/usage/export", q, x.stdout)
		}
		q.Set("limit", strconv.Itoa(usageExportPage))
		var events []usage.Event
		var after uint64
		lost, noted := false, false
		for {
			q.Set("after", strconv.FormatUint(after, 10))
			var r management.UsageEventsReply
			if _, err := x.client.Call(x.ctx, http.MethodGet, "/usage/events", q, nil, &r); err != nil {
				return err
			}
			if !r.Enabled && !noted {
				noted = true
				x.eprintf("usage is not recorded (usage.enabled is off)\n")
			}
			lost = lost || r.Lost
			events = append(events, r.Events...)
			if !r.More {
				break
			}
			if r.Next <= after {
				return errors.New("core's reply to GET /usage/events did not advance: the export stopped")
			}
			after = r.Next
		}
		if lost {
			x.eprintf("pluxy: some older requests are no longer available, so this export may not include them\n")
		}
		terminal := stdoutIsTerminal(x.stdout)
		eol := "\r\n"
		if terminal {
			eol = "\n"
		}
		var out bytes.Buffer
		writeCSVRow(&out, eol, "Time", "Model", "Provider", "Account", "Account name", "Client key", "Failed", "Status", "Latency", "Tokens", "Trace ID",
			"First token", "Cost (USD)", "Subscription at API prices (USD)")
		for i := len(events) - 1; i >= 0; i-- {
			e := events[i]
			status, tokens := "", ""
			if e.Status != 0 {
				status = strconv.Itoa(e.Status)
			}
			if e.Tokens.Total != nil {
				tokens = strconv.FormatInt(*e.Tokens.Total, 10)
			}
			ttft, cost, subscription := "", "", ""
			if e.TTFTMS != nil {
				ttft = strconv.FormatInt(*e.TTFTMS, 10)
			}
			if e.CostUSD != nil {
				if e.Subscription() {
					subscription = strconv.FormatFloat(*e.CostUSD, 'f', -1, 64)
				} else {
					cost = strconv.FormatFloat(*e.CostUSD, 'f', -1, 64)
				}
			}
			writeCSVRow(&out, eol, e.Timestamp.Format(time.RFC3339Nano), e.Model, e.Provider, e.Account, e.AccountName, e.KeyID,
				strconv.FormatBool(e.Failed), status, strconv.FormatInt(e.LatencyMS, 10), tokens, e.ID, ttft, cost, subscription)
		}
		if !terminal {
			_, err := x.stdout.Write(out.Bytes())
			return err
		}
		w := &escapeWriter{w: x.stdout}
		if _, err := w.Write(out.Bytes()); err != nil {
			return err
		}
		return w.flush()
	}}

func writeCSVRow(b *bytes.Buffer, eol string, fields ...string) {
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(csvField(f))
	}
	b.WriteString(eol)
}

func csvField(s string) string {
	if t := strings.TrimLeftFunc(s, isJSSpace); t != "" && strings.ContainsRune("=+-@", rune(t[0])) {
		s = "'" + s
	}
	if strings.ContainsAny(s, "\",\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

var usageImportCommand = command{words: "usage import", args: []string{"file"}, routes: []string{"POST /usage/import"},
	summary: "add the records of a pluxy usage export --format jsonl file (- reads standard input) to core's usage, skipping those it already has",
	run: func(x *invocation) error {
		in := x.stdin
		if x.args[0] != "-" {
			f, err := private.Open(x.args[0])
			if err != nil {
				return missingFile(err, x.args[0], "a file written by pluxy usage export --format jsonl")
			}
			defer f.Close()
			in = f
		}
		var total management.UsageImported
		var batch []usage.Event
		var batchLines []int
		send := func() error {
			if len(batch) == 0 {
				return nil
			}
			var r management.UsageImported
			if _, err := x.client.Call(x.ctx, http.MethodPost, "/usage/import", nil, management.UsageImport{Events: batch}, &r); err != nil {
				x.eprintf("pluxy: core refused the batch of lines %d to %d of %s (its record 1 is line %d); %d records were imported before it\n",
					batchLines[0], batchLines[len(batchLines)-1], x.args[0], batchLines[0], total.Imported)
				return err
			}
			batchLines = batchLines[:0]
			total.Imported += r.Imported
			total.Duplicates += r.Duplicates
			total.TooOld += r.TooOld
			batch = batch[:0]
			return nil
		}
		r := bufio.NewReaderSize(in, 64<<10)
		for line := 1; ; line++ {
			b, err := r.ReadBytes('\n')
			if t := bytes.TrimSpace(b); len(t) > 0 {
				var e usage.Event
				if jerr := json.Unmarshal(t, &e); jerr != nil {
					return usageError{fmt.Sprintf("%s line %d is not a usage record: %v", x.args[0], line, jerr)}
				}
				batch = append(batch, e)
				batchLines = append(batchLines, line)
				if len(batch) == usageImportBatch {
					if err := send(); err != nil {
						return err
					}
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
		}
		if err := send(); err != nil {
			return err
		}
		if x.json {
			b, err := json.Marshal(total)
			if err != nil {
				return err
			}
			return x.writeBody(b)
		}
		x.printf("records imported: %d; already there: %d; older than usage.keep_days, left out: %d\n", total.Imported, total.Duplicates, total.TooOld)
		return nil
	}}
