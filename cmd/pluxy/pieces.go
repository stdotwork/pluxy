package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var piecesCommand = command{
	words:   "pieces",
	args:    []string{"slot"},
	routes:  []string{"GET /pieces"},
	summary: "pieces that extensions contribute to a UI slot, and suggested packages for it",
	flags: func(fs *flag.FlagSet, o *opts) {
		fs.StringVar(&o.account, "account", "", "the account ID for the account.detail slot")
		fs.StringVar(&o.requestTrace, "request", "", "the request trace ID for the request.detail slot")
		fs.StringVar(&o.pkg, "package", "", "only pieces from this package (publisher/name)")
	},
	run: runPieces,
}

func runPieces(x *invocation) error {
	q := url.Values{"slot": {x.args[0]}}
	if x.opts.account != "" {
		q.Set("account", x.opts.account)
	}
	if x.opts.requestTrace != "" {
		q.Set("request", x.opts.requestTrace)
	}
	if x.opts.pkg != "" {
		q.Set("package", x.opts.pkg)
	}
	var r management.PiecesReply
	return x.call(http.MethodGet, "/pieces", q, nil, &r, func() { printPieces(x, r) })
}

func printPieces(x *invocation, r management.PiecesReply) {
	if len(r.Pieces) == 0 && len(r.Suggestions) == 0 {
		x.printf("no pieces for %s\n", x.cell(r.Slot))
	}
	if len(r.Pieces) > 0 {
		rows := [][]string{{"PACKAGE", "PIECE", "TITLE", "SHAPE", "VALUE"}}
		for _, p := range r.Pieces {
			rows = append(rows, []string{p.Package, p.ID, dash(p.Title), p.Shape, pieceValue(p)})
		}
		x.table(rows)
	}
	if len(r.Suggestions) > 0 {
		if len(r.Pieces) > 0 {
			x.printf("\n")
		}
		x.printf("suggested packages:\n")
		rows := [][]string{{"PACKAGE", "VERSION", "TITLE", "SUMMARY"}}
		for _, s := range r.Suggestions {
			rows = append(rows, []string{s.ID, dash(s.Version), dash(s.Title), dash(s.Summary)})
		}
		x.table(rows)
		if r.More > 0 {
			x.printf("and %d more\n", r.More)
		}
	}
	if r.SuggestionsError != "" {
		x.eprintf("suggestions could not be read: %s\n", x.errCell(r.SuggestionsError))
	}
}

func pieceValue(p management.Piece) string {
	if p.Bad != "" {
		return "bad: " + p.Bad
	}
	if p.Error != nil && len(p.Data) == 0 {
		return "error: " + cmpOr(p.Error.Message, p.Error.Code)
	}
	text := pieceDataSummary(p.Shape, p.Data)
	if p.Source == "quota.pool" && text != "-" {
		text = "Average usage by account and next reset · " + text
	}
	if p.Stale {
		if p.Error != nil {
			text += " (stale: " + cmpOr(p.Error.Message, p.Error.Code) + ")"
		} else {
			text += " (stale)"
		}
	}
	return text
}

func pieceDataSummary(shape string, data json.RawMessage) string {
	if len(data) == 0 {
		return "-"
	}
	switch shape {
	case protocol.ShapeStat:
		var s protocol.Stat
		if json.Unmarshal(data, &s) != nil {
			return "-"
		}
		out := comma(s.Value)
		if s.Unit != "" {
			out += " " + s.Unit
		}
		if s.Label != "" {
			out += " " + s.Label
		}
		if s.Delta != nil {
			sign := ""
			if *s.Delta > 0 {
				sign = "+"
			}
			out += fmt.Sprintf(" (%s%s)", sign, comma(*s.Delta))
		}
		return out
	case protocol.ShapeMeters:
		var m protocol.Meters
		if json.Unmarshal(data, &m) != nil || len(m.Items) == 0 {
			return "-"
		}
		parts := make([]string, 0, len(m.Items))
		for _, it := range m.Items {
			parts = append(parts, meterSummary(it))
		}
		return strings.Join(parts, ", ")
	case protocol.ShapeList:
		var l protocol.List
		if json.Unmarshal(data, &l) != nil || len(l.Items) == 0 {
			return "-"
		}
		head := l.Items[0].Title
		if l.Items[0].Badge != "" {
			head += " [" + l.Items[0].Badge + "]"
		}
		if len(l.Items) == 1 {
			return head
		}
		return fmt.Sprintf("%d items: %s", len(l.Items), head)
	case protocol.ShapeChart:
		var c protocol.Chart
		if json.Unmarshal(data, &c) != nil || len(c.Series) == 0 {
			return "-"
		}
		parts := make([]string, 0, len(c.Series))
		for _, s := range c.Series {
			parts = append(parts, fmt.Sprintf("%s (%d pts)", s.Label, len(s.Points)))
		}
		return c.Kind + ": " + strings.Join(parts, ", ")
	case protocol.ShapeAnnotations:
		var a protocol.Annotations
		if json.Unmarshal(data, &a) != nil || len(a.Items) == 0 {
			return "-"
		}
		parts := make([]string, 0, len(a.Items))
		for _, it := range a.Items {
			parts = append(parts, it.Label+"="+it.Value)
		}
		return strings.Join(parts, ", ")
	}
	return "-"
}

func meterSummary(m protocol.Meter) string {
	val := ""
	switch {
	case m.UsedPercent != nil:
		val = fmt.Sprintf("%d%% used", int(math.Round(*m.UsedPercent)))
	case m.Used != nil && m.Limit != nil:
		val = comma(*m.Used) + "/" + comma(*m.Limit)
		if m.Unit != "" {
			val += " " + m.Unit
		}
	}
	out := m.Label
	if val != "" {
		out += " " + val
	}
	if m.ResetsAt > 0 {
		out += " (resets in " + humanSpan(time.Until(time.Unix(m.ResetsAt, 0))) + ")"
	}
	return out
}
