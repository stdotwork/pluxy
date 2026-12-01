package main

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func main() {
	var draws atomic.Int64
	err := sdk.Serve(sdk.Extension{
		ID:      os.Getenv(protocol.EnvExtensionID),
		Version: "0.1.0",
		Pieces: map[string]sdk.PieceHandler{
			"draws": func(context.Context, *sdk.PieceCall) (protocol.PieceData, error) {
				return draw(draws.Add(1)), nil
			},
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "pieces:", err)
		os.Exit(1)
	}
}

func draw(n int64) protocol.Stat {
	return protocol.Stat{Value: float64(n), Label: "draws since the program started", Tone: protocol.ToneNeutral}
}
