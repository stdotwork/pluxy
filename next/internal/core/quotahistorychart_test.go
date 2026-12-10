package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/quotastore"
	"github.com/stdotwork/pluxy/next/protocol"
)

const historyManifest = `{"manifest_version": 2, "id": "acme/history", "version": "1.0.0", "title": "Acme history", "summary": "Shows history.",
	"contributes": {"pieces": [
		{"slot": "account.detail", "id": "history", "title": "Quota history", "shape": "chart", "source": "quota.history"}]}}`

var historyNow = time.Unix(41667*12*3600, 0)

func pct(v float64) protocol.QuotaLimit {
	return protocol.QuotaLimit{UsedPercent: &v}
}

func limit(id, label string, v float64) protocol.QuotaLimit {
	l := pct(v)
	l.ID, l.Label = id, label
	return l
}

func reading(ago time.Duration, limits ...protocol.QuotaLimit) quotastore.Reading {
	return quotastore.Reading{Account: "a", At: historyNow.Add(-ago), Source: "test", Quota: &protocol.Quota{Limits: limits}}
}

func five(ago time.Duration, v float64) quotastore.Reading {
	return reading(ago, limit("five_hour", "5 hours", v))
}

func at(ago time.Duration, v float64) [2]float64 {
	return [2]float64{float64(historyNow.Add(-ago).Unix()), v}
}

func wantPoints(t *testing.T, got protocol.ChartSeries, want ...[2]float64) {
	t.Helper()
	if !reflect.DeepEqual(got.Points, want) {
		t.Errorf("%s has points %v, want %v", got.Label, got.Points, want)
	}
}

func TestQuotaHistoryKeepsTheLowestAndHighestOfEachRecentSlot(t *testing.T) {
	chart := quotaHistoryChart([]quotastore.Reading{
		five(35*time.Minute, 20),
		five(33*time.Minute, 10),
		five(30*time.Minute, 40),
		five(26*time.Minute, 25),
		five(23*time.Minute, 30),
		five(2*time.Minute, 35),
	}, historyNow)
	if chart.Kind != protocol.ChartLine || chart.Unit != "%" || len(chart.Series) != 1 || chart.Series[0].Label != "5 hours" {
		t.Fatalf("chart = %+v", chart)
	}
	wantPoints(t, chart.Series[0], at(33*time.Minute, 10), at(30*time.Minute, 40), at(23*time.Minute, 30), at(2*time.Minute, 35))
}

func TestQuotaHistorySlotsGrowWithAge(t *testing.T) {
	chart := quotaHistoryChart([]quotastore.Reading{
		five(10*24*time.Hour+5*time.Hour, 50),
		five(10*24*time.Hour+3*time.Hour, 5),
		five(10*24*time.Hour+time.Hour, 60),
		five(3*24*time.Hour+180*time.Minute, 11),
		five(3*24*time.Hour+170*time.Minute, 15),
		five(3*24*time.Hour+150*time.Minute, 12),
		five(3*24*time.Hour+60*time.Minute, 13),
		five(3*24*time.Hour+50*time.Minute, 14),
		five(3*24*time.Hour+40*time.Minute, 13.5),
		five(20*time.Hour+30*time.Minute, 21),
		five(20*time.Hour+10*time.Minute, 22),
		five(5*time.Minute, 23),
	}, historyNow)
	wantPoints(t, chart.Series[0],
		at(10*24*time.Hour+3*time.Hour, 5), at(10*24*time.Hour+time.Hour, 60),
		at(3*24*time.Hour+180*time.Minute, 11), at(3*24*time.Hour+170*time.Minute, 15),
		at(3*24*time.Hour+60*time.Minute, 13), at(3*24*time.Hour+50*time.Minute, 14),
		at(20*time.Hour+30*time.Minute, 21),
		at(20*time.Hour+10*time.Minute, 22),
		at(5*time.Minute, 23),
	)
}

func TestQuotaHistoryEndsWithTheNewestReading(t *testing.T) {
	chart := quotaHistoryChart([]quotastore.Reading{
		five(40*time.Minute, 10),
		five(36*time.Minute, 20),
		five(35*time.Minute, 80),
		five(30*time.Minute, 50),
	}, historyNow)
	wantPoints(t, chart.Series[0], at(40*time.Minute, 10), at(36*time.Minute, 20), at(35*time.Minute, 80), at(30*time.Minute, 50))
}

func TestQuotaHistoryKeepsOnePointForAConstantSlot(t *testing.T) {
	chart := quotaHistoryChart([]quotastore.Reading{five(8*time.Minute, 30), five(5*time.Minute, 30), five(1*time.Minute, 30)}, historyNow)
	wantPoints(t, chart.Series[0], at(8*time.Minute, 30), at(1*time.Minute, 30))
}

func TestQuotaHistorySeriesFollowTheNewestReading(t *testing.T) {
	used, total := 25.0, 100.0
	byUsed := protocol.QuotaLimit{ID: "credits", Used: &used, Limit: &total}
	chart := quotaHistoryChart([]quotastore.Reading{
		reading(2*time.Hour, limit("weekly", "Weekly", 10), limit("old", "Gone", 99), limit("five_hour", "", 20)),
		reading(time.Hour, limit("five_hour", "5 hours", 30), limit("weekly", "Weekly", 12)),
		reading(0,
			protocol.QuotaLimit{ID: "unlimited", Label: "Unlimited", Unlimited: true},
			limit("weekly", "Weekly", 14), limit("five_hour", "5 hours", 140),
			limit("weekly", "Weekly again", 50), limit("", "No ID", 5), byUsed,
			limit("sonnet", "Sonnet", 1), limit("opus", "Opus", 2),
		),
	}, historyNow)
	var labels []string
	for _, s := range chart.Series {
		labels = append(labels, s.Label)
	}
	if want := []string{"Weekly", "5 hours", "credits", "Sonnet"}; !slices.Equal(labels, want) {
		t.Fatalf("series = %v, want %v: the newest reading's limits with a percent, in its order, four at most", labels, want)
	}
	wantPoints(t, chart.Series[0], at(2*time.Hour, 10), at(time.Hour, 12), at(0, 14))
	wantPoints(t, chart.Series[1], at(2*time.Hour, 20), at(time.Hour, 30), at(0, 100))
	wantPoints(t, chart.Series[2], at(0, 25))
	wantPoints(t, chart.Series[3], at(0, 1))
}

func TestQuotaHistoryHoldsValuesBetweenZeroAndAHundred(t *testing.T) {
	chart := quotaHistoryChart([]quotastore.Reading{five(time.Hour, -5), five(0, 130)}, historyNow)
	wantPoints(t, chart.Series[0], at(time.Hour, 0), at(0, 100))
}

func TestQuotaHistoryWithNothingToDrawIsOneEmptySeries(t *testing.T) {
	for name, readings := range map[string][]quotastore.Reading{
		"no readings":     nil,
		"no percent":      {reading(0, protocol.QuotaLimit{ID: "unlimited", Label: "Unlimited", Unlimited: true})},
		"no limits":       {reading(time.Hour), reading(0)},
		"no label, no id": {reading(0, limit("", "", 5))},
	} {
		t.Run(name, func(t *testing.T) {
			chart := quotaHistoryChart(readings, historyNow)
			b, _ := json.Marshal(chart)
			if !strings.Contains(string(b), `"series":[{"label":"Used","points":[]}]`) || chart.Kind != protocol.ChartLine {
				t.Fatalf("chart is %s, want a line chart with one series and no points", b)
			}
			if err := protocol.CheckPiece(protocol.ShapeChart, b); err != nil {
				t.Errorf("CheckPiece(%s) = %v, want a chart the panel accepts", b, err)
			}
		})
	}
}

func TestQuotaHistoryOfAFullMonthStaysWithinTheChartLimit(t *testing.T) {
	var readings []quotastore.Reading
	for m := 30*24*60 - 1; m >= 0; m-- {
		ago := time.Duration(m)*time.Minute + 17*time.Second
		fiveHour := float64((m*7)%100) + 0.5
		weekly := float64((m / 60) % 100)
		readings = append(readings, reading(ago, limit("five_hour", "5 hours", fiveHour), limit("weekly", "Weekly", weekly)))
	}
	chart := quotaHistoryChart(readings, historyNow)
	if len(chart.Series) != 2 {
		t.Fatalf("%d series", len(chart.Series))
	}
	newest := readings[len(readings)-1].At.Unix()
	for _, s := range chart.Series {
		if len(s.Points) <= 100 || len(s.Points) > protocol.MaxChartPoints {
			t.Errorf("%s has %d points from %d readings, want over 100 and at most %d", s.Label, len(s.Points), len(readings), protocol.MaxChartPoints)
		}
		if !slices.IsSortedFunc(s.Points, func(a, b [2]float64) int { return int(a[0] - b[0]) }) {
			t.Errorf("%s: points are not in time order", s.Label)
		}
		if got := int64(s.Points[len(s.Points)-1][0]); got != newest {
			t.Errorf("%s ends at %d, want the newest reading at %d", s.Label, got, newest)
		}
	}
	data, err := json.Marshal(chart)
	if err != nil {
		t.Fatal(err)
	}
	if err := protocol.CheckPiece(protocol.ShapeChart, data); err != nil {
		t.Errorf("the chart is not a chart: %v", err)
	}
}

func TestQuotaHistoryPieceReadsTheLastThirtyDaysOfOneAccount(t *testing.T) {
	now := time.Now()
	r := startEchoCoreAfter(t, nil, func(configPath string) {
		write := func(account string, ago time.Duration, v float64) string {
			b, err := json.Marshal(quotastore.Reading{Account: account, At: now.Add(-ago), Source: "test",
				Quota: &protocol.Quota{Limits: []protocol.QuotaLimit{limit("five_hour", "5 hours", v)}}})
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		dir := StateDir(configPath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		lines := strings.Join([]string{
			write("a", 29*24*time.Hour, 11),
			write("b", 2*time.Hour, 99),
			write("a", 3*time.Hour, 22),
			write("a", 2*time.Hour, 33),
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, "quota-history.jsonl"), []byte(lines), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	installFolder(t, r.core, packageFolder(t, historyManifest), false)

	p := readOnePiece(t, r.core, "acme/history", "history", "account=a")
	chart := corePieceData[protocol.Chart](t, p)
	if p.Source != "quota.history" || p.Shape != "chart" || chart.Kind != "line" || chart.Unit != "%" || len(chart.Series) != 1 {
		t.Fatalf("the piece is %+v with chart %+v", p, chart)
	}
	var values []float64
	for _, pt := range chart.Series[0].Points {
		values = append(values, pt[1])
	}
	if want := []float64{11, 22, 33}; !slices.Equal(values, want) {
		t.Errorf("account a's values = %v, want %v from its own readings only", values, want)
	}
	viaSlot := readPiecesReply(t, r.core, "slot=account.detail&account=a").Pieces
	if len(viaSlot) != 1 || !reflect.DeepEqual(corePieceData[protocol.Chart](t, viaSlot[0]).Series[0].Points, chart.Series[0].Points) {
		t.Errorf("GET /pieces?slot=account.detail gives %+v, want the same chart", viaSlot)
	}
}

func TestQuotaHistoryPieceCountsThirtyDaysBackFromNow(t *testing.T) {
	now := time.Now()
	r := startEchoCoreAfter(t, nil, func(configPath string) {
		dir := StateDir(configPath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		var lines []string
		for ago, v := range map[time.Duration]float64{29 * 24 * time.Hour: 11, 5 * time.Hour: 55} {
			b, err := json.Marshal(quotastore.Reading{Account: "a", At: now.Add(-ago), Source: "test", Quota: &protocol.Quota{Limits: []protocol.QuotaLimit{limit("five_hour", "5 hours", v)}}})
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, string(b))
		}
		if err := os.WriteFile(filepath.Join(dir, "quota-history.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	for name, tc := range map[string]struct {
		later time.Duration
		want  []float64
	}{
		"now":                                {0, []float64{11, 55}},
		"ten days on":                        {10 * 24 * time.Hour, []float64{55}},
		"a clock set back before the newest": {-6 * time.Hour, []float64{11}},
	} {
		chart, le := r.core.quotaHistoryPiece("a", now.Add(tc.later))
		if le != nil || len(chart.Series) != 1 {
			t.Fatalf("%s: %+v, %v", name, chart, le)
		}
		var got []float64
		for _, pt := range chart.Series[0].Points {
			got = append(got, pt[1])
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: values %v, want %v", name, got, tc.want)
		}
	}
}

func TestQuotaHistoryPieceReportsAnUnreadableHistory(t *testing.T) {
	r := startEchoCoreAfter(t, nil, func(configPath string) {
		if err := os.MkdirAll(filepath.Join(StateDir(configPath), "quota-history.jsonl"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	installFolder(t, r.core, packageFolder(t, historyManifest), false)
	p := readOnePiece(t, r.core, "acme/history", "history", "account=a")
	if p.Error == nil || p.Error.Code != "internal" || !strings.Contains(p.Error.Message, "quota history") || p.Data != nil || p.Bad != "" {
		t.Errorf("the piece is %+v, want an internal error naming the quota history and no data", p)
	}
}

func TestQuotaHistoryPieceWithoutReadingsIsAnEmptyChart(t *testing.T) {
	r := startEchoCore(t, nil)
	c, le := r.core.quotaHistoryPiece("a", time.Now())
	if le != nil || len(c.Series) != 1 || len(c.Series[0].Points) != 0 {
		t.Fatalf("quotaHistoryPiece = %+v, %v, want one series with no points", c, le)
	}
}
