package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const pieceSecret = "sk-piece-secret-24680"

func piecesExt(release chan struct{}) Extension {
	return Extension{ID: "test/sdk", Version: "0.0.0", Pieces: map[string]PieceHandler{
		"today": func(_ context.Context, call *PieceCall) (protocol.PieceData, error) {
			return protocol.Stat{Value: 3, Label: call.Piece + " for " + call.Params.Account}, nil
		},
		"wait": func(context.Context, *PieceCall) (protocol.PieceData, error) {
			<-release
			return protocol.List{Items: []protocol.ListItem{{Title: "late"}}}, nil
		},
		"broken": func(context.Context, *PieceCall) (protocol.PieceData, error) {
			return nil, errors.New("the store is gone")
		},
		"quota": func(context.Context, *PieceCall) (protocol.PieceData, error) {
			return nil, &llm.Error{Code: llm.CodeQuota, Message: "used up"}
		},
		"leaks": func(ctx context.Context, _ *PieceCall) (protocol.PieceData, error) {
			Redact(ctx, pieceSecret)
			return nil, errors.New("token " + pieceSecret + " refused")
		},
		"leaky-data": func(ctx context.Context, _ *PieceCall) (protocol.PieceData, error) {
			Redact(ctx, pieceSecret)
			return protocol.Annotations{Items: []protocol.Annotation{{Label: "token", Value: pieceSecret}}}, nil
		},
		"panics": func(context.Context, *PieceCall) (protocol.PieceData, error) {
			panic("boom")
		},
		"nothing": func(context.Context, *PieceCall) (protocol.PieceData, error) {
			return nil, nil
		},
	}}
}

func (c *coreConn) askPiece(id, piece string, params any) {
	c.t.Helper()
	f := protocol.AttachFrame{Type: protocol.TypeUIData, ID: id, Piece: piece}
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			c.t.Fatal(err)
		}
		f.Params = b
	}
	c.send(f)
}

func (c *coreConn) nextPiece() protocol.AttachFrame {
	c.t.Helper()
	f := c.next()
	if f.Type != protocol.TypeUIDataResult {
		c.t.Fatalf("frame %+v; want a ui.data.result", f)
	}
	return f
}

func TestAnExtensionWithPiecesAttaches(t *testing.T) {
	if ops := piecesExt(nil).operations(); !slices.Contains(ops, protocol.OpAttach) {
		t.Fatalf("operations %v lack attach", ops)
	}
}

func TestPieceHandlerAnswersWithItsShapeAndData(t *testing.T) {
	c, ready := attachCore(t, piecesExt(nil))
	if ready.Type != protocol.TypeAttachReady {
		t.Fatalf("first frame %+v", ready)
	}
	c.askPiece("c-7", "today", protocol.PieceParams{Account: "alpha"})
	f := c.nextPiece()
	if f.ID != "c-7" || f.Error != nil || string(f.Result) != `{"shape":"stat","data":{"value":3,"label":"today for alpha"}}` {
		t.Fatalf("answer %+v %s", f, f.Result)
	}
}

func TestPieceErrorsAreAnswered(t *testing.T) {
	c, _ := attachCore(t, piecesExt(nil))
	for _, tc := range []struct{ piece, code, message string }{
		{"elsewhere", llm.CodeNotFound, `this extension has no piece "elsewhere"`},
		{"broken", llm.CodeInternal, "the store is gone"},
		{"quota", llm.CodeQuota, "used up"},
		{"leaks", llm.CodeInternal, "token " + protocol.Redacted + " refused"},
		{"panics", llm.CodeInternal, "the extension panicked: boom"},
		{"nothing", llm.CodeInternal, "returned no data"},
	} {
		c.askPiece("c-"+tc.piece, tc.piece, nil)
		f := c.nextPiece()
		if f.ID != "c-"+tc.piece || f.Error == nil || f.Error.Code != tc.code || !strings.Contains(f.Error.Message, tc.message) || f.Result != nil {
			t.Errorf("piece %s: %+v %+v; want code %s saying %q", tc.piece, f, f.Error, tc.code, tc.message)
		}
	}
	c.askPiece("c-after", "today", nil)
	if f := c.nextPiece(); f.ID != "c-after" || f.Error != nil {
		t.Errorf("after the errors and a panic: %+v", f)
	}
}

func TestPieceDataIsRedacted(t *testing.T) {
	c, _ := attachCore(t, piecesExt(nil))
	c.askPiece("c-1", "leaky-data", nil)
	f := c.nextPiece()
	if f.Error != nil || strings.Contains(string(f.Result), pieceSecret) || !strings.Contains(string(f.Result), protocol.Redacted) {
		t.Fatalf("answer %s %+v; want the registered secret redacted", f.Result, f.Error)
	}
}

func TestPieceHandlersRunConcurrently(t *testing.T) {
	release := make(chan struct{})
	c, _ := attachCore(t, piecesExt(release))
	c.askPiece("c-wait", "wait", nil)
	c.askPiece("c-today", "today", nil)
	if f := c.nextPiece(); f.ID != "c-today" {
		t.Fatalf("first answer %+v; want the quick piece's while the other waits", f)
	}
	close(release)
	if f := c.nextPiece(); f.ID != "c-wait" || f.Error != nil || string(f.Result) != `{"shape":"list","data":{"items":[{"title":"late"}]}}` {
		t.Fatalf("the waiting piece's answer %+v %s", f, f.Result)
	}
}
