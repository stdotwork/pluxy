package sdk

import (
	"context"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestGenerateIsListedOnlyWhenItIsServed(t *testing.T) {
	reader := Extension{Quota: func(context.Context, QuotaCall) (*protocol.Quota, error) { return nil, nil }}
	if ops := reader.operations(); slices.Contains(ops, protocol.OpGenerate) || !slices.Contains(ops, protocol.OpQuota) {
		t.Errorf("a program with Quota and no Generate lists %v, want quota and no generate", ops)
	}
	reader.Generate = func(context.Context, Call, *Stream) error { return nil }
	if ops := reader.operations(); !slices.Contains(ops, protocol.OpGenerate) {
		t.Errorf("a program with Generate lists %v, want generate", ops)
	}
}
