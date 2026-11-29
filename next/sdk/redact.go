package sdk

import (
	"context"
	"sync"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type redaction struct {
	mu      sync.Mutex
	call    *protocol.Credential
	derived []*protocol.Credential
	r       *protocol.Redactor
}

func newRedaction(call *protocol.Credential) *redaction {
	return &redaction{call: call, r: protocol.NewRedactor(call)}
}

func (x *redaction) add(secrets []string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, s := range secrets {
		if s != "" {
			x.derived = append(x.derived, &protocol.Credential{APIKey: s})
		}
	}
	x.r = protocol.NewRedactor(append([]*protocol.Credential{x.call}, x.derived...)...)
}

func (x *redaction) event(ev llm.Event) llm.Event {
	if x == nil {
		return ev
	}
	x.mu.Lock()
	r := x.r
	x.mu.Unlock()
	return r.Event(ev)
}

type redactionKey struct{}

func withRedaction(ctx context.Context, x *redaction) context.Context {
	return context.WithValue(ctx, redactionKey{}, x)
}

func redactionFrom(ctx context.Context) *redaction {
	x, _ := ctx.Value(redactionKey{}).(*redaction)
	return x
}

func errorEvent(ctx context.Context, err error) llm.Event {
	return redactionFrom(ctx).event(llm.Event{Type: llm.EventError, Error: asError(ctx, err)})
}

// Redact registers secrets a handler derived while handling a call, such as an access token it
// traded the credential for or a signed assertion. Before a frame is written, the SDK removes
// them, together with the call's own credential, from the events a Stream sends and from the
// error the handler returns, as core removes the credential from what an extension replies. A
// registered secret is removed from every later frame of the call, wherever it appears in the
// fields core redacts, so register one long enough not to match ordinary text. ctx must be the
// handler's context or one derived from it; on any other it does nothing.
func Redact(ctx context.Context, secrets ...string) {
	if x := redactionFrom(ctx); x != nil {
		x.add(secrets)
	}
}
