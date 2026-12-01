package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/stdotwork/pluxy/next/internal/uipiece"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func ServesPieces(info protocol.Info) bool {
	return Attaches(info) && info.ProtocolMinor >= protocol.UIMinor
}

type pieceAnswer struct {
	reply protocol.PieceReply
	err   *llm.Error
}

var errPieceLate = errors.New("the ui.data call passed its time limit")

func (g *Managed) UIData(ctx context.Context, piece string, params protocol.PieceParams) (protocol.PieceReply, *llm.Error) {
	if !g.programPiece(piece) {
		return protocol.PieceReply{}, &llm.Error{Code: llm.CodeNotFound,
			Message: fmt.Sprintf("extension %s declares no piece %q whose data its program gives", g.manifest.ID, piece)}
	}
	if !ServesPieces(g.info) {
		return protocol.PieceReply{}, servesNoPieces(g.manifest.ID)
	}
	defer g.beginCall()()
	ext, e := g.ensure(ctx)
	if e != nil {
		return protocol.PieceReply{}, e
	}
	return ext.UIData(ctx, piece, params)
}

func (g *Managed) programPiece(id string) bool {
	return slices.ContainsFunc(g.manifest.Contributions().Pieces, func(d uipiece.Decl) bool {
		return d.ID == id && d.From() == uipiece.SourceProgram
	})
}

func servesNoPieces(id string) *llm.Error {
	return &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf(
		"extension %s: its program does not serve piece data, which needs protocol 0.%d and %q in its describe", id, protocol.UIMinor, protocol.OpAttach)}
}

func pieceConnectionClosed() *llm.Error {
	return &llm.Error{Code: llm.CodeUnavailable, Message: "the attach connection closed before the program answered ui.data"}
}

func (e *Extension) UIData(ctx context.Context, piece string, params protocol.PieceParams) (protocol.PieceReply, *llm.Error) {
	if !ServesPieces(e.info) {
		return protocol.PieceReply{}, servesNoPieces(e.manifest.ID)
	}
	return e.attach.uiData(ctx, piece, params)
}

func (a *attachment) uiData(ctx context.Context, piece string, params protocol.PieceParams) (protocol.PieceReply, *llm.Error) {
	e := a.ext
	raw, _ := json.Marshal(params)
	id := e.nextID()
	answer := make(chan pieceAnswer, 1)
	a.mu.Lock()
	switch {
	case a.closed:
		a.mu.Unlock()
		return protocol.PieceReply{}, pieceConnectionClosed()
	case len(a.pieces) >= protocol.MaxPieceCallsWaiting:
		a.mu.Unlock()
		return protocol.PieceReply{}, &llm.Error{Code: llm.CodeRateLimit,
			Message: fmt.Sprintf("%d ui.data calls are waiting for extension %s's answers already", protocol.MaxPieceCallsWaiting, e.manifest.ID)}
	}
	if a.pieces == nil {
		a.pieces = map[string]chan pieceAnswer{}
	}
	a.pieces[id] = answer
	a.mu.Unlock()
	defer a.forgetPiece(id)
	limit := cmp.Or(e.opts.uiDataLimit, protocol.PieceCallLimit)
	ctx, cancel := context.WithTimeoutCause(ctx, limit, errPieceLate)
	defer cancel()
	go a.sendWait(protocol.AttachFrame{Type: protocol.TypeUIData, ID: id, Piece: piece, Params: raw})
	select {
	case ans := <-answer:
		return ans.reply, ans.err
	case <-ctx.Done():
		if errors.Is(context.Cause(ctx), errPieceLate) {
			return protocol.PieceReply{}, &llm.Error{Code: llm.CodeUnavailable,
				Message: fmt.Sprintf("extension %s did not answer ui.data for piece %q within %s", e.manifest.ID, piece, limit)}
		}
		return protocol.PieceReply{}, &llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"}
	}
}

func (a *attachment) forgetPiece(id string) {
	a.mu.Lock()
	delete(a.pieces, id)
	a.mu.Unlock()
}

func (a *attachment) pieceResult(f protocol.AttachFrame) {
	a.mu.Lock()
	answer, waiting := a.pieces[f.ID]
	delete(a.pieces, f.ID)
	if !waiting {
		a.strays++
	}
	first := a.strays == 1
	a.mu.Unlock()
	switch {
	case waiting:
		answer <- a.ext.pieceAnswer(f)
	case first:
		a.ext.out.core("answered a ui.data call core is not waiting for (an unknown or repeated id, or one past its time limit); skipping such answers")
	}
}

func (e *Extension) pieceAnswer(f protocol.AttachFrame) pieceAnswer {
	if f.Error != nil {
		err := *f.Error
		err.Message = e.held.String(err.Message)
		return pieceAnswer{err: &err}
	}
	var reply protocol.PieceReply
	if err := json.Unmarshal(f.Result, &reply); err != nil {
		return pieceAnswer{err: &llm.Error{Code: llm.CodeExtensionProtocol,
			Message: fmt.Sprintf("extension %s answered ui.data with a result that is not a piece reply: %v", e.manifest.ID, err)}}
	}
	r, _ := e.held.redactor()
	reply.Data = r.Raw(reply.Data)
	return pieceAnswer{reply: reply}
}
