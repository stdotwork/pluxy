package core

import (
	"net/http"

	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

func (c *Core) StopAsked() <-chan struct{} { return c.stopAsked }

func (c *Core) handleStop(m *server.Management) {
	m.Handle("POST /stop", func(w http.ResponseWriter, r *http.Request) {
		if !server.FromThisMachine(r) {
			respond.Error(w, http.StatusForbidden, "local_only", "core stops only when asked from the machine it runs on: it would have no way to start again from there")
			return
		}
		respond.JSON(w, http.StatusAccepted, management.StopReply{Stopping: true})
		c.stopOnce.Do(func() { close(c.stopAsked) })
	})
}
