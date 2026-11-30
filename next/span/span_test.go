package span

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"
)

func TestFromMillisAndSecondsRefuseWhatWouldWrap(t *testing.T) {
	for _, ms := range []int64{-1, Max.Milliseconds() + 1, 10000000000000, math.MaxInt64, math.MinInt64} {
		if d, err := FromMillis(ms); !errors.Is(err, ErrRange) {
			t.Errorf("FromMillis(%d) = %v, %v; want ErrRange", ms, d, err)
		}
	}
	for ms, want := range map[int64]time.Duration{0: 0, 1: time.Millisecond, 1500: 1500 * time.Millisecond, Max.Milliseconds(): Max} {
		if d, err := FromMillis(ms); err != nil || d != want {
			t.Errorf("FromMillis(%d) = %v, %v; want %v", ms, d, err, want)
		}
	}
	for _, s := range []float64{-0.001, -1, Max.Seconds() + 0.5, 9223372036854776, math.Inf(1), math.Inf(-1), math.NaN()} {
		if d, err := FromSeconds(s); !errors.Is(err, ErrRange) {
			t.Errorf("FromSeconds(%v) = %v, %v; want ErrRange", s, d, err)
		}
	}
	for s, want := range map[float64]time.Duration{0: 0, 1.5: 1500 * time.Millisecond, 0.0004: 0, 0.0006: time.Millisecond, Max.Seconds(): Max} {
		if d, err := FromSeconds(s); err != nil || d != want {
			t.Errorf("FromSeconds(%v) = %v, %v; want %v", s, d, err, want)
		}
	}
}

func TestMillisAndSecondsJSON(t *testing.T) {
	var v struct {
		Wait Millis  `json:"wait_ms"`
		Back Seconds `json:"back"`
	}
	if err := json.Unmarshal([]byte(`{"wait_ms": 2500, "back": 1.5}`), &v); err != nil {
		t.Fatal(err)
	}
	if time.Duration(v.Wait) != 2500*time.Millisecond || time.Duration(v.Back) != 1500*time.Millisecond {
		t.Errorf("decoded %v and %v", time.Duration(v.Wait), time.Duration(v.Back))
	}
	out, err := json.Marshal(v)
	if err != nil || string(out) != `{"wait_ms":2500,"back":1.5}` {
		t.Errorf("Marshal = %s, %v; the read form must be the form a write takes", out, err)
	}
	for _, in := range []string{
		`{"wait_ms": -1}`, `{"wait_ms": 1.5}`, `{"wait_ms": "5"}`, `{"wait_ms": 10000000000000}`,
		`{"wait_ms": 9223372036854775808}`, `{"wait_ms": 1e3}`, `{"back": -1}`, `{"back": 2592001}`, `{"back": "1"}`,
	} {
		if err := json.Unmarshal([]byte(in), &v); err == nil {
			t.Errorf("%s was accepted", in)
		}
	}
	if err := json.Unmarshal([]byte(`{"wait_ms": 10000000000000}`), &v); !errors.Is(err, ErrRange) {
		t.Errorf("an overflowing value gives %v, want ErrRange", err)
	}
}

func TestSettingTellsDefaultOffAndSetApart(t *testing.T) {
	type config struct {
		Cooldown Setting `json:"cooldown_ms,omitzero"`
	}
	for in, want := range map[string]struct {
		d       time.Duration
		on, def bool
		out     string
	}{
		`{}`:                     {time.Minute, true, true, `{}`},
		`{"cooldown_ms": null}`:  {time.Minute, true, true, `{}`},
		`{"cooldown_ms": 0}`:     {0, false, false, `{"cooldown_ms":0}`},
		`{"cooldown_ms": 30000}`: {30 * time.Second, true, false, `{"cooldown_ms":30000}`},
	} {
		var c config
		if err := json.Unmarshal([]byte(in), &c); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		d, on := c.Cooldown.Or(time.Minute)
		if d != want.d || on != want.on || c.Cooldown.IsDefault() != want.def || c.Cooldown.IsOff() == want.on {
			t.Errorf("%s: Or = %v, %v; IsDefault %v; IsOff %v", in, d, on, c.Cooldown.IsDefault(), c.Cooldown.IsOff())
		}
		if out, err := json.Marshal(c); err != nil || string(out) != want.out {
			t.Errorf("%s: Marshal = %s, %v; want %s", in, out, err, want.out)
		}
	}
	for _, in := range []string{`{"cooldown_ms": -1}`, `{"cooldown_ms": 10000000000000}`, `{"cooldown_ms": 0.5}`, `{"cooldown_ms": true}`} {
		var c config
		if err := json.Unmarshal([]byte(in), &c); err == nil {
			t.Errorf("%s was accepted as %+v", in, c.Cooldown)
		}
	}
	if For(-time.Second) != Off || For(0) != Off || For(Max+time.Hour) != For(Max) || !Default.IsDefault() {
		t.Error("For does not keep its range")
	}
}
