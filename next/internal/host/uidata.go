package host

import (
	"context"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func (g *Managed) UIData(ctx context.Context, piece string, params protocol.PieceParams) (protocol.PieceReply, *llm.Error) {
	return protocol.PieceReply{}, &llm.Error{Code: llm.CodeUnsupported, Message: "piece data is not built yet"}
}
