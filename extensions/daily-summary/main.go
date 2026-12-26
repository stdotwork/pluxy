package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func main() {
	if err := sdk.ServePackage(sdk.Extension{Pieces: map[string]sdk.PieceHandler{"daily-summary": today}}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type totals struct {
	requests, failed, reported int
	tokens                     int64
}
type summary map[string]totals

func today(ctx context.Context, _ *sdk.PieceCall) (protocol.PieceData, error) {
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	s := summary{}
	err := sdk.HostFrom(ctx).WalkUsage(ctx, protocol.UsageQuery{Since: start.Format(time.RFC3339), Until: now.Format(time.RFC3339Nano)}, s.add)
	if err != nil {
		return nil, err
	}
	return s.list(start), nil
}

func (s summary) add(e protocol.UsageRecord) {
	t := s[e.Model]
	t.requests++
	if e.Failed {
		t.failed++
	}
	if n := e.Tokens.Total; n != nil {
		t.tokens += *n
		t.reported++
	}
	s[e.Model] = t
}

func (s summary) list(start time.Time) protocol.List {
	names := slices.SortedFunc(maps.Keys(s), func(a, b string) int { return cmp.Or(cmp.Compare(s[b].requests, s[a].requests), strings.Compare(a, b)) })
	list := protocol.List{}
	if len(names) == 0 {
		list.Items = []protocol.ListItem{{Title: "No requests recorded today", Href: "#/usage"}}
	}
	for _, name := range names[:min(5, len(names))] {
		t := s[name]
		title := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, name)))
		if len(title) > protocol.MaxPieceLabel {
			title = append(title[:protocol.MaxPieceLabel-1], '…')
		}
		item := protocol.ListItem{Title: cmp.Or(string(title), "Unknown model"), Badge: fmt.Sprintf("%d requests", t.requests), Detail: fmt.Sprintf("%d failed", t.failed), Href: "#/requests"}
		if t.requests == 1 {
			item.Badge = "1 request"
		}
		q := url.Values{"since": {start.Format(time.RFC3339)}, "model": {name}}
		if t.failed > 0 {
			item.Tone = protocol.ToneWarn
			q.Set("failed", "1")
		}
		if href := "#/requests?" + q.Encode(); name != "" && len(href) <= protocol.MaxPieceHref {
			item.Href = href
		}
		if t.reported > 0 {
			item.Detail += fmt.Sprintf(" · %d reported tokens", t.tokens)
		}
		list.Items = append(list.Items, item)
	}
	return list
}
