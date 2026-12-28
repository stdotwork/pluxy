package manage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type CommandRun interface {
	Package() string
	Next() (host.CommandEvent, bool)
	Close()
}

type CommandError struct {
	Status       int
	Code         string
	Message      string
	RetryAfterMS int64
}

func (e *CommandError) Error() string { return e.Message }

func serveCommandRun(w http.ResponseWriter, r *http.Request, c Core) {
	body, ok := respond.Body(w, r, respond.MaxBody)
	if !ok {
		return
	}
	if !utf8.Valid(body) {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "request body is not valid UTF-8")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var req management.CommandRunRequest
	if !respond.ReadOptional(w, r, &req) {
		return
	}
	run, refusal := c.RunCommand(r.Context(), req)
	if refusal != nil {
		if refusal.RetryAfterMS > 0 {
			w.Header().Set("Retry-After", strconv.FormatInt((refusal.RetryAfterMS+999)/1000, 10))
		}
		respond.Error(w, refusal.Status, refusal.Code, refusal.Message)
		return
	}
	defer run.Close()
	defer context.AfterFunc(r.Context(), run.Close)()
	rc := http.NewResponseController(w)
	defer rc.SetWriteDeadline(time.Time{})
	if req.Stream {
		streamCommand(w, rc, run, req.Command)
		return
	}
	res := bufferCommand(run, req.Command)
	_ = rc.SetWriteDeadline(time.Now().Add(commandWriteWait))
	respond.JSON(w, http.StatusOK, res)
}

var commandWriteWait = time.Minute

func streamCommand(w http.ResponseWriter, rc *http.ResponseController, run CommandRun, name string) {
	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	send := func(line management.CommandOutput) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(commandWriteWait))
		return enc.Encode(line) == nil && rc.Flush() == nil
	}
	if !send(management.CommandOutput{Type: management.CommandStart, Package: run.Package(), Command: name}) {
		return
	}
	for {
		ev, ok := run.Next()
		if !ok {
			return
		}
		if !send(commandLine(ev)) {
			return
		}
		if ev.Type == protocol.TypeCommandExit || ev.Type == llm.EventError {
			return
		}
	}
}

func commandLine(ev host.CommandEvent) management.CommandOutput {
	switch ev.Type {
	case protocol.TypeCommandOut:
		return management.CommandOutput{Type: management.CommandOut, Text: ev.Text}
	case protocol.TypeCommandErr:
		return management.CommandOutput{Type: management.CommandErr, Text: ev.Text}
	case protocol.TypeCommandExit:
		return management.CommandOutput{Type: management.CommandExit, Code: ev.Code}
	}
	return management.CommandOutput{Type: management.CommandError, Error: &management.ErrorDetail{Code: ev.Error.Code, Message: ev.Error.Message}}
}

type capped struct {
	text      []byte
	truncated bool
}

func (c *capped) add(s string) {
	if c.truncated {
		return
	}
	room := management.MaxCommandOutput - len(c.text)
	if len(s) > room {
		for room > 0 && !utf8.RuneStart(s[room]) {
			room--
		}
		s, c.truncated = s[:room], true
	}
	c.text = append(c.text, s...)
}

func bufferCommand(run CommandRun, name string) management.CommandResult {
	res := management.CommandResult{Package: run.Package(), Command: name}
	var out, errs capped
	for {
		ev, ok := run.Next()
		if !ok {
			break
		}
		switch ev.Type {
		case protocol.TypeCommandOut:
			out.add(ev.Text)
		case protocol.TypeCommandErr:
			errs.add(ev.Text)
		case protocol.TypeCommandExit:
			res.ExitCode = ev.Code
		case llm.EventError:
			res.Failed = &management.ErrorDetail{Code: ev.Error.Code, Message: ev.Error.Message}
		}
		if ev.Type == protocol.TypeCommandExit || ev.Type == llm.EventError {
			break
		}
	}
	res.Out, res.Err, res.Truncated = string(out.text), string(errs.text), out.truncated || errs.truncated
	return res
}
