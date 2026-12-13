package server

import (
	"net/http"

	"github.com/stdotwork/pluxy/next/internal/quotasource"
)

const QuotaPath = "/v0/quota"

func serveQuota(mux *http.ServeMux, src Source, keys *throttle) {
	mux.HandleFunc("GET "+QuotaPath, accessLog(func(w http.ResponseWriter, r *http.Request) {
		g, release := src.Acquire()
		defer release()
		if e := keys.refusedUnless(g.Config, r, false, g.Config.isQuotaKey); e != nil {
			chatFormat.writeError(w, e)
			return
		}
		reply := quotasource.Empty()
		if g.Quota != nil {
			reply = g.Quota()
		}
		w.Header().Set("Cache-Control", "no-store")
		writeList(w, http.StatusOK, reply)
	}))
}
