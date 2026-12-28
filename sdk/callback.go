package sdk

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

// CallbackInput names the prompt input that takes the address the person's browser ended on.
const CallbackInput = "redirect_url"

// CallbackPortInput names the optional login method input with which a person chooses the port
// of a browser sign-in's callback. An extension that takes it declares it in the method's inputs.
const CallbackPortInput = "callback_port"

// DefaultCallbackExpiry is how long a browser sign-in's prompt stays valid when
// Callback.ExpiresIn is 0.
const DefaultCallbackExpiry = 15 * time.Minute

// LoginPrompter is what a sign-in needs of its login session: *LoginSession implements it.
type LoginPrompter interface {
	Prompt(protocol.Prompt) error
	Input(ctx context.Context) (map[string]string, error)
}

// Callback describes the browser-redirect half of an OAuth authorization-code sign-in: where
// the provider sends the person's browser after they sign in, and how pluxy catches it.
type Callback struct {
	// Host is the redirect URI's host, "localhost" or "127.0.0.1": whichever the provider's
	// client registration takes. The listener itself listens on 127.0.0.1 only.
	Host string
	// Path is the redirect URI's path, such as "/callback". The listener answers GET on it only.
	Path string
	// State is this sign-in's OAuth state. A result that carries another state is not this
	// sign-in's.
	State string
	// Ports are tried in order; 0 takes any free port. The first one the listener takes is the
	// redirect URI's port. With none taken, or NoListen, it is the first port that is not 0.
	// Empty means any free port.
	Ports []int
	// NoListen leaves the listener off, so only a pasted address ends the sign-in.
	NoListen bool
	// ExpiresIn is how long the prompt stays valid; 0 means DefaultCallbackExpiry.
	ExpiresIn time.Duration
}

// CallbackResult is a sign-in's result: the provider's authorization code, or its refusal.
// Exactly one of Code and Error is set.
type CallbackResult struct {
	Code string
	// Error is the provider's error code, such as "access_denied": the sign-in was refused. It
	// is the provider's text: bound it with LoginText before showing it.
	Error string
	// Params holds every parameter of the result, with code and state as Code and the state
	// read them.
	Params url.Values
}

// CallbackPortError says that the listener could take none of its ports. Err is the last
// port's error.
type CallbackPortError struct {
	Ports []int
	Err   error
}

func (e *CallbackPortError) Error() string {
	return "could not listen on 127.0.0.1 " + portList(e.Ports) + ": " + e.Err.Error()
}

func (e *CallbackPortError) Unwrap() error { return e.Err }

// CallbackListener catches one browser sign-in's result: at its loopback listener, or pasted
// by the person. Make it with ListenCallback.
type CallbackListener struct {
	c       Callback
	port    int
	srv     *http.Server
	ln      net.Listener
	served  chan struct{}
	failed  *CallbackPortError
	results chan CallbackResult
	once    sync.Once

	holding atomic.Bool
	kept    atomic.Bool
	outcome chan *protocol.LoginEnd
	closing chan struct{}
}

const callbackPageHold = 60 * time.Second

// ListenCallback starts listening for c's redirect, before the extension builds the authorize
// URL, which carries RedirectURI. It tries each of c.Ports in turn on 127.0.0.1. It returns a
// listener in every case; when it could take no port, it also returns a *CallbackPortError,
// and the listener waits for a pasted address only, its prompt saying why. Close it when the
// sign-in ends; Await closes it when it returns.
func ListenCallback(c Callback) (*CallbackListener, error) {
	if len(c.Ports) == 0 {
		c.Ports = []int{0}
	}
	l := &CallbackListener{c: c, results: make(chan CallbackResult, 1), outcome: make(chan *protocol.LoginEnd, 1), closing: make(chan struct{})}
	for _, p := range c.Ports {
		if p != 0 {
			l.port = p
			break
		}
	}
	if c.NoListen {
		return l, nil
	}
	var last error
	for _, p := range c.Ports {
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err != nil {
			last = err
			continue
		}
		l.port = ln.Addr().(*net.TCPAddr).Port
		mux := http.NewServeMux()
		mux.HandleFunc("GET "+c.Path, l.serveCallback)
		l.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		l.serve(ln)
		return l, nil
	}
	l.failed = &CallbackPortError{Ports: c.Ports, Err: last}
	return l, l.failed
}

func (l *CallbackListener) serve(ln net.Listener) {
	l.ln, l.served = ln, make(chan struct{})
	go func() {
		defer close(l.served)
		_ = l.srv.Serve(ln)
	}()
}

// CallbackPorts returns the ports a sign-in's listener tries. When input holds a port under
// CallbackPortInput, the person chose it, and the listener tries that port alone; a value that
// is not a whole number from 1 to 65535 is an invalid_request error. Otherwise it returns
// defaults.
func CallbackPorts(input map[string]string, defaults ...int) ([]int, error) {
	raw := strings.TrimSpace(input[CallbackPortInput])
	if raw == "" {
		return defaults, nil
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p < 1 || p > 65535 {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest,
			Message: CallbackPortInput + " must be a port number from 1 to 65535, not " + strconv.Quote(LoginText(raw))}
	}
	return []int{p}, nil
}

// Port is the redirect URI's port.
func (l *CallbackListener) Port() int { return l.port }

// Listening reports whether the listener holds its port.
func (l *CallbackListener) Listening() bool {
	select {
	case <-l.served:
		return false
	default:
		return l.served != nil
	}
}

// RedirectURI is the address the provider sends the browser back to:
// http://Host:Port/Path.
func (l *CallbackListener) RedirectURI() string {
	return "http://" + net.JoinHostPort(l.c.Host, strconv.Itoa(l.port)) + l.c.Path
}

// Close stops the listener and frees its port, letting a page it is answering finish first.
// It may be called more than once. A listener that Await keeps up for the page's sake closes
// when the login is over, whatever Close was called before.
func (l *CallbackListener) Close() {
	if l.kept.Load() {
		return
	}
	l.once.Do(func() {
		close(l.closing)
		if l.srv == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if l.srv.Shutdown(ctx) != nil {
			_ = l.srv.Close()
		}
		_ = l.ln.Close()
		<-l.served
	})
}

// Await prompts the person to open authURL and sign in, then waits for the sign-in's result,
// whichever comes first: the browser at the listener, or an address pasted into the prompt's
// CallbackInput. message is the extension's own first sentence, such as "Open the URL and sign
// in to Example."; Await adds what to paste and when. While the listener runs the input is
// optional; without it the input is required and the prompt says why.
//
// A pasted address counts in any of these forms: the whole address, with code and state in its
// query or fragment; a bare query, with or without a leading ? or #; or code#state. Spaces and
// surrounding quotes are ignored. A paste without a code, or with another sign-in's state, does
// not end the sign-in: Await prompts again, saying what was wrong, with the time left. A result
// with an error ends it as a refusal: CallbackResult.Error is set.
//
// Await returns an error only when ctx ends or a prompt cannot be sent. It closes the listener
// before it returns, and is called once. When the result came from the browser and s is a
// *LoginSession, the listener stays up until the login is over, so the page the browser is
// showing can say how the sign-in ended, which core decides after Await returns.
func (l *CallbackListener) Await(ctx context.Context, s LoginPrompter, authURL, message string) (CallbackResult, error) {
	hooked := false
	defer func() {
		if !hooked {
			l.Close()
		}
	}()
	session, canHook := s.(interface {
		OnEnd(func(*protocol.LoginEnd))
	})
	l.holding.Store(canHook && l.Listening())
	expiry := l.c.ExpiresIn
	if expiry <= 0 {
		expiry = DefaultCallbackExpiry
	}
	deadline := time.Now().Add(expiry)
	base := l.message(message)
	prompt := func(text string) error {
		left := max(int64(math.Ceil(time.Until(deadline).Seconds())), 1)
		return s.Prompt(protocol.Prompt{Kind: protocol.PromptBrowser, URL: authURL, Message: text, ExpiresIn: left,
			Inputs: []protocol.LoginInput{{Name: CallbackInput, Label: "Address the browser ended on", Optional: l.Listening()}}})
	}
	if err := prompt(base); err != nil {
		return CallbackResult{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	pastes := make(chan string)
	go func() {
		for {
			in, err := s.Input(ctx)
			if err != nil {
				return
			}
			select {
			case pastes <- in[CallbackInput]:
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return CallbackResult{}, ctx.Err()
		case res := <-l.results:
			if l.holding.Load() {
				hooked = true
				l.kept.Store(true)
				session.OnEnd(func(end *protocol.LoginEnd) {
					l.outcome <- end
					l.kept.Store(false)
					l.Close()
				})
			}
			return res, nil
		case pasted := <-pastes:
			if trimPaste(pasted) == "" {
				continue
			}
			res, problem := readResult(parsePaste(pasted), l.c.State)
			switch problem {
			case resultOK:
				return res, nil
			case resultOtherSignIn:
				err := prompt("That address is from another sign-in. " + base)
				if err != nil {
					return CallbackResult{}, err
				}
			default:
				err := prompt("That has no sign-in code: paste the whole address from the address bar. " + base)
				if err != nil {
					return CallbackResult{}, err
				}
			}
		}
	}
}

func (l *CallbackListener) message(first string) string {
	const paste = "after signing in, copy the address of the page you end on and paste it here."
	var tail string
	switch {
	case l.Listening():
		tail = "If the page you end on does not load, paste its address here."
	case l.c.NoListen:
		tail = "pluxy is set not to catch the browser's return for this account, so " + paste
	case l.failed != nil:
		tail = "pluxy could not use " + portList(l.failed.Ports) + " on its computer (" + portProblem(l.failed) + "), so it cannot catch the browser's return: " + paste
	default:
		tail = "pluxy is no longer listening for the browser's return, so " + paste
	}
	return strings.TrimSpace(first + " " + tail)
}

func portList(ports []int) string {
	var named []string
	anyPort := false
	for _, p := range ports {
		if p == 0 {
			anyPort = true
			continue
		}
		named = append(named, strconv.Itoa(p))
	}
	if anyPort {
		named = append(named, "any other port")
	}
	switch len(named) {
	case 0:
		return "any port"
	case 1:
		if anyPort {
			return named[0]
		}
		return "port " + named[0]
	}
	list := strings.Join(named[:len(named)-1], ", ") + " or " + named[len(named)-1]
	if strings.HasPrefix(list, "any") {
		return list
	}
	return "port " + list
}

const wsaeaddrinuse = syscall.Errno(10048)

func portInUse(err error) bool {
	if runtime.GOOS == "windows" {
		return errors.Is(err, wsaeaddrinuse)
	}
	return errors.Is(err, syscall.EADDRINUSE)
}

func portProblem(e *CallbackPortError) string {
	if portInUse(e.Err) {
		if len(e.Ports) == 1 {
			return "another program is using it"
		}
		return "other programs are using them"
	}
	var se *os.SyscallError
	if errors.As(e.Err, &se) {
		return se.Err.Error()
	}
	return e.Err.Error()
}

type resultKind int

const (
	resultOK resultKind = iota
	resultOtherSignIn
	resultIncomplete
)

func readResult(q url.Values, state string) (CallbackResult, resultKind) {
	code, got := q.Get("code"), q.Get("state")
	if c, s, ok := strings.Cut(code, "#"); ok && got == "" {
		code, got = c, s
		q = cloneValues(q)
		q.Set("code", code)
		q.Set("state", got)
	}
	switch {
	case got == "":
		return CallbackResult{}, resultIncomplete
	case got != state:
		return CallbackResult{}, resultOtherSignIn
	case q.Get("error") != "":
		return CallbackResult{Error: q.Get("error"), Params: q}, resultOK
	case code == "":
		return CallbackResult{}, resultIncomplete
	}
	return CallbackResult{Code: code, Params: q}, resultOK
}

func cloneValues(q url.Values) url.Values {
	out := make(url.Values, len(q))
	for k, v := range q {
		out[k] = append([]string(nil), v...)
	}
	return out
}

func (l *CallbackListener) serveCallback(w http.ResponseWriter, r *http.Request) {
	res, kind := readResult(r.URL.Query(), l.c.State)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case kind == resultIncomplete && r.URL.Query().Get("state") == l.c.State:
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintln(w, "This sign-in result has no sign-in code. Go back to pluxy and sign in again.")
		return
	case kind != resultOK:
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintln(w, "This sign-in result is not for the sign-in pluxy is waiting for.")
		return
	}
	select {
	case l.results <- res:
	default:
	}
	if res.Error != "" {
		fmt.Fprintln(w, "Sign-in was refused. You can close this window and go back to pluxy.")
		return
	}
	var end *protocol.LoginEnd
	if l.holding.Load() {
		select {
		case end = <-l.outcome:
		case <-time.After(callbackPageHold):
		case <-l.closing:
			select {
			case end = <-l.outcome:
			default:
			}
		case <-r.Context().Done():
			return
		}
	}
	fmt.Fprintln(w, outcomePage(end))
}

func outcomePage(end *protocol.LoginEnd) string {
	switch {
	case end == nil:
		return "Sign-in received. Go back to pluxy to see how it ended."
	case end.State == "done":
		return "Signed in. You can close this window and go back to pluxy."
	case end.State == "cancelled":
		return "The sign-in was cancelled. You can close this window."
	case end.Code == "same_account":
		return "Not added: " + LoginText(end.Message) + "\n\nGo back to pluxy to put this sign-in on that account: the panel offers \"Update its sign-in\", and on the command line run the sign-in again with --update-existing."
	}
	return "The sign-in did not finish: " + LoginText(end.Message) + "\n\nGo back to pluxy for details."
}

func trimPaste(s string) string {
	s = strings.TrimSpace(s)
	for len(s) >= 2 && strings.ContainsRune("\"'`", rune(s[0])) && s[len(s)-1] == s[0] {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func parsePaste(pasted string) url.Values {
	s := trimPaste(pasted)
	rest := s
	if i := strings.IndexByte(s, '?'); i >= 0 {
		rest = s[i+1:]
	} else if i := strings.IndexByte(s, '#'); i >= 0 && strings.Contains(s[i+1:], "=") {
		rest = s[i+1:]
	}
	query, fragment, _ := strings.Cut(rest, "#")
	q, _ := url.ParseQuery(query)
	if !hasResult(q) && fragment != "" {
		q, _ = url.ParseQuery(fragment)
	}
	if !hasResult(q) && !strings.Contains(s, "=") {
		if code, state, ok := strings.Cut(s, "#"); ok {
			return url.Values{"code": {code}, "state": {state}}
		}
	}
	return q
}

func hasResult(q url.Values) bool {
	return q.Has("code") || q.Has("state") || q.Has("error")
}
