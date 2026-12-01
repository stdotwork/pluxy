package main

import (
	"context"
	"fmt"
	"os"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func proceed(context.Context, *sdk.HookCall) (*sdk.HookResult, error) { return sdk.Continue(), nil }

func sameBody(_ context.Context, call *sdk.HookCall) (*sdk.HookResult, error) {
	return sdk.Replace(call.Body), nil
}

func main() {
	err := sdk.Serve(sdk.Extension{
		ID:      os.Getenv(protocol.EnvExtensionID),
		Version: "0.1.0",
		Hooks:   map[string]sdk.HookHandler{"gate": proceed, "transform": sameBody, "tap": proceed},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
