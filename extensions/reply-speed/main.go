package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func main() {
	if err := sdk.ServePackage(sdk.Extension{Pieces: map[string]sdk.PieceHandler{"reply-speed": speed}}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type hours map[int64][]int64

func speed(ctx context.Context, _ *sdk.PieceCall) (protocol.PieceData, error) {
	now := time.Now()
	h := hours{}
	err := sdk.HostFrom(ctx).WalkUsage(ctx, protocol.UsageQuery{Since: now.Add(-24 * time.Hour).Format(time.RFC3339Nano), Until: now.Format(time.RFC3339Nano)}, h.add)
	if err != nil {
		return nil, err
	}
	return h.chart(), nil
}

func (h hours) add(e protocol.UsageRecord) {
	if e.Failed || e.TTFTMS == nil || *e.TTFTMS < 0 {
		return
	}
	hour := e.Timestamp.Truncate(time.Hour).Unix()
	h[hour] = append(h[hour], *e.TTFTMS)
}

func (h hours) chart() protocol.Chart {
	median := protocol.ChartSeries{Label: "Median", Points: [][2]float64{}}
	slow := protocol.ChartSeries{Label: "95th percentile", Points: [][2]float64{}}
	for _, hour := range slices.Sorted(maps.Keys(h)) {
		values := h[hour]
		slices.Sort(values)
		n := len(values)
		mid := (float64(values[(n-1)/2]) + float64(values[n/2])) / 2
		median.Points = append(median.Points, [2]float64{float64(hour), mid})
		slow.Points = append(slow.Points, [2]float64{float64(hour), float64(values[n-1-n/20])})
	}
	return protocol.Chart{Kind: protocol.ChartLine, Unit: "ms", Series: []protocol.ChartSeries{median, slow}}
}
