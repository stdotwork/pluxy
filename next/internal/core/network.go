package core

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/network"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/tailscale"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	tailscaleShareFile = "tailscale-share.json"
	addressesWithin    = 2 * time.Second
)

func (c *Core) networkListen() (string, bool) {
	listen := c.ListenAddr()
	if listen == "" {
		listen, _ = c.setupCoreTarget()
	}
	return listen, c.Config().TLS.Enable
}

func (c *Core) startNetwork() {
	dualStack := wildcardDualStack()
	ts := tailscale.NewMethod(tailscale.Options{
		Getenv:    os.Getenv,
		Listen:    c.networkListen,
		Forward:   c.setupCoreTarget,
		DualStack: dualStack,
		ShareFile: filepath.Join(StateDir(c.opts.ConfigPath), tailscaleShareFile),
		Logf:      log.Printf,
	})
	c.network = network.Methods{
		network.Local{Listen: c.networkListen, Interfaces: net.InterfaceAddrs, DualStack: dualStack},
		ts,
	}
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		ts.Run(c.bgCtx)
	}()
}

func (c *Core) homeAddresses(ctx context.Context) management.HomeAddresses {
	ctx, cancel := context.WithTimeout(ctx, addressesWithin)
	defer cancel()
	return network.ForDevices(c.network.Status(ctx))
}

func (c *Core) handleNetwork(m *server.Management) {
	m.Handle("GET /network", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.network.Status(r.Context()))
	})
	share := func(w http.ResponseWriter, r *http.Request, change func(network.Sharer, context.Context) error) {
		id := r.PathValue("method")
		found, ok := c.network.Find(id)
		if !ok {
			respond.Error(w, http.StatusNotFound, "not_found", "no network method "+id+": pluxy network lists them")
			return
		}
		sharer, ok := found.(network.Sharer)
		if !ok {
			respond.Error(w, http.StatusUnprocessableEntity, "unsupported", found.Label()+" cannot share core; pluxy network says how other computers reach core through it")
			return
		}
		err := change(sharer, r.Context())
		var refused *network.Refusal
		switch {
		case errors.As(err, &refused):
			respond.JSON(w, refused.Status, map[string]any{"error": refused.Problem})
		case err != nil:
			respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
		default:
			respond.JSON(w, http.StatusOK, network.StatusOf(r.Context(), sharer))
		}
	}
	m.Handle("POST /network/{method}/share", func(w http.ResponseWriter, r *http.Request) {
		share(w, r, network.Sharer.Share)
	})
	m.Handle("DELETE /network/{method}/share", func(w http.ResponseWriter, r *http.Request) {
		share(w, r, network.Sharer.Unshare)
	})
}
