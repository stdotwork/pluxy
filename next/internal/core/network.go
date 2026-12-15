package core

import (
	"net"
	"net/http"
	"os"

	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/network"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/tailscale"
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
	c.network = network.Methods{
		network.Local{Listen: c.networkListen, Interfaces: net.InterfaceAddrs, DualStack: dualStack},
		tailscale.NewMethod(os.Getenv, c.networkListen, dualStack),
	}
}

func (c *Core) handleNetwork(m *server.Management) {
	m.Handle("GET /network", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.network.Status(r.Context()))
	})
}
