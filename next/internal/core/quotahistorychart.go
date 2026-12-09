package core

import (
	"cmp"
	"math"
	"time"

	"github.com/stdotwork/pluxy/next/internal/quotastore"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const quotaHistorySpan = 30 * 24 * time.Hour

type historyTier struct {
	youngerThan time.Duration
	width       int64
}

var historyTiers = []historyTier{
	{youngerThan: 24 * time.Hour, width: 12 * 60},
	{youngerThan: 7 * 24 * time.Hour, width: 2 * 60 * 60},
	{width: 12 * 60 * 60},
}

type historyBucket struct {
	tier  int
	index int64
}

type historyPoint struct {
	reading int
	value   float64
}

func (c *Core) quotaHistoryPiece(account string, now time.Time) (protocol.Chart, *llm.Error) {
	var readings []quotastore.Reading
	if c.quotas != nil {
		var err error
		if readings, err = c.quotas.History(account, now.Add(-quotaHistorySpan), time.Time{}, 0); err != nil {
			return protocol.Chart{}, &llm.Error{Code: llm.CodeInternal, Message: pieceText(err.Error(), protocol.MaxPieceDetail)}
		}
	}
	return quotaHistoryChart(readings, now), nil
}

const noReadingsLabel = "Used"

func quotaHistoryChart(readings []quotastore.Reading, now time.Time) protocol.Chart {
	chart := protocol.Chart{Kind: protocol.ChartLine, Unit: "%"}
	if len(readings) > 0 {
		chart.Series = limitSeries(readings, now)
	}
	if len(chart.Series) == 0 {
		chart.Series = []protocol.ChartSeries{{Label: noReadingsLabel, Points: [][2]float64{}}}
	}
	return chart
}

func limitSeries(readings []quotastore.Reading, now time.Time) []protocol.ChartSeries {
	var series []protocol.ChartSeries
	newest := len(readings) - 1
	seen := map[string]bool{}
	for _, l := range readings[newest].Quota.Limits {
		if len(series) == protocol.MaxChartSeries {
			break
		}
		label := pieceText(cmp.Or(l.Label, l.ID), protocol.MaxPieceLabel)
		if _, ok := usedPercent(l); !ok || l.ID == "" || label == "" || seen[l.ID] {
			continue
		}
		seen[l.ID] = true
		series = append(series, protocol.ChartSeries{Label: label, Points: limitHistory(readings, l.ID, now)})
	}
	return series
}

func limitHistory(readings []quotastore.Reading, id string, now time.Time) [][2]float64 {
	var kept []historyPoint
	var lo, hi historyPoint
	var open historyBucket
	inBucket := false
	flush := func() {
		if !inBucket {
			return
		}
		if lo.reading == hi.reading {
			kept = append(kept, lo)
		} else if lo.reading < hi.reading {
			kept = append(kept, lo, hi)
		} else {
			kept = append(kept, hi, lo)
		}
	}
	for i, r := range readings {
		v, ok := limitPercent(r, id)
		if !ok {
			continue
		}
		b := bucketOf(r.At, now)
		p := historyPoint{reading: i, value: v}
		if !inBucket || b != open {
			flush()
			open, lo, hi, inBucket = b, p, p, true
			continue
		}
		if v < lo.value {
			lo = p
		}
		if v > hi.value {
			hi = p
		}
	}
	flush()
	newest := len(readings) - 1
	if last, ok := limitPercent(readings[newest], id); ok && (len(kept) == 0 || kept[len(kept)-1].reading != newest) {
		kept = append(kept, historyPoint{reading: newest, value: last})
	}
	points := make([][2]float64, len(kept))
	for i, p := range kept {
		points[i] = [2]float64{float64(readings[p.reading].At.Unix()), p.value}
	}
	return points
}

func limitPercent(r quotastore.Reading, id string) (float64, bool) {
	for _, l := range r.Quota.Limits {
		if l.ID != id {
			continue
		}
		v, ok := usedPercent(l)
		if !ok {
			return 0, false
		}
		return math.Min(100, math.Max(0, v)), true
	}
	return 0, false
}

func bucketOf(at, now time.Time) historyBucket {
	age := now.Sub(at)
	tier := 0
	for tier < len(historyTiers)-1 && age >= historyTiers[tier].youngerThan {
		tier++
	}
	return historyBucket{tier: tier, index: at.Unix() / historyTiers[tier].width}
}
