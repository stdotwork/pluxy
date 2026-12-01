package conformance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/uipiece"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func serveFakePieces() {
	flaw := os.Getenv("PLUXY_CONFORMANCE_PIECES_FLAW")
	pieces := map[string]sdk.PieceHandler{
		"today": func(context.Context, *sdk.PieceCall) (protocol.PieceData, error) {
			switch flaw {
			case "wrong-shape":
				return protocol.List{}, nil
			case "bad-data":
				return protocol.Stat{Value: 1}, nil
			case "fails":
				return nil, errors.New("the store is gone")
			}
			return protocol.Stat{Value: 1, Label: "today"}, nil
		},
		"account": func(_ context.Context, call *sdk.PieceCall) (protocol.PieceData, error) {
			if call.Params.Account == "" {
				return nil, errors.New("no account")
			}
			return protocol.Meters{Items: []protocol.Meter{{Label: call.Params.Account, UsedPercent: new(float64)}}}, nil
		},
	}
	if flaw == "answers-undeclared" {
		pieces[undeclaredPiece] = pieces["today"]
	}
	if sdk.Serve(sdk.Extension{ID: "test/pieces", Version: "0.1.0", Pieces: pieces}) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func startFakePieces(t *testing.T, flaw string) (*kit, *host.Extension) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nexport PLUXY_CONFORMANCE_TEST_MODE=pieces PLUXY_CONFORMANCE_PIECES_FLAW=%q\nexec %q\n", flaw, self)
	if err := os.WriteFile(filepath.Join(dir, "ext.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version":2,"id":"test/pieces","version":"0.1.0","title":"Fake pieces","summary":"Pieces for the conformance kit's tests.",
		"protocol":[0],"programs":{%q:"ext.sh"},"contributes":{"pieces":[
		{"slot":"home.card","id":"today","title":"Today","shape":"stat"},
		{"slot":"account.detail","id":"account","title":"Account","shape":"meters","source":"program"},
		{"slot":"usage.chart","id":"pool","title":"Pool","shape":"meters","source":"quota.pool"}]}}`, runtime.GOOS+"/"+runtime.GOARCH)
	mpath := filepath.Join(dir, host.ManifestFile)
	if err := os.WriteFile(mpath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := host.LoadManifest(mpath)
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{manifest: m, target: Target{Manifest: mpath}}
	return k, k.start(t)
}

func pieceDecl(t *testing.T, k *kit, id string) uipiece.Decl {
	t.Helper()
	for _, d := range k.programPieces() {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("no program piece %s", id)
	return uipiece.Decl{}
}

func TestPiecesCheckPassesAProgramThatFollowsTheProtocol(t *testing.T) {
	k, ext := startFakePieces(t, "")
	if got := len(k.programPieces()); got != 2 {
		t.Fatalf("%d program pieces, want 2: a quota.pool piece is core's to fill", got)
	}
	for _, d := range k.programPieces() {
		if err := checkPiece(ext, d); err != nil {
			t.Errorf("piece %s: %v", d.ID, err)
		}
	}
	if err := checkUndeclaredPiece(ext); err != nil {
		t.Error(err)
	}
	t.Run("pieces", k.pieces)
}

func TestPiecesCheckFailsWhatBreaksTheProtocol(t *testing.T) {
	for _, tc := range []struct{ flaw, want string }{
		{"wrong-shape", `answered shape "list"; the manifest declares "stat"`},
		{"bad-data", "its stat data: label must be set"},
		{"fails", "piece today: internal: the store is gone"},
	} {
		t.Run(tc.flaw, func(t *testing.T) {
			k, ext := startFakePieces(t, tc.flaw)
			err := checkPiece(ext, pieceDecl(t, k, "today"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("checkPiece = %v, want an error saying %q", err, tc.want)
			}
		})
	}
	t.Run("answers-undeclared", func(t *testing.T) {
		_, ext := startFakePieces(t, "answers-undeclared")
		if err := checkUndeclaredPiece(ext); err == nil || !strings.Contains(err.Error(), "want code not_found") {
			t.Fatalf("checkUndeclaredPiece = %v", err)
		}
	})
}
