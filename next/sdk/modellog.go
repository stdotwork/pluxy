package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"

	"github.com/stdotwork/pluxy/next/protocol"
)

const BuiltinModelList = "serving the built-in list"

// ModelListLog writes one line to out when an account's model list cannot be read, and the same
// line again only after a read of that account worked or its failure changed. The reason is
// redacted of the account's credential.
type ModelListLog struct {
	name string
	out  io.Writer
	mu   sync.Mutex
	last map[string]string
}

func NewModelListLog(name string, out io.Writer) *ModelListLog {
	return &ModelListLog{name: name, out: out, last: map[string]string{}}
}

func (l *ModelListLog) Failed(accountID string, cred *protocol.Credential, reason, outcome string) {
	line := fmt.Sprintf("%s: reading the model list failed (%s); %s\n", l.name, NewRedactor(cred).String(reason), outcome)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last[accountID] == line {
		return
	}
	l.last[accountID] = line
	fmt.Fprint(l.out, line)
}

func (l *ModelListLog) OK(accountID string) {
	l.mu.Lock()
	delete(l.last, accountID)
	l.mu.Unlock()
}

// RequestFailure names why a request to a provider failed without the host, address or reply
// text, which a log must not hold.
func RequestFailure(err error) string {
	var dns *net.DNSError
	var op *net.OpError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "the request timed out"
	case errors.As(err, &dns):
		return "the host name could not be resolved"
	case errors.As(err, &op):
		return "the connection failed"
	}
	return "the request failed"
}
