package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	version     = "0.2.0"
	captureHook = "capture"
	keptPiece   = "kept-chats"
	tick        = 30 * time.Second
)

func main() {
	k := newKeeper(time.Now)
	err := sdk.Serve(sdk.Extension{
		ID:        os.Getenv(protocol.EnvExtensionID),
		Version:   version,
		Configure: k.configure,
		Hooks:     map[string]sdk.HookHandler{captureHook: k.hook},
		Events:    k.event,
		Attached:  k.attached,
		Pieces:    map[string]sdk.PieceHandler{keptPiece: k.piece, windowPiece: k.windowPiece},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "cache-keeper:", err)
		os.Exit(1)
	}
}

func (k *keeper) configure(_ context.Context, raw json.RawMessage) error {
	s, err := parseSettings(raw)
	if err != nil {
		return err
	}
	k.apply(s)
	return nil
}

func (k *keeper) hook(_ context.Context, call *sdk.HookCall) (*sdk.HookResult, error) {
	if call.Account != nil && k.on() {
		if a, ok := captured(call.Request, call.Fields[fieldNative]); ok {
			k.capture(call.Request.ID, call.Account.ID, a)
		}
	}
	return sdk.Continue(), nil
}

func (k *keeper) event(_ context.Context, ev protocol.Event) {
	switch ev.Type {
	case protocol.EventAccountChanged:
		k.starts.accountsChanged()
		return
	case protocol.EventRequestFinished:
	default:
		return
	}
	var rec protocol.UsageRecord
	if err := json.Unmarshal(ev.Data, &rec); err != nil {
		logf("event %d: %v", ev.ID, err)
		return
	}
	k.finish(rec)
}

func (k *keeper) attached(ctx context.Context, h *sdk.Host) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { k.starts.run(ctx, h) })
	t := time.NewTicker(tick / time.Duration(protocol.TimeScale()))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			k.warm(ctx, h.Generate)
		}
	}
}

func (k *keeper) piece(ctx context.Context, _ *sdk.PieceCall) (protocol.PieceData, error) {
	var accounts []protocol.HostAccount
	if k.on() {
		accounts, _ = sdk.HostFrom(ctx).Accounts(ctx, "")
	}
	return k.card(accounts), nil
}

func (k *keeper) windowPiece(_ context.Context, call *sdk.PieceCall) (protocol.PieceData, error) {
	return k.starts.piece(call.Params.Account), nil
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "cache-keeper: "+format+"\n", args...)
}
