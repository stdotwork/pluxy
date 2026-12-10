package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"

	"github.com/stdotwork/pluxy/next/internal/quotastore"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	poolHistorySpan     = 30*24*time.Hour - 30*time.Minute
	poolHistoryStep     = 15 * time.Minute
	poolFiveHourWindow  = 5 * time.Hour
	poolWeeklyWindow    = 7 * 24 * time.Hour
	poolPlanEndsAt      = 1924992000
	poolWorkingFrom     = 8 * 3600
	poolWorkingTo       = 19 * 3600
	poolOffHoursWeight  = 0.15
	poolHistorySource   = "check"
	poolHistoryFileName = "quota-history.jsonl"
)

type poolGap struct{ from, to time.Duration }

var poolHistoryGaps = []poolGap{
	{from: 2*24*time.Hour + 3*time.Hour, to: 2 * 24 * time.Hour},
	{from: 9*24*time.Hour + 10*time.Hour, to: 9 * 24 * time.Hour},
}

type poolWindow struct {
	id, label string
	length    time.Duration
	used      float64
	resetsAt  int64
	peak      func(account string, end int64) float64
}

func workWeight(unix int64) float64 {
	day, in := unix/86400, float64(unix%86400)
	perDay := float64(poolWorkingTo-poolWorkingFrom) + poolOffHoursWeight*float64(86400-(poolWorkingTo-poolWorkingFrom))
	before := poolOffHoursWeight * math.Min(in, poolWorkingFrom)
	during := math.Min(math.Max(in-poolWorkingFrom, 0), float64(poolWorkingTo-poolWorkingFrom))
	after := poolOffHoursWeight * math.Max(in-poolWorkingTo, 0)
	return float64(day)*perDay + before + during + after
}

func unitRandom(parts ...any) float64 {
	h := fnv.New64a()
	b, _ := json.Marshal(parts)
	h.Write(b)
	return rand.New(rand.NewPCG(h.Sum64(), 1)).Float64()
}

func (w poolWindow) usedAt(account string, at, now int64) (value float64, resetsAt int64) {
	length := int64(w.length / time.Second)
	k := (w.resetsAt-at+length-1)/length - 1
	end := w.resetsAt - k*length
	start := end - length
	progress := workWeight(at) - workWeight(start)
	if end == w.resetsAt {
		value = w.used * progress / (workWeight(now) - workWeight(start))
	} else {
		value = w.peak(account, end) * progress / (workWeight(end) - workWeight(start))
	}
	return math.Round(math.Min(100, math.Max(0, value))*10) / 10, end
}

func poolFiveHourPeak(account string, end int64) float64 {
	work := (workWeight(end) - workWeight(end-int64(poolFiveHourWindow/time.Second))) / 3600
	return math.Min(100, work*(13+9*unitRandom(account, "five_hour", end)))
}

func poolWeeklyPeak(account string, end int64) float64 {
	return 45 + 50*unitRandom(account, "weekly", end)
}

func poolQuotaWindows(a poolAccount, now time.Time) []poolWindow {
	settings := demoSettings(now, a.settings)
	number := func(key string, fallback float64) float64 {
		switch v := settings[key].(type) {
		case float64:
			return v
		case int:
			return float64(v)
		case int64:
			return float64(v)
		}
		return fallback
	}
	_, hasFive := settings["five_hour_percent"]
	exhausted := number("exhausted_until", 0)
	if !hasFive && exhausted == 0 {
		return nil
	}
	five := poolWindow{id: "five_hour", label: "5-hour limit", length: poolFiveHourWindow, used: number("five_hour_percent", 0),
		resetsAt: int64(number("five_hour_resets_at", 0)), peak: poolFiveHourPeak}
	weekly := poolWindow{id: "weekly", label: "Weekly limit", length: poolWeeklyWindow, used: number("weekly_percent", 7),
		resetsAt: int64(number("weekly_resets_at", 0)), peak: poolWeeklyPeak}
	if exhausted > 0 {
		five.used, five.resetsAt = 100, int64(exhausted)
	}
	return []poolWindow{five, weekly}
}

func poolQuotaReadings(now time.Time) []quotastore.Reading {
	now = now.Truncate(time.Second)
	var out []quotastore.Reading
	for _, a := range poolAccounts(now) {
		windows := poolQuotaWindows(a, now)
		if windows == nil {
			continue
		}
		for back := time.Duration(0); back <= poolHistorySpan; back += poolHistoryStep {
			if inPoolGap(poolHistoryGaps, back) {
				continue
			}
			at := now.Add(-back)
			q := &protocol.Quota{Plan: a.plan, PlanEndsAt: poolPlanEndsAt}
			for _, w := range windows {
				value, resetsAt := w.usedAt(a.id, at.Unix(), now.Unix())
				q.Limits = append(q.Limits, protocol.QuotaLimit{ID: w.id, Label: w.label, UsedPercent: &value, ResetsAt: resetsAt, WindowSeconds: int64(w.length / time.Second)})
			}
			out = append(out, quotastore.Reading{Account: a.id, At: at, Checked: at, Source: poolHistorySource, Quota: q})
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func inPoolGap(gaps []poolGap, back time.Duration) bool {
	for _, g := range gaps {
		if back > g.to && back < g.from {
			return true
		}
	}
	return false
}

func appendPoolQuotaHistory(dir string, setup *demoSetup) error {
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	for _, r := range poolQuotaReadings(setup.now) {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(state, poolHistoryFileName), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data.Bytes())
	return errors.Join(err, f.Close())
}
