package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const fileImportWait = 45 * time.Second

const codeFileRequired = "file_required"

func (m *Management) importFile(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, respond.MaxBody)
		if err := r.ParseMultipartForm(respond.MaxBody); err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				respond.Error(w, http.StatusRequestEntityTooLarge, "invalid_request", "request body is too large")
				return
			}
			respond.Error(w, http.StatusBadRequest, codeFileRequired, "file required: send multipart/form-data with the credential file in the field file")
			return
		}
		defer r.MultipartForm.RemoveAll()
		if len(r.MultipartForm.File["file"]) > 1 {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "send one credential file in the field file, not several")
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			respond.Error(w, http.StatusBadRequest, codeFileRequired, "file required")
			return
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "failed to read file: "+err.Error())
			return
		}
		options := map[string]string{}
		for k, v := range r.URL.Query() {
			options[k] = strings.TrimSpace(v[0])
		}
		for k, v := range r.PostForm {
			if t := strings.TrimSpace(v[0]); t != "" {
				options[k] = t
			}
		}
		reply, ierr := m.ImportFile(r.Context(), name, data, options, nil)
		if ierr != nil {
			respond.JSON(w, ierr.Status, ierr.Body)
			return
		}
		respond.JSON(w, http.StatusOK, reply)
	}
}

type ImportError struct {
	Status  int
	Body    management.ErrorBody
	IDTaken bool
}

func (e *ImportError) Error() string { return e.Body.Error.Message }

func importError(status int, code, msg string) *ImportError {
	return &ImportError{Status: status, Body: management.ErrorBody{Error: management.ErrorDetail{Code: code, Message: msg}}}
}

type SetupImport struct {
	KeepIssuedAfter time.Time
	Account         string
}

func (m *Management) ImportFile(ctx context.Context, name string, data []byte, given map[string]string, setup *SetupImport) (map[string]any, *ImportError) {
	methods := m.creds.FileMethods(name)
	switch {
	case len(methods) == 0:
		return nil, importError(http.StatusNotFound, "not_found", "no installed extension takes this file")
	case len(methods) > 1:
		var claimers []string
		for _, f := range methods {
			claimers = append(claimers, f.Extension+" ("+f.Method.Method+")")
		}
		return nil, importError(http.StatusConflict, "conflict", "more than one login method takes this file: "+strings.Join(claimers, ", ")+"; turn off the extensions that should not")
	}
	method := methods[0]
	input := map[string]string{method.Method.File.Input: string(data)}
	options := map[string]string{}
	for _, o := range method.Method.File.Options {
		if v := given[o]; v != "" && o != method.Method.File.Input {
			options[o] = v
		}
	}
	read := maps.Clone(options)
	maps.Copy(read, input)

	ctx, cancel := context.WithTimeout(ctx, fileImportWait)
	defer cancel()
	fa, le := m.creds.ReadLoginFile(ctx, method, nil, read)
	if le != nil {
		return nil, fileRefusal(le)
	}
	id, onlyHere := fa.ID, given["only_here"] == "true"
	if setup != nil && setup.Account != "" && id != setup.Account {
		return nil, importError(http.StatusConflict, cred.CodeDifferentAccount, fmt.Sprintf("the file is signed in to account %q, not %q", id, setup.Account))
	}
	if _, ok := m.configured(id); ok {
		return nil, importError(http.StatusConflict, "in_config", fmt.Sprintf("account %q is set in core's config", id))
	}
	var existing *cred.Record
	for _, rec := range m.creds.Records() {
		if rec.ID == id {
			existing = &rec
			break
		}
	}
	if existing != nil {
		if existing.Extension != method.Extension {
			return nil, importError(http.StatusConflict, "conflict", fmt.Sprintf(
				"account %q exists and belongs to extension %s; remove it or import into another account", id, existing.Extension))
		}
		if fa, le = m.creds.ReadLoginFile(ctx, method, existing, read); le != nil {
			return nil, fileRefusal(le)
		}
		if fa.ID != id {
			return nil, importError(http.StatusBadGateway, llm.CodeExtensionProtocol, fmt.Sprintf(
				"extension %s read the file into account %q, then into %q", method.Extension, id, fa.ID))
		}
		if setup != nil && !setup.KeepIssuedAfter.IsZero() && existing.Usable() && existing.IssuedAt.After(setup.KeepIssuedAfter) {
			if onlyHere {
				if _, err := m.creds.SetOnlyHere(id, true); err != nil {
					return nil, credImportError(err)
				}
			}
			return map[string]any{"status": "ok", "account": id, "kept": true}, nil
		}
		if setup != nil && existing.Moving != nil && (onlyHere || existing.ToHome == "") {
			return nil, importError(http.StatusConflict, "conflict", fmt.Sprintf(
				"account %q is on its way to your home, which may have it already, so pluxy did not take this newer sign-in: that would cancel the move. "+
					"The move finishes once this pluxy reaches that home and your home confirms it; then try again. "+
					"To keep the account on this computer instead, cancel the move by signing in with pluxy account login %s, and remove the account on your home if it is there", id, id))
		}
	}
	req := cred.LoginRequest{
		Account:   route.Account{ID: id, Settings: fa.Settings},
		Extension: method.Extension,
		Method:    method.Method.Method,
		Input:     input,
		Label:     fa.Label,
		Reauth:    existing != nil,
		OnlyHere:  onlyHere,
		HoldHere:  setup != nil,
	}
	if existing != nil {
		req.Registration = existing.Registration
	}
	l, err := m.creds.StartLogin(ctx, req)
	if err != nil {
		return nil, credImportError(err)
	}
	if l.State == cred.LoginPending {
		_ = m.creds.CancelLogin(l.ID)
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if v, ok := m.creds.Login(l.ID); !ok || v.State != cred.LoginPending {
				break
			}
		}
		return nil, importError(http.StatusGatewayTimeout, llm.CodeUnavailable, "the login did not finish in time")
	}
	if l.State != cred.LoginDone {
		if setup != nil && setup.Account != "" && l.Error != nil && l.Error.Code == cred.CodeDifferentAccount {
			e := importError(http.StatusConflict, cred.CodeDifferentAccount, fmt.Sprintf("the file is signed in to a different account that pluxy would also call %q", id))
			e.IDTaken = true
			return nil, e
		}
		return nil, fileLoginFailure(l, fa)
	}
	reply := map[string]any{}
	for k, v := range fa.Reply {
		reply[k] = v
	}
	reply["status"], reply["account"] = "ok", id
	if l.MoveCancelled {
		reply["move_cancelled"] = true
	}
	return reply, nil
}

func fileRefusal(e *llm.Error) *ImportError {
	switch e.Code {
	case llm.CodeInvalidRequest:
		status := http.StatusBadRequest
		if e.Status == http.StatusConflict {
			status = http.StatusConflict
		}
		return importError(status, cmp.Or(e.ProviderCode, llm.CodeInvalidRequest), e.Message)
	case llm.CodeInternal:
		return importError(http.StatusInternalServerError, "internal", e.Message)
	default:
		return importError(http.StatusBadGateway, e.Code, e.Message)
	}
}

func fileLoginFailure(l cred.LoginView, fa *protocol.FileAccount) *ImportError {
	e := l.Error
	switch {
	case e == nil:
		return importError(http.StatusInternalServerError, llm.CodeInternal, fmt.Sprintf("the login ended %s", l.State))
	case e.Code == llm.CodeAuth && fa.AuthCode != "":
		return importError(http.StatusBadRequest, fa.AuthCode, strings.ReplaceAll(fa.AuthCode, "_", " ")+": "+e.Message)
	case e.Code == llm.CodeAuth:
		return importError(http.StatusBadRequest, llm.CodeAuth, e.Message)
	case e.Code == llm.CodeInvalidRequest, e.Code == cred.CodeDifferentAccount:
		return importError(http.StatusBadRequest, "invalid_request", e.Message)
	case e.Code == cred.CodeSameAccount:
		return importError(http.StatusConflict, "same_account", e.Message)
	case e.Code == llm.CodeInternal:
		return importError(http.StatusInternalServerError, "internal", e.Message)
	default:
		return importError(http.StatusBadGateway, e.Code, e.Message)
	}
}

func credImportError(err error) *ImportError {
	var running *cred.LoginRunningError
	var le *llm.Error
	switch {
	case errors.As(err, &running):
		e := importError(http.StatusConflict, "login_running", err.Error())
		e.Body.Error.Login = running.Login
		return e
	case errors.As(err, &le):
		return importError(http.StatusBadGateway, le.Code, le.Message)
	case errors.Is(err, cred.ErrNotFound):
		return importError(http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, cred.ErrInConfig):
		return importError(http.StatusConflict, "in_config", err.Error())
	case errors.Is(err, cred.ErrExists), errors.Is(err, cred.ErrConflict), errors.Is(err, cred.ErrStale):
		return importError(http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, cred.ErrChanged):
		return importError(http.StatusPreconditionFailed, "conflict", err.Error())
	case errors.Is(err, cred.ErrInvalid):
		return importError(http.StatusBadRequest, "invalid_request", err.Error())
	}
	return importError(http.StatusInternalServerError, "internal", err.Error())
}
