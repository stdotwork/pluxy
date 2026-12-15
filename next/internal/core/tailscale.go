package core

import (
	"net/http"
	"os"

	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/tailscale"
)

func (c *Core) handleTailscale(m *server.Management) {
	m.Handle("GET /tailscale", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, tailscale.Status(r.Context(), os.Getenv))
	})
}
