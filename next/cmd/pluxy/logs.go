package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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

var logsErrorsCommand = command{words: "log errors", aliases: []string{"logs errors"}, args: []string{"name"}, optional: true,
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

var logsRequestCommand = command{words: "log request", aliases: []string{"logs request"}, args: []string{"id"},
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
		return withNextStep{err, "pluxy request list shows the trace IDs of the requests being served, and pluxy usage export those of finished ones"}
	}
	named := *ae
	named.Message += `; request logging is off, so only requests that failed are logged. Set "logs": {"request_log": true} in core's config file, run pluxy reload, then send the request again`
	return &named
}

var logsClearCommand = command{words: "log clear", aliases: []string{"logs clear"}, routes: []string{"DELETE /logs"},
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

const usageImportBatch = 500

func runLogLines(x *invocation) error {
	if x.opts.limit < 0 {
		return usageError{"--limit must be 0 or greater (0 uses core's default of 1000)"}
	}
	q := url.Values{}
	if x.opts.after != "" {
		q.Set("after", x.opts.after)
	}
	if x.opts.limit > 0 {
		q.Set("limit", strconv.Itoa(x.opts.limit))
	}
	var l management.LogLines
	return x.call(http.MethodGet, "/logs", q, nil, &l, func() {
		if !stdoutIsTerminal(x.stdout) {
			for _, line := range l.Lines {
				x.printf("%s\n", line)
			}
			return
		}
		w := &escapeWriter{w: x.stdout}
		for _, line := range l.Lines {
			fmt.Fprintf(w, "%s\n", line)
		}
		_ = w.flush()
	})
}
