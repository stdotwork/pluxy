package core

import (
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"log"
	"net/http"

	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

func (c *Core) handleRequests(m *server.Management) {
	m.Handle("GET /requests", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, management.RequestsReply{Requests: c.requests.List(), UploadLink: c.requests.UploadLink()})
	})
	m.Handle("POST /requests/{trace}/cancel", func(w http.ResponseWriter, r *http.Request) {
		v, ok := c.requests.Cancel(r.PathValue("trace"))
		if !ok {
			respond.Error(w, http.StatusNotFound, "not_found", "no request with this trace ID is being served")
			return
		}
		log.Printf("management: request %s cancelled by an operator through the management API, from %s", v.ID, server.ClientIP(r))
		respond.JSON(w, http.StatusOK, management.RequestReply{Request: v})
	})
}
