package manage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"

	"github.com/stdotwork/pluxy/internal/events"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/procmem"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

type Core interface {
	Status() management.Status
	Reload(why string) error
	Packages() []management.Package
	Registries(ctx context.Context) []management.Registry
	Install(ctx context.Context, req management.InstallRequest) (management.Package, error)
	InstallUpload(ctx context.Context, body io.Reader, req management.InstallRequest) (management.Package, error)
	SetEnabled(id string, enabled bool) (management.Package, error)
	ModelClash(id string) string
	Keep(id string) (management.Package, error)
	RemovePackage(id string, onlyTrial bool) error
	ServedModels(ctx context.Context) []route.ServedModel
	Strategies() management.StrategiesReply
	RefreshModels(ctx context.Context, account string) (management.RefreshModelsReply, bool)
	Events() *events.Bus
	Notifications() []management.Notification
	Commands() []management.Command
	RunCommand(ctx context.Context, req management.CommandRunRequest) (CommandRun, *CommandError)
}

func withMemory(s management.Status) management.Status {
	pids := []int{os.Getpid()}
	for _, x := range s.Extensions {
		if x.PID != 0 {
			pids = append(pids, x.PID)
		}
	}
	held := procmem.Resident(pids)
	s.MemoryBytes = held[os.Getpid()]
	for i := range s.Extensions {
		s.Extensions[i].MemoryBytes = held[s.Extensions[i].PID]
	}
	return s
}

func Register(m *server.Management, c Core) {
	m.Handle("GET /status", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, withMemory(c.Status()))
	})
	m.Handle("POST /reload", func(w http.ResponseWriter, r *http.Request) {
		code := http.StatusOK
		if err := c.Reload("management API"); err != nil {
			code = http.StatusUnprocessableEntity
		}
		respond.JSON(w, code, c.Status())
	})
	m.Handle("GET /packages", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, management.PackagesReply{Packages: c.Packages()})
	})
	m.Handle("GET /registries", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, management.RegistriesReply{Registries: c.Registries(r.Context())})
	})
	m.Handle("POST /packages", func(w http.ResponseWriter, r *http.Request) {
		var req management.InstallRequest
		if !respond.ReadJSON(w, r, &req) {
			return
		}
		src, err := InstallSource(req)
		if err != nil {
			WritePackage(w, management.Package{}, err)
			return
		}
		if src.Local() && !server.FromThisMachine(r) {
			respond.Error(w, http.StatusForbidden, "local_only", fmt.Sprintf("a %s source is read on core's machine, so core takes it only from a client on that machine: build a package file with pluxy-pack and upload it (POST /packages/upload, or pluxy ext install <file>)", src.Kind))
			return
		}
		v, err := c.Install(r.Context(), req)
		WriteInstalled(w, v, err, c.ModelClash)
	})
	m.Handle("POST /packages/upload", func(w http.ResponseWriter, r *http.Request) {
		req, err := uploadRequest(r.URL.Query())
		if err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		if r.ContentLength > packages.MaxArchive {
			respond.Error(w, http.StatusRequestEntityTooLarge, "invalid_request", fmt.Sprintf("the package file is larger than the %d MiB core takes", packages.MaxArchive>>20))
			return
		}
		v, err := c.InstallUpload(r.Context(), r.Body, req)
		if errors.Is(err, packages.ErrTooLarge) {
			respond.Error(w, http.StatusRequestEntityTooLarge, "invalid_request", err.Error())
			return
		}
		WriteInstalled(w, v, err, c.ModelClash)
	})
	for verb, enabled := range map[string]bool{"enable": true, "disable": false} {
		m.Handle("POST /packages/{publisher}/{name}/"+verb, func(w http.ResponseWriter, r *http.Request) {
			v, err := c.SetEnabled(PackageID(r), enabled)
			WriteInstalled(w, v, err, c.ModelClash)
		})
	}
	m.Handle("POST /packages/{publisher}/{name}/keep", func(w http.ResponseWriter, r *http.Request) {
		v, err := c.Keep(PackageID(r))
		WritePackage(w, v, err)
	})
	m.Handle("DELETE /packages/{publisher}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := c.RemovePackage(PackageID(r), r.URL.Query().Get("trial") == "true"); err != nil {
			WritePackage(w, management.Package{}, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	m.Handle("GET /events", func(w http.ResponseWriter, r *http.Request) {
		serveEvents(w, r, c.Events())
	})
	m.Handle("GET /notifications", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, management.NotificationsReply{Notifications: c.Notifications()})
	})
	m.Handle("GET /models", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, management.ModelsReply{Models: c.ServedModels(r.Context())})
	})
	m.Handle("GET /routing/strategies", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.Strategies())
	})
	m.Handle("GET /extensions/commands", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, management.CommandsReply{Commands: c.Commands()})
	})
	m.Handle("POST /extensions/commands/run", func(w http.ResponseWriter, r *http.Request) {
		serveCommandRun(w, r, c)
	})
	m.Handle("POST /models/refresh", func(w http.ResponseWriter, r *http.Request) {
		var req management.RefreshModelsRequest
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		reply, ok := c.RefreshModels(r.Context(), req.Account)
		if !ok {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no account %q", req.Account))
			return
		}
		respond.JSON(w, http.StatusOK, reply)
	})
}

func InstallSource(req management.InstallRequest) (packages.Source, error) {
	if req.Source == nil {
		return packages.Source{Kind: packages.SourceRegistry, ID: req.ID, Registry: req.Registry}, nil
	}
	if req.ID != "" || req.Registry != "" {
		return packages.Source{}, fmt.Errorf("%w: give the package in source, not in id or registry", ErrInvalidInstall)
	}
	if err := req.Source.Check(); err != nil {
		return packages.Source{}, fmt.Errorf("%w: %v", ErrInvalidInstall, err)
	}
	return *req.Source, nil
}

func uploadRequest(q url.Values) (management.InstallRequest, error) {
	req := management.InstallRequest{ID: q.Get("id"), Version: q.Get("version")}
	for name := range q {
		switch name {
		case "id", "version":
		case "expect_sha256":
			req.ExpectSHA256 = q.Get(name)
		case "enable", "replace", "allow_unverified", "trial":
			v := q.Get(name)
			if v != "true" && v != "false" {
				return req, fmt.Errorf("%s=%q: give true or false", name, v)
			}
			on := v == "true"
			switch name {
			case "enable":
				req.Enable = on
			case "replace":
				req.Replace = on
			case "trial":
				req.Trial = on
			default:
				req.AllowUnverified = on
			}
		default:
			return req, fmt.Errorf("POST /packages/upload takes no %s parameter", name)
		}
	}
	return req, nil
}
