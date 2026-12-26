package core

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestPieceIdlePolicy(t *testing.T) {
	m, err := host.LoadManifest("../../extensions/daily-summary/pluxy-extension.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ops  []string
		ms   *int64
		want time.Duration
	}{
		{[]string{protocol.OpAttach}, nil, 2 * time.Minute},
		{[]string{protocol.OpAttach, protocol.OpGenerate}, nil, host.DefaultPolicy().IdleStop},
		{[]string{protocol.OpAttach}, new(int64(0)), 0},
		{[]string{protocol.OpAttach}, new(int64(600000)), 10 * time.Minute},
	} {
		p := runningPolicy(server.ExtensionConfig{IdleStopMS: tc.ms}, m, protocol.Info{Operations: tc.ops})
		if p.IdleStop != tc.want {
			t.Errorf("idle stop %v, want %v", p.IdleStop, tc.want)
		}
	}
}
