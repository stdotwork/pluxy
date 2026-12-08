package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

var modelLogOut io.Writer = os.Stderr

var (
	modelLogMu   sync.Mutex
	modelLogLast = map[string]string{}
)

func modelReadFailed(accountID string, cred *protocol.Credential, reason, outcome string) {
	line := fmt.Sprintf("claude: reading the model list failed (%s); %s\n", sdk.NewRedactor(cred).String(reason), outcome)
	modelLogMu.Lock()
	defer modelLogMu.Unlock()
	if modelLogLast[accountID] == line {
		return
	}
	modelLogLast[accountID] = line
	fmt.Fprint(modelLogOut, line)
}

func modelReadOK(accountID string) {
	modelLogMu.Lock()
	delete(modelLogLast, accountID)
	modelLogMu.Unlock()
}

func requestFailure(err error) string {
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
