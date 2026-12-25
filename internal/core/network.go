package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/network"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/tailscale"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
)

const (
	tailscaleShareFile = "tailscale-share.json"
	addressesWithin    = 2 * time.Second
	addressesReused    = 5 * time.Second
	shareOptionsBytes  = 64 << 10
	peersWithin        = 10 * time.Second
)

func (c *Core) networkListen() (string, bool) {
	cfg := c.Config()
	if bound := c.takenBound(cfg.Listen); bound != "" {
		return bound, cfg.TLS.Enable
	}
	if bound := c.ListenAddr(); bound != "" {
		return bound, cfg.TLS.Enable
	}
	return c.setupCoreTarget()
}

func networkMethods(configPath string, getenv func(string) string, listen func() (string, bool), shown func(string) string, logf func(string, ...any), shareEnded func()) network.Methods {
	dualStack := wildcardDualStack()
	var ms network.Methods
	ms = network.Methods{
		network.Local{Listen: listen, Shown: shown, Interfaces: thismachine.NetworkAddrs, DualStack: dualStack, Encrypted: func(ctx context.Context, a netip.Addr, within time.Duration) bool {
			return ms.EncryptsWithin(ctx, a, within)
		}},
		tailscale.NewMethod(tailscale.Options{
			Getenv:     getenv,
			Listen:     listen,
			DualStack:  dualStack,
			ShareFile:  filepath.Join(StateDir(configPath), tailscaleShareFile),
			Logf:       logf,
			ShareEnded: shareEnded,
		}),
	}
	return ms
}

func (c *Core) startNetwork() {
	c.network = networkMethods(c.opts.ConfigPath, os.Getenv, c.networkListen, c.shownListen, log.Printf, c.home.EndLocallyProxied)
	for _, m := range c.network {
		if r, ok := m.(interface{ Run(context.Context) }); ok {
			c.bgWG.Add(1)
			go func() {
				defer c.bgWG.Done()
				r.Run(c.bgCtx)
			}()
		}
	}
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
		c.pokeAddresses()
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
	m.Handle("GET /link/homes", func(w http.ResponseWriter, r *http.Request) {
		if writeLinkError(w, c.node.CanLink(), "home") {
			return
		}
		respond.JSON(w, http.StatusOK, c.homesNearby(r.Context()))
	})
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
		return nil, &network.Refusal{Status: http.StatusBadRequest, Problem: management.NetworkProblem{Code: management.TailscaleProblemInvalidOptions,
			Message: "the share options could not be read: " + err.Error(), Fix: "send at most 64 KiB of share options"}}
	case len(options) > 0 && (json.Unmarshal(options, &object) != nil || object == nil):
		return nil, &network.Refusal{Status: http.StatusBadRequest, Problem: management.NetworkProblem{Code: management.TailscaleProblemInvalidOptions,
			Message: "the share options are not a JSON object.", Fix: "send a JSON object, such as {}, or no body"}}
	}
	return options, nil
}

type Share struct {
	ID, Label string
	network.Shared
}

func stoppedCoreNetwork(configPath string, getenv func(string) string) network.Methods {
	return networkMethods(configPath, getenv, func() (string, bool) { return "", false }, nil, nil, nil)
}

func Shares(configPath string, getenv func(string) string) []Share {
	var out []Share
	for _, m := range stoppedCoreNetwork(configPath, getenv) {
		if s, ok := m.(network.Sharer); ok {
			if sh, ok := s.Shared(); ok {
				out = append(out, Share{ID: m.ID(), Label: m.Label(), Shared: sh})
			}
		}
	}
	return out
}

func UnshareStopped(ctx context.Context, configPath string, getenv func(string) string, id string) error {
	m, ok := stoppedCoreNetwork(configPath, getenv).Find(id)
	if !ok {
		return errors.New("no network method " + id)
	}
	s, ok := m.(network.Sharer)
	if !ok {
		return errors.New(m.Label() + " cannot share core")
	}
	return s.Unshare(ctx)
}

func (c *Core) homesNearby(ctx context.Context) management.HomesNearby {
	sctx, cancel := context.WithTimeout(ctx, peersWithin)
	st := c.network.Status(sctx)
	cancel()
	return network.FindHomes(ctx, st, c.network.Encrypts, c.coreID, network.StandardProbing())
}
