package main

import (
	"context"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const piecesPackageID = "test/pieces"

func piecesFor(id string) map[string]sdk.PieceHandler {
	if id != piecesPackageID {
		return nil
	}
	return map[string]sdk.PieceHandler{
		"good": func(context.Context, *sdk.PieceCall) (protocol.PieceData, error) {
			return protocol.Stat{Value: 7, Label: "from the test package"}, nil
		},
		"bad": func(context.Context, *sdk.PieceCall) (protocol.PieceData, error) {
			return protocol.List{Items: []protocol.ListItem{{Title: "not a stat"}}}, nil
		},
	}
}
