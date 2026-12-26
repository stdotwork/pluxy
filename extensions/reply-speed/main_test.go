package main

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestHourlyDistribution(t *testing.T) {
	h := hours{}
	at := time.Unix(7200, 0)
	h.add(protocol.UsageRecord{Timestamp: at})
	h.add(protocol.UsageRecord{Timestamp: at, Failed: true, TTFTMS: new(int64(99))})
	if len(h) != 0 {
		t.Fatal(h)
	}
	for n := 20; n >= 1; n-- {
		h.add(protocol.UsageRecord{Timestamp: at, TTFTMS: new(int64(n))})
	}
	h.add(protocol.UsageRecord{Timestamp: at.Add(-time.Second), TTFTMS: new(int64(0))})
	c := h.chart()
	if len(c.Series[0].Points) != 2 || c.Series[0].Points[0] != [2]float64{3600, 0} || c.Series[0].Points[1][1] != 10.5 || c.Series[1].Points[1][1] != 19 {
		t.Fatal(c)
	}
}
