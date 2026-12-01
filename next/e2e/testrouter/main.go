package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/sdk"
)

type settings struct {
	SleepMS int `json:"sleep_ms"`
}

var current atomic.Pointer[settings]

func main() {
	current.Store(&settings{})
	err := sdk.Serve(sdk.Extension{
		ID:      "pluxy-test/router",
		Version: "0.1.0",
		Configure: func(_ context.Context, raw json.RawMessage) error {
			var s settings
			if err := json.Unmarshal(raw, &s); err != nil {
				return err
			}
			current.Store(&s)
			return nil
		},
		Strategies: map[string]sdk.StrategyHandler{"slow": slow},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func slow(_ context.Context, call *sdk.StrategyCall) (*sdk.StrategyResult, error) {
	time.Sleep(time.Duration(current.Load().SleepMS) * time.Millisecond)
	order := make([]string, 0, len(call.Candidates))
	for i := len(call.Candidates) - 1; i >= 0; i-- {
		order = append(order, call.Candidates[i].ID)
	}
	return &sdk.StrategyResult{Order: order}, nil
}
