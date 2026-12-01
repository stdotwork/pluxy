package conformance

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/uipiece"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	pieceAccount    = "conformance-account"
	pieceRequest    = "conformance-request"
	undeclaredPiece = "conformance.undeclared"
)

type pieceAsker interface {
	UIData(ctx context.Context, piece string, params protocol.PieceParams) (protocol.PieceReply, *llm.Error)
}

func (k *kit) programPieces() []uipiece.Decl {
	var out []uipiece.Decl
	for _, d := range k.manifest.Contributions().Pieces {
		if d.From() == uipiece.SourceProgram {
			out = append(out, d)
		}
	}
	return out
}

func (k *kit) pieces(t *testing.T) {
	decls := k.programPieces()
	if len(decls) == 0 {
		t.Skip("the manifest declares no piece whose data its program gives")
	}
	ext := k.start(t)
	if info := ext.Info(); !host.ServesPieces(info) {
		t.Fatalf("the manifest declares pieces whose data its program gives, so describe must list %q and report protocol 0.%d or later; it lists %v and reports 0.%d",
			protocol.OpAttach, protocol.UIMinor, info.Operations, info.ProtocolMinor)
	}
	for _, d := range decls {
		t.Run(d.ID, func(t *testing.T) {
			if err := checkPiece(ext, d); err != nil {
				t.Error(err)
			}
		})
	}
	t.Run("undeclared", func(t *testing.T) {
		if err := checkUndeclaredPiece(ext); err != nil {
			t.Error(err)
		}
	})
}

func checkUndeclaredPiece(c pieceAsker) error {
	reply, e := c.UIData(context.Background(), undeclaredPiece, protocol.PieceParams{})
	if e == nil || e.Code != llm.CodeNotFound {
		return fmt.Errorf("asked for piece %q, which the manifest does not declare, it answered %s %s; want code %s", undeclaredPiece, jsonString(reply), jsonString(e), llm.CodeNotFound)
	}
	return nil
}

func pieceParams(d uipiece.Decl) protocol.PieceParams {
	var p protocol.PieceParams
	for _, name := range d.Params() {
		switch name {
		case "account":
			p.Account = pieceAccount
		case "request":
			p.Request = pieceRequest
		}
	}
	return p
}

func checkPiece(c pieceAsker, d uipiece.Decl) error {
	start := time.Now()
	reply, e := c.UIData(context.Background(), d.ID, pieceParams(d))
	switch {
	case e != nil:
		return fmt.Errorf("piece %s: %s: %s", d.ID, e.Code, e.Message)
	case time.Since(start) > protocol.PieceCallLimit:
		return fmt.Errorf("piece %s: it answered after %s, past the limit of %s", d.ID, time.Since(start).Round(time.Millisecond), protocol.PieceCallLimit)
	case reply.Shape != d.Shape:
		return fmt.Errorf("piece %s: it answered shape %q; the manifest declares %q", d.ID, reply.Shape, d.Shape)
	}
	if err := protocol.CheckPiece(d.Shape, reply.Data); err != nil {
		return fmt.Errorf("piece %s: its %s data: %w", d.ID, d.Shape, err)
	}
	return nil
}
