package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	defaultControlLimit = time.Minute
	defaultLoginLimit   = 15 * time.Minute
)

type overLimit struct {
	op, account string
	limit       time.Duration
}

func (o *overLimit) Error() string {
	return fmt.Sprintf("a %s call passed its limit of %s", o.op, o.limit)
}

func (e *Extension) limited(ctx context.Context, op, account string) (context.Context, context.CancelFunc) {
	limit := cmp.Or(e.opts.controlLimit, defaultControlLimit)
	if op == protocol.OpLogin {
		limit = cmp.Or(e.opts.loginLimit, defaultLoginLimit)
	}
	return context.WithTimeoutCause(ctx, limit, &overLimit{op: op, account: account, limit: limit})
}

func (e *Extension) limitError(ctx context.Context) *llm.Error {
	var o *overLimit
	if ctx == nil || !errors.As(context.Cause(ctx), &o) {
		return nil
	}
	e.out.core(fmt.Sprintf("extension_timeout: the extension did not finish a %s call on account %q within %s; the call is ended", o.op, o.account, o.limit))
	return &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeEndpoint,
		Message: fmt.Sprintf("extension %s did not finish a %s call within %s", e.manifest.ID, o.op, o.limit)}
}
