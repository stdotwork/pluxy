package server

import (
	"net/http"

	"github.com/stdotwork/pluxy/next/internal/quotasource"
	"github.com/stdotwork/pluxy/next/llm"
)

const QuotaPath = "/v0/quota"

var errQuotaKey = &llm.Error{Code: llm.CodeAuth, Status: http.StatusUnauthorized, ProviderCode: "invalid_api_key",
	Message: "this route takes a quota key, not a client key: make one with pluxy key quota add"}

func serveQuota(mux *http.ServeMux, src Source, keys *throttle) {
	mux.HandleFunc(QuotaPath, accessLog(refuseQuotaMethod))
	mux.HandleFunc("GET "+QuotaPath, accessLog(func(w http.ResponseWriter, r *http.Request) {
		g, release := src.Acquire()
		defer release()
		if e := keys.refusedUnless(g.Config, r, false, g.Config.isQuotaKey); e != nil {
			if e == errClientKey && g.Config.isClientKey(clientToken(r, false)) {
				e = errQuotaKey
				w.Header().Set("X-Should-Retry", "false")
			}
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

func refuseQuotaMethod(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "GET, HEAD")
	chatFormat.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusMethodNotAllowed, ProviderCode: "method_not_allowed",
		Message: QuotaPath + " takes GET, not " + r.Method})
}
