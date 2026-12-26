package streamprogress

import (
	"strings"
	"testing"
)

func TestProgressAcrossReads(t *testing.T) {
	for _, tc := range []struct {
		frame string
		want  bool
	}{
		{": keep-alive\r\n\r\n", false},
		{"event: ping\rdata: {}\r\r", false},
		{"data: {\"type\":\r\ndata: \"ping\"}\r\n\r\n", false},
		{"data: {\"type\":\"thinking\",\"text\":\"ping\"}\n\n: keep-alive\n\n", true},
		{"data: " + strings.Repeat("x", 5000) + "\n\n", true},
		{": " + strings.Repeat("x", 5000) + "\n\n", false},
	} {
		var s SSE
		for i := range len(tc.frame) {
			if got := s.Progress([]byte(tc.frame[i : i+1])); got {
				if !tc.want {
					t.Fatalf("heartbeat at byte %d counted as progress", i)
				}
				break
			} else if i == len(tc.frame)-1 && tc.want {
				t.Errorf("missed event in %.50q", tc.frame)
			}
		}
	}
}
