package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"sync"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

var (
	configureLogMu sync.Mutex
	configureLog   io.Writer = os.Stderr
)

func (s *server) attach(conn net.Conn, call protocol.Call) {
	if s.ext.Configure == nil {
		_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: llm.EventError, Error: &llm.Error{
			Code: llm.CodeUnsupported, Message: "this extension takes no settings", Scope: llm.ScopeRequest}})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return
	}
	s.conns[conn] = &callState{cancel: func() {
		cancel()
		conn.Close()
	}}
	s.mu.Unlock()
	if err := runConfigure(ctx, s.ext.Configure, call.Settings); err != nil {
		_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: llm.EventError, Error: asError(ctx, err)})
		return
	}
	if err := protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeAttachReady}); err != nil {
		return
	}
	frames := protocol.NewFrameReader(conn)
	for {
		var f protocol.AttachFrame
		if err := frames.Read(&f); err != nil {
			return
		}
		if f.Type != protocol.TypeConfigure {
			continue
		}
		if err := runConfigure(ctx, s.ext.Configure, f.Settings); err != nil {
			if ctx.Err() == nil {
				logConfigure(err)
			}
			return
		}
	}
}

func logConfigure(err error) {
	configureLogMu.Lock()
	defer configureLogMu.Unlock()
	fmt.Fprintf(configureLog, "configure: %v; closing the settings connection\n", err)
}

func runConfigure(ctx context.Context, h func(context.Context, json.RawMessage) error, settings json.RawMessage) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &llm.Error{Code: llm.CodeInternal, Message: fmt.Sprintf("the extension panicked: %v", r)}
		}
	}()
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	return h(ctx, settings)
}
