package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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
	addressesReused    = 5 * time.Second
	shareOptionsBytes  = 64 << 10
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
	return c.network.ForDevices(ctx, addressesReused)
}

func (c *Core) handleNetwork(m *server.Management) {
	m.Handle("GET /network", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.network.Status(r.Context()))
	})
	share := func(w http.ResponseWriter, r *http.Request, change func(network.Sharer) error) {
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
		err := change(sharer)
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
		share(w, r, func(s network.Sharer) error {
			options, err := shareOptions(w, r)
			if err != nil {
				return err
			}
			return s.Share(r.Context(), options)
		})
	})
	m.Handle("DELETE /network/{method}/share", func(w http.ResponseWriter, r *http.Request) {
		share(w, r, func(s network.Sharer) error { return s.Unshare(r.Context()) })
	})
}

func shareOptions(w http.ResponseWriter, r *http.Request) (json.RawMessage, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, shareOptionsBytes))
	options := json.RawMessage(bytes.TrimSpace(raw))
	var object map[string]json.RawMessage
	switch {
	case err != nil:
		return nil, &network.Refusal{Status: http.StatusBadRequest, Problem: management.NetworkProblem{Code: "invalid_request",
			Message: "the share options could not be read: " + err.Error(), Fix: "send at most 64 KiB of share options"}}
	case len(options) > 0 && json.Unmarshal(options, &object) != nil:
		return nil, &network.Refusal{Status: http.StatusBadRequest, Problem: management.NetworkProblem{Code: "invalid_request",
			Message: "the share options are not a JSON object.", Fix: "send a JSON object, such as {}, or no body"}}
	}
	return options, nil
}

func SharedMethods(configPath string) []string {
	if _, err := os.Stat(filepath.Join(StateDir(configPath), tailscaleShareFile)); err == nil {
		return []string{management.NetworkTailscale}
	}
	return nil
}
