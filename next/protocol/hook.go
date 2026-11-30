package protocol

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"

	"github.com/stdotwork/pluxy/next/llm"
)

// OpHook opens a hook connection (minor version 41): one connection that carries hook calls, one
// at a time, each answered before the next is sent. Core keeps several open per program and
// closes one whose call ran past its budget.
const OpHook = "hook"

const (
	// TypeHookCall is a frame core sends on a hook connection: one hook to run, followed by a
	// raw frame of BodyBytes bytes when BodyBytes is above 0.
	TypeHookCall = "hook.call"
	// TypeHookResult is the extension's answer to a hook.call, with the call's ID, followed by a
	// raw frame of BodyBytes bytes when BodyBytes is above 0.
	TypeHookResult = "hook.result"
)

// Hook phases, as a manifest's contributes.hooks names them.
const (
	HookPhaseRequest = "request"
	HookPhaseAttempt = "attempt"
	HookPhaseReply   = "reply"
)

// Hook modes. An observe hook is sent the call and never waited on; a transform hook's result
// changes the request; a gate hook's result lets the request on or refuses it.
const (
	HookObserve   = "observe"
	HookTransform = "transform"
	HookGate      = "gate"
)

// Hook actions, a hook.result's Action.
const (
	HookContinue = "continue"
	HookReplace  = "replace"
	HookRefuse   = "refuse"
)

// HookCall asks a program to run one of its package's hooks.
type HookCall struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	// Hook is the hook's id in the manifest.
	Hook  string `json:"hook"`
	Phase string `json:"phase"`
	Mode  string `json:"mode"`
	// Request is what core knows of the client's request, on every call.
	Request HookRequest `json:"request"`
	// Account is the account an attempt hook runs for.
	Account *HookAccount `json:"account,omitempty"`
	// Fields holds the parts of the parsed request the hook declares in its manifest, by field
	// name, each as the internal model's JSON (request and attempt observe and gate hooks).
	Fields map[string]json.RawMessage `json:"fields,omitempty"`
	// Events are a reply's events, in order, for a reply hook; a reply's events arrive over one
	// or more calls, the last ending with its terminal event.
	Events []llm.Event `json:"events,omitempty"`
	// BudgetMS is how long core waits for the result, from when it sent the call; past it core
	// closes the connection and the call fails.
	BudgetMS int64 `json:"budget_ms"`
	// BodyBytes is the size of the raw frame that follows: the client's request body, in
	// Request.Format, for a request transform hook.
	BodyBytes int `json:"body_bytes,omitempty"`
}

// HookRequest describes the client's request without its content.
type HookRequest struct {
	// ID is the same for every call about one client request.
	ID string `json:"id"`
	// Entry is where the request came in: generate, count, endpoint or websocket.
	Entry  string `json:"entry"`
	Format string `json:"format"`
	// Model is the model the client asked for; empty before core has parsed the body.
	Model  string `json:"model,omitempty"`
	Stream bool   `json:"stream,omitempty"`
	// Client is the client's User-Agent.
	Client string `json:"client,omitempty"`
	// Size is the length of the client's body in bytes.
	Size int `json:"size"`
	// Headers are the client's request headers by lower-case name, leaving out every header whose
	// name is about authentication (SecretName) and the client key's headers.
	Headers map[string]string `json:"headers,omitempty"`
}

// HookAccount names the account an attempt runs on. It never carries a credential.
type HookAccount struct {
	ID string `json:"id"`
	// Provider is the ID of the package that serves the account.
	Provider string `json:"provider"`
	// Model is the model the attempt asks the account for.
	Model string `json:"model"`
}

// HookResult answers a HookCall. Action is continue for every hook that lets the request on
// unchanged; replace, for a request transform hook, with the new body in the raw frame that
// follows; refuse, for a gate, with Status (400 to 599), Code and Message for the client (for an
// attempt gate: skip this account). An attempt transform hook sets Headers on continue: upstream
// headers for this attempt, where an empty value removes the header.
type HookResult struct {
	Type      string            `json:"type"`
	ID        string            `json:"id"`
	Action    string            `json:"action"`
	Status    int               `json:"status,omitempty"`
	Code      string            `json:"code,omitempty"`
	Message   string            `json:"message,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	BodyBytes int               `json:"body_bytes,omitempty"`
}

// WriteRaw writes b as one frame without encoding it: the raw frame that follows a hook frame
// whose BodyBytes is len(b).
func WriteRaw(w io.Writer, b []byte) error {
	if len(b) > MaxFrame {
		return ErrFrameTooLarge
	}
	head := make([]byte, 4, 4+len(b))
	binary.BigEndian.PutUint32(head, uint32(len(b)))
	_, err := w.Write(append(head, b...))
	return err
}

// ReadRaw reads one raw frame, which must be exactly want bytes long.
func ReadRaw(r io.Reader, want int) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n > MaxFrame {
		return nil, ErrFrameTooLarge
	}
	if int(n) != want {
		return nil, fmt.Errorf("protocol: a raw frame of %d bytes where %d were announced", n, want)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, fmt.Errorf("protocol: truncated raw frame: %w", err)
	}
	return b, nil
}
