package manage

import (
	"errors"
	"net/http"

	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

var (
	ErrNotStarted     = errors.New("not applied")
	ErrInvalidInstall = errors.New("invalid install request")
	ErrInvalidID      = errors.New("invalid package ID")
	ErrTooManyUploads = errors.New("too many uploads")
)

func PackageID(r *http.Request) string { return r.PathValue("publisher") + "/" + r.PathValue("name") }

func WriteInstalled(w http.ResponseWriter, v management.Package, err error, notice func(id string) string) {
	if err == nil {
		respond.JSON(w, http.StatusOK, management.PackageReply{Package: v, Notice: notice(v.ID)})
		return
	}
	WritePackage(w, v, err)
}

func WritePackage(w http.ResponseWriter, v management.Package, err error) {
	if err == nil {
		respond.JSON(w, http.StatusOK, management.PackageReply{Package: v})
		return
	}
	var gate *packages.UnverifiedError
	if errors.As(err, &gate) {
		respond.JSON(w, http.StatusConflict, management.GateReply{Error: map[string]string{"code": "unverified", "message": err.Error()}, Gate: gate.Gate})
		return
	}
	code, kind := http.StatusInternalServerError, "internal"
	switch {
	case errors.Is(err, ErrInvalidInstall), errors.Is(err, ErrInvalidID):
		code, kind = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, ErrTooManyUploads):
		code, kind = http.StatusTooManyRequests, "rate_limit"
	case errors.Is(err, packages.ErrNotFound):
		code, kind = http.StatusNotFound, "not_found"
	case errors.Is(err, packages.ErrRefused), errors.Is(err, ErrNotStarted):
		code, kind = http.StatusUnprocessableEntity, "refused"
	case errors.Is(err, packages.ErrChanged):
		code, kind = http.StatusConflict, "changed"
	case errors.Is(err, packages.ErrConflict):
		code, kind = http.StatusConflict, "conflict"
	case errors.Is(err, packages.ErrFetch):
		code, kind = http.StatusBadGateway, "fetch_failed"
	}
	body := map[string]any{"error": map[string]string{"code": kind, "message": err.Error()}}
	if v.ID != "" {
		body["package"] = v
	}
	respond.JSON(w, code, body)
}
