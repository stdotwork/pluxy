package llm_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestDroppedLossAfterOverflow(t *testing.T) {
	var tr llm.Translation
	for i := range llm.MaxLosses {
		tr.Losses = llm.AddLoss(tr.Losses, llm.Loss{Kind: llm.LossApproximated, Path: fmt.Sprintf("input[%d]", i)})
	}
	details := slices.Clone(tr.Losses)
	approx := llm.Loss{Kind: llm.LossApproximated, Path: "temperature"}
	drop := llm.Loss{Kind: llm.LossDropped, Path: "tools"}
	tr.Losses = llm.AddLoss(tr.Losses, approx)
	if tr.Dropped() || len(tr.Losses) != llm.MaxLosses+1 {
		t.Fatalf("approximations alone produced %d losses with drops %v", len(tr.Losses), tr.DroppedPaths())
	}
	before := tr
	for range 1000 {
		tr.Losses = llm.AddLoss(tr.Losses, drop)
		tr.Losses = llm.AddLoss(tr.Losses, approx)
	}
	if !tr.Dropped() || !slices.Equal(tr.DroppedPaths(), []string{"..."}) {
		t.Errorf("Dropped() = %t, paths = %v, want a drop at ...", tr.Dropped(), tr.DroppedPaths())
	}
	if len(tr.Losses) != llm.MaxLosses+1 || !slices.Equal(tr.Losses[:llm.MaxLosses], details) {
		t.Error("adding omitted losses changed the detailed losses or grew the list")
	}
	if before.Dropped() {
		t.Error("adding a drop changed the earlier translation")
	}
}
