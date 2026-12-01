package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

// PieceCall is core's ask for one piece's data: the piece, by the id its manifest declares, and
// where it is shown (the account of an account.detail slot, the request of a request.detail slot).
type PieceCall struct {
	Piece  string
	Params protocol.PieceParams
}

// PieceHandler returns a piece's data, in the shape the manifest declares for it: a
// protocol.Stat, Meters, List, Chart or Annotations. Core checks the data against the shape and
// the limits in package protocol, and shows none of it when it does not fit. ctx ends when the
// attach connection closes or protocol.PieceCallLimit has passed, after which core no longer
// waits for the answer; HostFrom(ctx) returns the connection's Host, and Redact(ctx, ...) removes
// a secret from the answer.
type PieceHandler func(ctx context.Context, call *PieceCall) (protocol.PieceData, error)

func (s *server) answerPiece(ctx context.Context, h *Host, f protocol.AttachFrame) {
	ctx, cancel := context.WithTimeout(ctx, protocol.PieceCallLimit)
	defer cancel()
	x := newRedaction()
	ctx = withRedaction(ctx, x)
	reply := protocol.AttachFrame{Type: protocol.TypeUIDataResult, ID: f.ID}
	result, err := s.piece(ctx, f)
	if err != nil {
		reply.Error = x.event(llm.Event{Type: llm.EventError, Error: asError(ctx, err)}).Error
	} else {
		reply.Result = result
	}
	if errors.Is(h.write(reply), protocol.ErrFrameTooLarge) {
		_ = h.write(protocol.AttachFrame{Type: protocol.TypeUIDataResult, ID: f.ID, Error: &llm.Error{Code: protocol.CodeTooLarge,
			Message: fmt.Sprintf("the data of piece %q is larger than a frame may be", f.Piece)}})
	}
}

func (s *server) piece(ctx context.Context, f protocol.AttachFrame) (json.RawMessage, error) {
	handler, ok := s.ext.Pieces[f.Piece]
	if !ok {
		return nil, &llm.Error{Code: llm.CodeNotFound, Message: fmt.Sprintf("this extension has no piece %q", f.Piece)}
	}
	call := &PieceCall{Piece: f.Piece}
	if len(f.Params) > 0 {
		if err := json.Unmarshal(f.Params, &call.Params); err != nil {
			return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: fmt.Sprintf("the params of piece %q: %v", f.Piece, err)}
		}
	}
	shape, data, err := runPiece(ctx, handler, call)
	if err != nil {
		return nil, err
	}
	r, _ := redactionFrom(ctx).snapshot()
	return json.Marshal(protocol.PieceReply{Shape: shape, Data: r.Raw(data)})
}

func runPiece(ctx context.Context, h PieceHandler, call *PieceCall) (shape string, data json.RawMessage, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	d, err := h(ctx, call)
	switch {
	case err != nil:
		return "", nil, err
	case d == nil:
		return "", nil, &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the handler of piece %q returned no data", call.Piece)}
	}
	if data, err = json.Marshal(d); err != nil {
		return "", nil, &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("encoding the data of piece %q: %v", call.Piece, err)}
	}
	return d.PieceShape(), data, nil
}
