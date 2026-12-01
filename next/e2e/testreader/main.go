package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	account    = "quota-1"
	nativeBody = `{"model":"native-echo","max_tokens":16,"messages":[{"role":"user","content":"warm the cache"}]}`
)

type report struct {
	Call   string     `json:"call"`
	Result any        `json:"result,omitempty"`
	Error  *llm.Error `json:"error,omitempty"`
}

func main() {
	err := sdk.Serve(sdk.Extension{ID: "pluxy-test/reader", Version: "0.1.0", Attached: attached})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func attached(ctx context.Context, h *sdk.Host) {
	print("quota.refresh", func() (any, error) { return h.RefreshQuota(ctx, account) })
	print("quota.refresh nope", func() (any, error) { return h.RefreshQuota(ctx, "nope") })
	print("accounts.models", func() (any, error) { return h.AccountModels(ctx, account) })
	print("generate native", func() (any, error) {
		return h.Generate(ctx, protocol.GenerateCall{Request: llm.Request{
			Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(nativeBody)},
		}})
	})
}

func print(call string, run func() (any, error)) {
	r := report{Call: call}
	v, err := run()
	var le *llm.Error
	switch {
	case errors.As(err, &le):
		r.Error = le
	case err != nil:
		r.Error = &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
	default:
		r.Result = v
	}
	line, _ := json.Marshal(r)
	fmt.Fprintf(os.Stderr, "testreader %s\n", line)
}
