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

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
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
		methods := m.creds.FileMethods(name)
		switch {
		case len(methods) == 0:
			respond.Error(w, http.StatusNotFound, "not_found", "no installed extension takes this file")
			return
		case len(methods) > 1:
			var claimers []string
			for _, f := range methods {
				claimers = append(claimers, f.Extension+" ("+f.Method.Method+")")
			}
			respond.Error(w, http.StatusConflict, "conflict", "more than one login method takes this file: "+strings.Join(claimers, ", ")+"; turn off the extensions that should not")
			return
		}
		method := methods[0]
		input := map[string]string{method.Method.File.Input: string(data)}
		options := map[string]string{}
		for _, o := range method.Method.File.Options {
			v := strings.TrimSpace(r.PostFormValue(o))
			if v == "" {
				v = strings.TrimSpace(r.URL.Query().Get(o))
			}
			if v != "" && o != method.Method.File.Input {
				options[o] = v
			}
		}
		read := maps.Clone(options)
		maps.Copy(read, input)

		ctx, cancel := context.WithTimeout(r.Context(), fileImportWait)
		defer cancel()
		fa, le := m.creds.ReadLoginFile(ctx, method, nil, read)
		if le != nil {
			writeFileRefusal(w, le)
			return
		}
		id := fa.ID
		if _, ok := m.configured(id); ok {
			respond.Error(w, http.StatusConflict, "in_config", fmt.Sprintf("account %q is set in core's config", id))
			return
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
				respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf(
					"account %q exists and belongs to extension %s; remove it or import into another account", id, existing.Extension))
				return
			}
			if fa, le = m.creds.ReadLoginFile(ctx, method, existing, read); le != nil {
				writeFileRefusal(w, le)
				return
			}
			if fa.ID != id {
				respond.Error(w, http.StatusBadGateway, llm.CodeExtensionProtocol, fmt.Sprintf(
					"extension %s read the file into account %q, then into %q", method.Extension, id, fa.ID))
				return
			}
		}
		req := cred.LoginRequest{
			Account:   route.Account{ID: id, Settings: fa.Settings},
			Extension: method.Extension,
			Method:    method.Method.Method,
			Input:     input,
			Label:     fa.Label,
			Reauth:    existing != nil,
		}
		if existing != nil {
			req.Registration = existing.Registration
		}
		l, err := m.creds.StartLogin(ctx, req)
		if err != nil {
			writeCredError(w, err)
			return
		}
		if l.State == cred.LoginPending {
			_ = m.creds.CancelLogin(l.ID)
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				if v, ok := m.creds.Login(l.ID); !ok || v.State != cred.LoginPending {
					break
				}
			}
			respond.Error(w, http.StatusGatewayTimeout, llm.CodeUnavailable, "the login did not finish in time")
			return
		}
		if l.State != cred.LoginDone {
			writeFileLoginFailure(w, l, fa)
			return
		}
		reply := map[string]any{}
		for k, v := range fa.Reply {
			reply[k] = v
		}
		reply["status"], reply["account"] = "ok", id
		respond.JSON(w, http.StatusOK, reply)
	}
}

func writeFileRefusal(w http.ResponseWriter, e *llm.Error) {
	switch e.Code {
	case llm.CodeInvalidRequest:
		status := http.StatusBadRequest
		if e.Status == http.StatusConflict {
			status = http.StatusConflict
		}
		respond.Error(w, status, cmp.Or(e.ProviderCode, llm.CodeInvalidRequest), e.Message)
	case llm.CodeInternal:
		respond.Error(w, http.StatusInternalServerError, "internal", e.Message)
	default:
		respond.Error(w, http.StatusBadGateway, e.Code, e.Message)
	}
}

func writeFileLoginFailure(w http.ResponseWriter, l cred.LoginView, fa *protocol.FileAccount) {
	e := l.Error
	switch {
	case e == nil:
		respond.Error(w, http.StatusInternalServerError, llm.CodeInternal, fmt.Sprintf("the login ended %s", l.State))
	case e.Code == llm.CodeAuth && fa.AuthCode != "":
		respond.Error(w, http.StatusBadRequest, fa.AuthCode, strings.ReplaceAll(fa.AuthCode, "_", " ")+": "+e.Message)
	case e.Code == llm.CodeAuth:
		respond.Error(w, http.StatusBadRequest, llm.CodeAuth, e.Message)
	case e.Code == llm.CodeInvalidRequest, e.Code == cred.CodeDifferentAccount:
		respond.Error(w, http.StatusBadRequest, "invalid_request", e.Message)
	case e.Code == llm.CodeInternal:
		respond.Error(w, http.StatusInternalServerError, "internal", e.Message)
	default:
		respond.Error(w, http.StatusBadGateway, e.Code, e.Message)
	}
}
