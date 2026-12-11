package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	appToolContractVersion = 0
	appToolMinSecret       = 8
	appToolMaxSecret       = 4096
	appToolMaxQueued       = 64
	appToolMaxFrame        = 1 << 20
	appToolMaxInput        = 64 << 10
	appToolMaxOutbound     = 64 << 20
	appToolMaxTicket       = 64
	appToolStartupTimeout  = 10 * time.Second
	appToolStopTimeout     = 5 * time.Second
	appToolCancelTimeout   = 5 * time.Second
)

var (
	errAppFrameTooLarge  = errors.New("frame exceeds 1 MiB limit")
	errAppSessionStopped = errors.New("the program's session has ended")
	appIdentityFields    = []string{"chain", "caller", "requester", "from", "origin", "context"}
	appToolLocksMu       sync.Mutex
	appToolLocks         = map[string]chan struct{}{}
)

type AppTool struct {
	ID            string
	Dir           string
	Program       string
	ProgramSHA256 string
	SHA256        string
	App           AppContribution
	Home          string
	Data          string
	Log           io.Writer

	startupTimeout time.Duration
	stopTimeout    time.Duration
	cancelTimeout  time.Duration
}

type AppToolError struct {
	Code    string
	Message string
	Unknown bool
}

func (e *AppToolError) Error() string {
	return e.Code + ": " + e.Message
}

func appToolLock(id string) chan struct{} {
	appToolLocksMu.Lock()
	defer appToolLocksMu.Unlock()
	sem := appToolLocks[id]
	if sem == nil {
		sem = make(chan struct{}, 1)
		appToolLocks[id] = sem
	}
	return sem
}

func (t *AppTool) Call(ctx context.Context, op string, input map[string]any, secrets map[string]string) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, &AppToolError{Code: "cancelled", Message: "the call was cancelled"}
	}
	decl, ok := t.operation(op)
	if !ok {
		return nil, &AppToolError{Code: "unsupported", Message: fmt.Sprintf("%s has no operation %q", t.ID, op)}
	}
	if t.App.State == nil {
		return nil, &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s manifest declares no app state", t.ID)}
	}
	callInput, frameSecrets, secretValues, mintedRefs, err := t.prepareInput(decl, input, secrets)
	if err != nil {
		return nil, err
	}
	describeID, err := mintOpaqueID("c")
	if err != nil {
		return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
	}
	callID, err := mintOpaqueID("c")
	if err != nil {
		return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
	}
	sem := appToolLock(t.ID)
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return nil, &AppToolError{Code: "cancelled", Message: "the call was cancelled"}
	}
	dataDir := filepath.Join(t.Data, "data")
	df, err := private.Dir{Path: dataDir}.Open(true)
	if err != nil {
		return nil, &AppToolError{Code: "unavailable", Message: fmt.Sprintf("%s: data folder: %v", t.ID, err)}
	}
	df.Close()

	vault := newAppVault(t.ID, filepath.Join(t.Data, "vault"), t.SHA256, secretValues, mintedRefs)
	openJournals, unknowns, err := vault.describeState()
	if err != nil {
		return nil, err
	}

	var redactor *protocol.Redactor
	var logHeld held
	if len(secretValues) > 0 || len(mintedRefs) > 0 {
		cred := secretsCredential(slices.Concat(secretValues, mintedRefs))
		redactor = protocol.NewRedactor(cred)
		logHeld.add("call", cred)
	}

	if err := t.checkProgram(); err != nil {
		return nil, err
	}
	sess, err := t.startSession(dataDir, &logHeld)
	if err != nil {
		return nil, err
	}
	defer sess.cleanup()

	startupLimit := t.startupLimit()
	startupTimer := time.NewTimer(startupLimit)
	defer startupTimer.Stop()

	hello, err := sess.readStartupFrame(ctx, startupTimer.C, t.ID, startupLimit)
	if err != nil {
		sess.kill()
		return nil, err
	}
	if err := t.checkHello(hello); err != nil {
		sess.kill()
		return nil, err
	}

	toldJournals := make([]string, 0, len(openJournals))
	for _, j := range openJournals {
		if id, ok := j["id"].(string); ok {
			toldJournals = append(toldJournals, id)
		}
	}
	describeFrame := map[string]any{
		"type":             "call",
		"id":               describeID,
		"op":               "describe",
		"input":            map[string]any{},
		"chain":            []any{},
		"contract_version": appToolContractVersion,
		"unknown":          unknowns,
		"journals":         openJournals,
	}
	if err := sess.writeFrame(describeFrame); err != nil {
		sess.kill()
		return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s stopped before describe: %v", t.ID, err)}
	}

	descFrame, err := t.waitDescribe(ctx, sess, vault, describeID, toldJournals, startupTimer.C, startupLimit, redactor)
	if err != nil {
		sess.kill()
		return nil, err
	}
	if err := t.checkDescribe(descFrame, vault, toldJournals); err != nil {
		sess.kill()
		return nil, err
	}
	if err := vault.clearUnknowns(unknowns); err != nil {
		sess.kill()
		return nil, &AppToolError{Code: "unavailable", Message: fmt.Sprintf("clearing %s's unknown calls: %v", t.ID, err)}
	}

	callFrame := map[string]any{
		"type":  "call",
		"id":    callID,
		"op":    op,
		"input": callInput,
		"chain": []any{},
	}
	if len(frameSecrets) > 0 {
		callFrame["secrets"] = frameSecrets
	}
	if err := sess.writeFrame(callFrame); err != nil {
		sess.kill()
		return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s stopped before %s was sent: %v", t.ID, op, err)}
	}

	out, aerr, ok := t.waitCall(ctx, sess, vault, callID, op, redactor)
	if !ok {
		sess.kill()
		aerr.Unknown = true
		aerr.Message += "; its outcome is unknown, and it is not sent again"
		if err := vault.recordUnknown(appVaultUnknown{ID: callID, Op: op, Generation: t.SHA256}); err != nil {
			aerr.Message += fmt.Sprintf(" (pluxy could not keep a note of it: %v)", err)
		}
		return nil, aerr
	}
	sess.stopGraceful(t.stopLimit())
	if aerr != nil {
		return nil, aerr
	}
	return out, nil
}

func (t *AppTool) checkProgram() error {
	rel, err := filepath.Rel(t.Dir, t.Program)
	if err != nil || !filepath.IsAbs(t.Program) || !filepath.IsLocal(rel) {
		return &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s: its program is not a file inside its package folder", t.ID)}
	}
	f, err := private.Open(t.Program)
	if err != nil {
		return &AppToolError{Code: "extension_unavailable", Message: fmt.Sprintf("%s: %v", t.ID, err)}
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return &AppToolError{Code: "extension_unavailable", Message: fmt.Sprintf("%s: %v", t.ID, err)}
	}
	if t.ProgramSHA256 == "" || hex.EncodeToString(h.Sum(nil)) != t.ProgramSHA256 {
		return &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s: its program changed since it was installed; install it again", t.ID)}
	}
	return nil
}

func (t *AppTool) operation(op string) (AppOperation, bool) {
	for _, decl := range t.App.Operations {
		if decl.ID == op {
			return decl, true
		}
	}
	return AppOperation{}, false
}

func (t *AppTool) prepareInput(decl AppOperation, input map[string]any, secrets map[string]string) (map[string]any, map[string]string, []string, []string, error) {
	callInput := maps.Clone(input)
	if callInput == nil {
		callInput = map[string]any{}
	}
	var frameSecrets map[string]string
	var secretValues []string
	var mintedRefs []string
	if len(decl.Secrets) > 0 {
		fields := make([]string, 0, len(decl.Secrets))
		for field := range decl.Secrets {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		frameSecrets = make(map[string]string, len(fields))
		for _, field := range fields {
			kind := decl.Secrets[field]
			switch kind {
			case "value":
				val, ok := secrets[field]
				if !ok || len(val) < appToolMinSecret || len(val) > appToolMaxSecret {
					return nil, nil, nil, nil, &AppToolError{
						Code:    "invalid_request",
						Message: fmt.Sprintf("%s: the secret %q is %d to %d bytes", t.ID, field, appToolMinSecret, appToolMaxSecret),
					}
				}
				ref, err := mintOpaqueID("r")
				if err != nil {
					return nil, nil, nil, nil, &AppToolError{Code: "unavailable", Message: err.Error()}
				}
				callInput[field] = ref
				frameSecrets[ref] = val
				secretValues = append(secretValues, val)
				mintedRefs = append(mintedRefs, ref)
			case "reference":
				return nil, nil, nil, nil, &AppToolError{
					Code:    "unsupported",
					Message: fmt.Sprintf("%s: secret field %q requires reference delivery, which core does not support", t.ID, field),
				}
			default:
				return nil, nil, nil, nil, &AppToolError{
					Code:    "invalid_request",
					Message: fmt.Sprintf("%s: unsupported secret kind %q for %q", t.ID, kind, field),
				}
			}
		}
	}
	encoded, err := marshalFrameJSON(callInput)
	if err != nil {
		return nil, nil, nil, nil, &AppToolError{Code: "invalid_request", Message: fmt.Sprintf("encoding input: %v", err)}
	}
	if len(encoded) > appToolMaxInput {
		return nil, nil, nil, nil, &AppToolError{
			Code:    "invalid_request",
			Message: fmt.Sprintf("the input is larger than %d bytes", appToolMaxInput),
		}
	}
	return callInput, frameSecrets, secretValues, mintedRefs, nil
}

func (t *AppTool) startupLimit() time.Duration {
	if t.startupTimeout > 0 {
		return t.startupTimeout
	}
	return appToolStartupTimeout
}

func (t *AppTool) stopLimit() time.Duration {
	if t.stopTimeout > 0 {
		return t.stopTimeout
	}
	return appToolStopTimeout
}

func (t *AppTool) cancelLimit() time.Duration {
	if t.cancelTimeout > 0 {
		return t.cancelTimeout
	}
	return appToolCancelTimeout
}

type appFrameRead struct {
	frame map[string]json.RawMessage
	err   error
}

type appSession struct {
	cmd          *exec.Cmd
	tree         processTree
	stdin        *os.File
	stdout       *os.File
	outbound     chan []byte
	closeOut     sync.Once
	writerDone   chan struct{}
	frames       chan appFrameRead
	exited       chan struct{}
	readerDone   chan struct{}
	readerExited chan struct{}
	stopped      bool
}

func (t *AppTool) startSession(dataDir string, logHeld *held) (*appSession, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, &AppToolError{Code: "extension_unavailable", Message: fmt.Sprintf("starting %s: %v", t.ID, err)}
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, &AppToolError{Code: "extension_unavailable", Message: fmt.Sprintf("starting %s: %v", t.ID, err)}
	}
	cmd := exec.Command(t.Program)
	cmd.Dir = t.Dir
	cmd.Env = appToolEnv(t, dataDir)
	cmd.Stdin = inR
	cmd.Stdout = outW
	logW := t.Log
	if logW == nil {
		logW = os.Stderr
	}
	out := output{w: logW, held: logHeld, prefix: "[" + t.ID + "] "}
	cmd.Stderr = &lineLogger{out: &out, prefix: "[" + t.ID + "] "}
	cmd.WaitDelay = waitDelay

	s := &appSession{
		cmd:          cmd,
		stdin:        inW,
		stdout:       outR,
		outbound:     make(chan []byte, appToolMaxQueued),
		writerDone:   make(chan struct{}),
		frames:       make(chan appFrameRead, 1),
		exited:       make(chan struct{}),
		readerDone:   make(chan struct{}),
		readerExited: make(chan struct{}),
	}
	s.tree.prepare(cmd)
	if err := cmd.Start(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, &AppToolError{Code: "extension_unavailable", Message: fmt.Sprintf("starting %s: %v", t.ID, err)}
	}
	inR.Close()
	outW.Close()
	if err := s.tree.attach(cmd); err != nil {
		out.core(fmt.Sprintf("its child processes are not stopped with it: %v", err))
	}
	go func() {
		_ = cmd.Wait()
		s.tree.release()
		close(s.exited)
	}()
	go func() {
		defer close(s.writerDone)
		defer inW.Close()
		broken := false
		for b := range s.outbound {
			if broken {
				continue
			}
			if _, err := inW.Write(b); err != nil {
				broken = true
			}
		}
	}()
	go func() {
		defer close(s.readerExited)
		defer close(s.frames)
		for {
			frame, err := readAppFrame(outR, appToolMaxFrame)
			select {
			case s.frames <- appFrameRead{frame: frame, err: err}:
			case <-s.readerDone:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return s, nil
}

func (s *appSession) writeFrame(v any) error {
	b, err := marshalFrameJSON(v)
	if err != nil {
		return err
	}
	if len(b) > appToolMaxOutbound {
		return errAppFrameTooLarge
	}
	if s.stopped {
		return errAppSessionStopped
	}
	buf := make([]byte, 4+len(b))
	binary.BigEndian.PutUint32(buf[:4], uint32(len(b)))
	copy(buf[4:], b)
	select {
	case s.outbound <- buf:
		return nil
	default:
		return fmt.Errorf("the program has not read the last %d frames sent to it", appToolMaxQueued)
	}
}

func (s *appSession) endInput() {
	s.closeOut.Do(func() { close(s.outbound) })
}

func (s *appSession) kill() {
	if s.stopped {
		return
	}
	s.stopped = true
	s.endInput()
	_ = s.stdin.Close()
	s.tree.kill()
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	<-s.exited
	<-s.writerDone
	close(s.readerDone)
	_ = s.stdout.Close()
	<-s.readerExited
}

func (s *appSession) stopGraceful(limit time.Duration) {
	if s.stopped {
		return
	}
	s.stopped = true
	s.endInput()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-s.exited:
	case <-timer.C:
		s.tree.kill()
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		<-s.exited
	}
	<-s.writerDone
	close(s.readerDone)
	_ = s.stdout.Close()
	<-s.readerExited
}

func (s *appSession) cleanup() {
	if !s.stopped {
		s.kill()
	}
}

func (s *appSession) readStartupFrame(ctx context.Context, timeout <-chan time.Time, id string, limit time.Duration) (map[string]json.RawMessage, error) {
	select {
	case <-ctx.Done():
		return nil, &AppToolError{Code: "cancelled", Message: "the call was cancelled"}
	case <-timeout:
		return nil, &AppToolError{
			Code:    "extension_unavailable",
			Message: fmt.Sprintf("%s did not say hello and describe itself within %s", id, limit),
		}
	case fr, ok := <-s.frames:
		if !ok || fr.err != nil {
			if fr.err != nil && !errors.Is(fr.err, io.EOF) {
				return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s sent a bad frame: %v", id, fr.err)}
			}
			return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s exited as it started", id)}
		}
		return fr.frame, nil
	}
}

func (t *AppTool) checkHello(frame map[string]json.RawMessage) error {
	kind, ok := rawJSONString(frame["type"])
	if !ok || kind != "hello" {
		return &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s sent %q before hello", t.ID, kind)}
	}
	contract, ok := rawJSONString(frame["contract"])
	if !ok || contract != "app" {
		return &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s hello names contract %q, not \"app\"", t.ID, contract)}
	}
	var versions []json.RawMessage
	if err := json.Unmarshal(frame["versions"], &versions); err != nil {
		return &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s hello has invalid versions", t.ID)}
	}
	hasZero := false
	for _, raw := range versions {
		var v int64
		if err := json.Unmarshal(raw, &v); err == nil && v == appToolContractVersion {
			hasZero = true
			break
		}
	}
	if !hasZero {
		return &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s does not speak app contract %d", t.ID, appToolContractVersion)}
	}
	id, okID := rawJSONString(frame["id"])
	sha, okSHA := rawJSONString(frame["sha256"])
	if !okID || !okSHA || id != t.ID || sha != t.SHA256 {
		return &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s hello names %q %q, not %q %q", t.ID, id, sha, t.ID, t.SHA256)}
	}
	return nil
}

func (t *AppTool) waitDescribe(
	ctx context.Context,
	sess *appSession,
	vault *appVault,
	describeID string,
	toldJournals []string,
	timeout <-chan time.Time,
	limit time.Duration,
	redactor *protocol.Redactor,
) (map[string]json.RawMessage, error) {
	for {
		frame, err := sess.readStartupFrame(ctx, timeout, t.ID, limit)
		if err != nil {
			return nil, err
		}
		id, ok := rawJSONString(frame["id"])
		if !ok {
			return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s sent a frame with no call ID", t.ID)}
		}
		kind, ok := rawJSONString(frame["type"])
		if !ok {
			return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s sent a frame with no type", t.ID)}
		}
		switch kind {
		case "result":
			if id == describeID {
				return frame, nil
			}
		case "error":
			if id == describeID {
				_, msg := parseAppError(frame["error"], redactor)
				return nil, &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s describe failed: %s", t.ID, msg)}
			}
		default:
			if err := t.handleProgramFrame(sess, vault, "", true, describeID, toldJournals, kind, id, frame); err != nil {
				return nil, err
			}
		}
	}
}

func (t *AppTool) checkDescribe(frame map[string]json.RawMessage, vault *appVault, toldJournals []string) error {
	if len(toldJournals) > 0 {
		open, err := vault.openJournalIDs()
		if err != nil {
			return err
		}
		for _, id := range toldJournals {
			if slices.Contains(open, id) {
				return &AppToolError{
					Code:    "extension_protocol",
					Message: fmt.Sprintf("%s answered describe with journal %s still open: it must reconcile it first", t.ID, id),
				}
			}
		}
	}
	var ops []struct {
		ID *string `json:"id"`
	}
	if err := json.Unmarshal(frame["operations"], &ops); err != nil || ops == nil {
		return &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s describe returned no operations list", t.ID)}
	}
	described := make([]string, 0, len(ops))
	for _, o := range ops {
		if o.ID == nil {
			return &AppToolError{Code: "incompatible", Message: fmt.Sprintf("%s describe operation missing id", t.ID)}
		}
		described = append(described, *o.ID)
	}
	declared := make([]string, 0, len(t.App.Operations))
	for _, o := range t.App.Operations {
		declared = append(declared, o.ID)
	}
	sort.Strings(described)
	sort.Strings(declared)
	if !slices.Equal(described, declared) {
		return &AppToolError{
			Code:    "incompatible",
			Message: fmt.Sprintf("%s describes operations %v; its manifest declares %v", t.ID, described, declared),
		}
	}
	var state struct {
		Version *int64 `json:"version"`
	}
	if err := json.Unmarshal(frame["state"], &state); err != nil || state.Version == nil || *state.Version != int64(t.App.State.Version) {
		return &AppToolError{
			Code:    "incompatible",
			Message: fmt.Sprintf("%s state version does not match manifest version %d", t.ID, t.App.State.Version),
		}
	}
	return nil
}

func (t *AppTool) waitCall(
	ctx context.Context,
	sess *appSession,
	vault *appVault,
	callID string,
	op string,
	redactor *protocol.Redactor,
) (json.RawMessage, *AppToolError, bool) {
	ctxC := ctx.Done()
	var cancelTimer *time.Timer
	var cancelC <-chan time.Time
	defer func() {
		if cancelTimer != nil {
			cancelTimer.Stop()
		}
	}()
	for {
		select {
		case <-ctxC:
			ctxC = nil
			_ = sess.writeFrame(map[string]any{"type": "cancel", "id": callID})
			cancelTimer = time.NewTimer(t.cancelLimit())
			cancelC = cancelTimer.C
		case <-cancelC:
			return nil, &AppToolError{
				Code:    "cancelled",
				Message: fmt.Sprintf("%s did not answer cancel within %s", t.ID, t.cancelLimit()),
			}, false
		case fr, ok := <-sess.frames:
			if !ok || fr.err != nil {
				if fr.err != nil && !errors.Is(fr.err, io.EOF) {
					return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s sent a bad frame: %v", t.ID, fr.err)}, false
				}
				return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s stopped before answering %s", t.ID, op)}, false
			}
			frame := fr.frame
			id, ok := rawJSONString(frame["id"])
			if !ok {
				return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s sent a frame with no call ID", t.ID)}, false
			}
			kind, ok := rawJSONString(frame["type"])
			if !ok {
				return nil, &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s sent a frame with no type", t.ID)}, false
			}
			switch kind {
			case "result":
				if id != callID {
					continue
				}
				out := frame["output"]
				if len(bytes.TrimSpace(out)) == 0 {
					out = json.RawMessage("null")
				} else {
					out = slices.Clone(out)
				}
				if redactor != nil {
					out = redactor.Raw(out)
				}
				return out, nil, true
			case "error":
				if id != callID {
					continue
				}
				code, msg := parseAppError(frame["error"], redactor)
				return nil, &AppToolError{Code: code, Message: msg}, true
			default:
				if err := t.handleProgramFrame(sess, vault, op, false, callID, nil, kind, id, frame); err != nil {
					return nil, err, false
				}
			}
		}
	}
}

func (t *AppTool) handleProgramFrame(
	sess *appSession,
	vault *appVault,
	activeOp string,
	describing bool,
	activeCallID string,
	toldJournals []string,
	kind string,
	id string,
	frame map[string]json.RawMessage,
) *AppToolError {
	switch kind {
	case "progress", "cancel":
		return nil
	case "call", "jobs", "spawn", "runtime", "files":
		return writeReply(sess, t.ID, map[string]any{
			"type":  "error",
			"id":    id,
			"error": map[string]any{"code": "permission", "message": "core's host gives app tools only the vault"},
		})
	case "vault":
		for _, field := range appIdentityFields {
			if _, present := frame[field]; present {
				return writeReply(sess, t.ID, map[string]any{
					"type": "error",
					"id":   id,
					"error": map[string]any{
						"code":    "permission",
						"message": fmt.Sprintf("a request may not name its %s: the host sets a call's caller and chain", field),
					},
				})
			}
		}
		if !validAppTicket(id) {
			return writeReply(sess, t.ID, map[string]any{
				"type": "error",
				"id":   id,
				"error": map[string]any{
					"code":    "invalid_request",
					"message": "a request ID is 1 to 64 letters, digits, '-', '_' or '.'",
				},
			})
		}
		serves, ok := rawJSONString(frame["for"])
		if !ok {
			return writeReply(sess, t.ID, map[string]any{
				"type": "error",
				"id":   id,
				"error": map[string]any{
					"code":    "invalid_request",
					"message": "a vault request names the host call it is for",
				},
			})
		}
		if serves != activeCallID {
			return writeReply(sess, t.ID, map[string]any{
				"type": "error",
				"id":   id,
				"error": map[string]any{
					"code":    "permission",
					"message": fmt.Sprintf("%s is not a call %s is serving", serves, t.ID),
				},
			})
		}
		out, aerr := vault.handle(activeOp, describing, toldJournals, frame)
		if aerr != nil {
			return writeReply(sess, t.ID, map[string]any{
				"type":  "error",
				"id":    id,
				"error": map[string]any{"code": aerr.Code, "message": aerr.Message},
			})
		}
		return writeReply(sess, t.ID, map[string]any{
			"type":   "result",
			"id":     id,
			"output": out,
		})
	default:
		return &AppToolError{
			Code:    "extension_crashed",
			Message: fmt.Sprintf("%s sent a frame of unknown type %q", t.ID, kind),
		}
	}
}

func writeReply(sess *appSession, id string, frame map[string]any) *AppToolError {
	if err := sess.writeFrame(frame); err != nil {
		return &AppToolError{Code: "extension_crashed", Message: fmt.Sprintf("%s stopped before reading reply: %v", id, err)}
	}
	return nil
}

func parseAppError(raw json.RawMessage, redactor *protocol.Redactor) (string, string) {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &e)
	if e.Code == "" {
		e.Code = "internal"
	}
	if redactor != nil {
		e.Message = redactor.String(e.Message)
	}
	return e.Code, e.Message
}

var appToolFolderVars = []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR"}

func appToolEnv(t *AppTool, dataDir string) []string {
	env := []string{
		"PLUXY_APP_CONTRACT_VERSIONS=0",
		protocol.EnvExtensionID + "=" + t.ID,
		"PLUXY_APP_ARTIFACT_SHA256=" + t.SHA256,
		"HOME=" + t.Home,
		"PLUXY_TOOL_DATA_DIR=" + dataDir,
	}
	for _, k := range appToolFolderVars {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	if runtime.GOOS == "windows" {
		for _, k := range []string{"SystemRoot", "APPDATA", "LOCALAPPDATA"} {
			if v, ok := os.LookupEnv(k); ok && filepath.IsAbs(v) {
				env = append(env, k+"="+v)
			}
		}
	}
	return env
}

func readAppFrame(r io.Reader, limit int) (map[string]json.RawMessage, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if int64(n) > int64(limit) {
		return nil, errAppFrameTooLarge
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	if !utf8.Valid(body) {
		return nil, errors.New("frame is not valid UTF-8")
	}
	var frame map[string]json.RawMessage
	if err := json.Unmarshal(body, &frame); err != nil {
		return nil, err
	}
	if frame == nil {
		return nil, errors.New("frame is not a JSON object")
	}
	return frame, nil
}

func marshalFrameJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	return b[:len(b)-1], nil
}

func validAppTicket(s string) bool {
	if len(s) == 0 || len(s) > appToolMaxTicket {
		return false
	}
	for i := range len(s) {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}
