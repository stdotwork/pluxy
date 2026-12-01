package server

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestNoMeterRunsWhenUsageIsOffAndNoOneListens(t *testing.T) {
	listening := false
	var told []usage.Event
	g := &Generation{Config: &Config{}, Finished: func(e usage.Event) { told = append(told, e) }, Listening: func() bool { return listening }}
	r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	if m := g.newMeter(r, time.Now(), llm.Request{Model: "m"}, ""); m != nil {
		t.Fatal("a meter ran with usage off and no listener")
	}
	listening = true
	m := g.newMeter(r, time.Now(), llm.Request{Model: "m"}, "")
	if m == nil {
		t.Fatal("no meter ran for a listener")
	}
	m.finish(llm.Event{})
	if len(told) != 1 || told[0].Seq != 0 || told[0].Model != "m" || told[0].Status != 200 {
		t.Fatalf("told %+v, want one record with seq 0", told)
	}
}
