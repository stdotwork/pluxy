package core

import (
	"fmt"
	"net"
	"net/http"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

func (c *Core) StopAsked() <-chan struct{} { return c.stopAsked }

func (c *Core) RestartAsked() <-chan struct{} { return c.restartAsked }

func (c *Core) RestartMoves() bool {
	snap := c.cur.Load()
	return c.Status().ListenAfterRestart != "" || snap.fileTLS != snap.Config.TLS
}

func (c *Core) SetCanRestart(on bool) { c.canRestart.Store(on) }

type computerStart struct {
	starts  bool
	command string
}

func (c *Core) SetStartsWithComputer(starts bool, command string) {
	c.computerStart.Store(&computerStart{starts: starts, command: command})
}

func (c *Core) SetInheritedListen(on bool) { c.inheritedListen.Store(on) }

func (c *Core) handleStop(m *server.Management) {
	m.Handle("POST /stop", func(w http.ResponseWriter, r *http.Request) {
		if !server.FromThisMachine(r) {
			respond.Error(w, http.StatusForbidden, "local_only", "core stops only when asked from the machine it runs on: it would have no way to start again from there")
			return
		}
		respond.JSON(w, http.StatusAccepted, management.StopReply{Stopping: true})
		c.stopOnce.Do(func() { close(c.stopAsked) })
	})
	m.Handle("POST /restart", func(w http.ResponseWriter, r *http.Request) {
		if !c.canRestart.Load() {
			respond.Error(w, http.StatusConflict, "conflict", "this pluxy is run by another program, which must restart it")
			return
		}
		b, err := private.ReadFile(c.opts.ConfigPath)
		if err != nil {
			respond.Error(w, http.StatusUnprocessableEntity, "refused", fmt.Sprintf("the config file cannot be read for a restart: %v", err))
			return
		}
		cfg, err := server.ParseConfig(b, c.opts.ConfigPath)
		if err != nil {
			respond.Error(w, http.StatusUnprocessableEntity, "refused", fmt.Sprintf("the config file cannot be loaded for a restart: %s", c.scrub(err.Error(), b)))
			return
		}
		if cfg.TLS.Enable {
			if err := cfg.TLS.Check(); err != nil {
				respond.Error(w, http.StatusUnprocessableEntity, "refused", fmt.Sprintf("the tls for the next start does not load: %v", err))
				return
			}
		}
		if cfg.Listen != "" && c.boundOnPort(cfg.Listen) == "" {
			ln, err := net.Listen("tcp", cfg.Listen)
			if err != nil {
				respond.Error(w, http.StatusUnprocessableEntity, "refused", fmt.Sprintf("pluxy would not start: it cannot listen on %s: %v", cfg.Listen, err))
				return
			}
			ln.Close()
		}
		respond.JSON(w, http.StatusAccepted, management.RestartReply{Restarting: true, Listen: cfg.Listen})
		c.restartOnce.Do(func() { close(c.restartAsked) })
	})
}
