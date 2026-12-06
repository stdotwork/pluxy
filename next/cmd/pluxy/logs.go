package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/management"
)

var stdoutIsTerminal = func(w io.Writer) bool {
	r, ok := w.(io.Reader)
	return ok && isInteractive(r)
}

var stderrIsTerminal = func(w io.Writer) bool {
	r, ok := w.(io.Reader)
	return ok && isInteractive(r)
}

var logsErrorsCommand = command{words: "logs errors", args: []string{"name"}, optional: true,
	routes:  []string{"GET /request-error-logs", "GET /request-error-logs/{name}"},
	summary: "the error logs, or one error log's text",
	run: func(x *invocation) error {
		if len(x.args) == 1 {
			return x.logFile("/request-error-logs/" + url.PathEscape(x.args[0]))
		}
		var r management.ErrorLogsReply
		return x.call(http.MethodGet, "/request-error-logs", nil, nil, &r, func() {
			if len(r.Files) == 0 {
				x.printf("no error logs\n")
				return
			}
			rows := [][]string{{"NAME", "BYTES", "MODIFIED"}}
			for _, f := range r.Files {
				rows = append(rows, []string{f.Name, strconv.FormatInt(f.Size, 10), time.Unix(f.Modified, 0).Local().Format(time.DateTime)})
			}
			x.table(rows)
		})
	}}

var logsRequestCommand = command{words: "logs request", args: []string{"id"},
	routes:  []string{"GET /request-log-by-id/{id}"},
	summary: "the request log of the request with a trace ID",
	run: func(x *invocation) error {
		err := x.logFile("/request-log-by-id/" + url.PathEscape(x.args[0]))
		return x.explainNoRequestLog(err)
	}}

func (x *invocation) explainNoRequestLog(err error) error {
	var ae *management.APIError
	if err == nil || x.json || !errors.As(err, &ae) || ae.Status != http.StatusNotFound || ae.Code != "not_found" {
		return err
	}
	var s management.Settings
	if _, serr := x.client.Call(x.ctx, http.MethodGet, "/settings", nil, nil, &s); serr != nil || s.Observability.Logs.RequestLog {
		return withNextStep{err, "pluxy requests shows the trace IDs of the requests being served, and pluxy usage export those of finished ones"}
	}
	named := *ae
	named.Message += `; request logging is off, so only requests that failed are logged. Set "logs": {"request_log": true} in core's config file, run pluxy reload, then send the request again`
	return &named
}

var logsClearCommand = command{words: "logs clear", routes: []string{"DELETE /logs"},
	summary: "empty main.log and delete its rotated files; request logs and error logs stay",
	run: func(x *invocation) error {
		var r management.LogsCleared
		return x.call(http.MethodDelete, "/logs", nil, nil, &r, func() {
			rotated := fmt.Sprintf("%d rotated log files deleted", r.Removed)
			if r.Removed == 1 {
				rotated = "1 rotated log file deleted"
			}
			x.printf("logs cleared: main.log emptied, %s; request logs and error logs are kept\n", rotated)
		})
	}}

func (x *invocation) logFile(path string) error {
	if x.json {
		return x.call(http.MethodGet, path, url.Values{"format": {"json"}}, nil, nil, nil)
	}
	if !stdoutIsTerminal(x.stdout) {
		return x.client.Stream(x.ctx, http.MethodGet, path, nil, x.stdout)
	}
	w := &escapeWriter{w: x.stdout}
	err := x.client.Stream(x.ctx, http.MethodGet, path, nil, w)
	if ferr := w.flush(); err == nil {
		err = ferr
	}
	return err
}

// a logged escape sequence cannot move the cursor, retitle the window or rewrite what is shown;
// the C1 controls, which some terminals act on
type escapeWriter struct {
	w                io.Writer
	hold             []byte
	escapeWhitespace bool
	live             bool
}

const maxCSIParams = 32

type csiMatch int

const (
	csiNo csiMatch = iota
	csiPartial
	csiKept
)

func csiAt(b []byte) (int, csiMatch) {
	if len(b) < 2 {
		return 0, csiPartial
	}
	if b[1] != '[' {
		return 0, csiNo
	}
	semicolon := false
	for i := 2; i < len(b) && i < 2+maxCSIParams+1; i++ {
		switch c := b[i]; {
		case c >= '0' && c <= '9':
		case c == ';':
			semicolon = true
		case c == 'm' || (c == 'K' && !semicolon):
			return i + 1, csiKept
		default:
			return 0, csiNo
		}
	}
	if len(b) <= 2+maxCSIParams {
		return 0, csiPartial
	}
	return 0, csiNo
}

// With the vertical tab and form feed escapeWriter always escapes, that covers every byte
// text/tabwriter acts on.
func escapeTableCell(s string) string {
	var b bytes.Buffer
	w := &escapeWriter{w: &b, escapeWhitespace: true}
	_, _ = io.WriteString(w, s)
	_ = w.flush()
	return b.String()
}

func (e *escapeWriter) Write(p []byte) (int, error) {
	data := append(e.hold, p...)
	e.hold = nil
	var out bytes.Buffer
	for i := 0; i < len(data); {
		b := data[i]
		switch {
		case (!e.escapeWhitespace && (b == '\n' || b == '\t' || (e.live && b == '\r'))) || (b >= 0x20 && b < 0x7f):
			out.WriteByte(b)
			i++
		case e.live && b == 0x1b:
			n, m := csiAt(data[i:])
			switch m {
			case csiKept:
				out.Write(data[i : i+n])
				i += n
			case csiPartial:
				e.hold = append([]byte(nil), data[i:]...)
				i = len(data)
			default:
				out.WriteString(`\x1b`)
				i++
			}
		case b < utf8.RuneSelf:
			fmt.Fprintf(&out, `\x%02x`, b)
			i++
		case !utf8.FullRune(data[i:]):
			e.hold = append([]byte(nil), data[i:]...)
			i = len(data)
		default:
			r, size := utf8.DecodeRune(data[i:])
			switch {
			case r == utf8.RuneError && size == 1:
				fmt.Fprintf(&out, `\x%02x`, b)
			case (r >= 0x80 && r <= 0x9f) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029':
				if r <= 0xffff {
					fmt.Fprintf(&out, `\u%04x`, r)
				} else {
					fmt.Fprintf(&out, `\U%08x`, r)
				}
			default:
				out.Write(data[i : i+size])
			}
			i += size
		}
	}
	if _, err := e.w.Write(out.Bytes()); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (e *escapeWriter) flush() error {
	var out strings.Builder
	if e.live && len(e.hold) > 0 && e.hold[0] == 0x1b {
		out.WriteString(`\x1b`)
		out.Write(e.hold[1:])
		e.hold = nil
	}
	for _, b := range e.hold {
		fmt.Fprintf(&out, `\x%02x`, b)
	}
	e.hold = nil
	_, err := io.WriteString(e.w, out.String())
	return err
}

const usageExportPage = 1000

func usageFilterFlags(fs *flag.FlagSet, o *opts) {
	fs.StringVar(&o.since, "since", "", "from this time (RFC 3339) or this long ago (such as 24h or 7d)")
	fs.StringVar(&o.until, "until", "", "up to this time (RFC 3339)")
	fs.StringVar(&o.model, "model", "", "only this model")
	fs.StringVar(&o.account, "account", "", "only this account")
	fs.StringVar(&o.provider, "provider", "", "only this provider (extension)")
	fs.StringVar(&o.clientKey, "client-key", "", "only this client key ID")
	fs.StringVar(&o.failed, "failed", "", "which requests to keep, `true|false`: only failed ones (true) or only successful ones (false)")
}

func addUsageFilterQuery(q url.Values, o opts) {
	for k, v := range map[string]string{
		"since":    o.since,
		"until":    o.until,
		"model":    o.model,
		"account":  o.account,
		"provider": o.provider,
		"key":      o.clientKey,
		"failed":   o.failed,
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
		switch x.opts.format {
		case "jsonl":
			q := url.Values{}
			addUsageFilterQuery(q, x.opts)
			return x.client.Stream(x.ctx, http.MethodGet, "/usage/export", q, x.stdout)
		case "csv":
		default:
			return usageError{fmt.Sprintf("--format %q must be csv or jsonl", x.opts.format)}
		}
		if x.json {
			return usageError{"usage export writes CSV; for the recorded requests as JSON use pluxy usage events --json, or --format jsonl"}
		}
		q := url.Values{"limit": {strconv.Itoa(usageExportPage)}}
		addUsageFilterQuery(q, x.opts)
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
				x.eprintf("usage is not recorded (usage-statistics-enabled is off)\n")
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

const usageImportBatch = 500

var usageImportCommand = command{words: "usage import", args: []string{"file"}, routes: []string{"POST /usage/import"},
	summary: "add the records of a pluxy usage export --format jsonl file (- reads standard input) to core's usage, skipping those it already has",
	run: func(x *invocation) error {
		in := x.stdin
		if x.args[0] != "-" {
			f, err := os.Open(x.args[0])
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
