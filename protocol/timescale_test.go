package protocol

import "testing"

func TestTimeScaleIsAWholeNumberAboveOneOrOne(t *testing.T) {
	for value, want := range map[string]int{"": 1, "1": 1, "0": 1, "-5": 1, "2.5": 1, "fast": 1, "2": 2, "20": 20} {
		t.Setenv(EnvTestTimeScale, value)
		if got := TimeScale(); got != want {
			t.Errorf("with %s=%q, TimeScale() = %d, want %d", EnvTestTimeScale, value, got, want)
		}
	}
}
