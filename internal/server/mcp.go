package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/internal/agenttools"
	"github.com/stdotwork/pluxy/internal/mcpserver"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const MCPPath = "/mcp"

func serveMCP(mux *http.ServeMux, src Source, keys *throttle) {
	mux.HandleFunc(MCPPath, accessLog(func(w http.ResponseWriter, r *http.Request) {
		if mcpserver.HasOrigin(r) {
			mcpserver.WriteError(w, http.StatusForbidden, mcpserver.CodeInvalidRequest, "a request with an Origin header, which a web page sends, is refused: "+MCPPath+" is for MCP clients, which send none")
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			mcpserver.WriteError(w, http.StatusMethodNotAllowed, mcpserver.CodeInvalidRequest, MCPPath+" takes POST, not "+r.Method+": pluxy keeps no session and opens no stream")
			return
		}
		g, release := src.Acquire()
		defer release()
		if !agentKeyRight(w, g.Config, r, keys) {
			return
		}
		if g.AgentTools == nil {
			mcpserver.WriteError(w, http.StatusServiceUnavailable, mcpserver.CodeInvalidRequest, "this core does not serve its agent tools")
			return
		}
		pause := g.KeyID != nil && g.Config.AgentPause[g.KeyID(clientToken(r, false))]
		tools := &mcpserver.Server{Management: g.AgentTools(r), Offer: func(name string) bool { return agenttools.IsRemote(name) || pause && name == "pause_account" }, Remote: true}
		if pause {
			tools.Management = allowPause{tools.Management}
		}
		tools.Post(w, r)
	}))
}

func agentKeyRight(w http.ResponseWriter, cfg *Config, r *http.Request, keys *throttle) bool {
	token := clientToken(r, false)
	if token == "" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="pluxy"`)
		mcpserver.WriteError(w, http.StatusUnauthorized, mcpserver.CodeInvalidRequest, "missing agent key: send it as Authorization: Bearer <key> (pluxy key agent add makes one)")
		return false
	}
	right := cfg.isAgentKey(token)
	if g := keys.counted(r); g != nil {
		if left := g.record(sent(token), right, "agent keys"); left > 0 {
			wait := llm.WholeSeconds(left)
			w.Header().Set("Retry-After", strconv.FormatInt(int64(wait.Seconds()), 10))
			mcpserver.WriteError(w, http.StatusTooManyRequests, mcpserver.CodeInvalidRequest, fmt.Sprintf("too many failed agent keys from this address; try again in %s", wait))
			return false
		}
	}
	if right {
		return true
	}
	message := "invalid agent key"
	if cfg.isClientKey(token) || cfg.isQuotaKey(token) {
		message = "this route takes an agent key, not a client key or a quota key: make one with pluxy key agent add"
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="pluxy", error="invalid_token"`)
	mcpserver.WriteError(w, http.StatusUnauthorized, mcpserver.CodeInvalidRequest, message)
	return false
}

type allowPause struct{ mcpserver.Management }
type pausePath struct{}

func (p allowPause) Call(ctx context.Context, method, path string, q url.Values, in, out any) ([]byte, error) {
	if method == http.MethodPatch {
		if patch, ok := in.(management.AccountPatch); ok && patch.Disabled != nil && *patch.Disabled && patch.DisabledUntil == nil && patch.OnlyHere == nil && patch.OnlyIf == nil {
			ctx = context.WithValue(ctx, pausePath{}, path)
		}
	}
	return p.Management.Call(ctx, method, path, q, in, out)
}

func IsAgentPause(req *http.Request) bool {
	path, ok := req.Context().Value(pausePath{}).(string)
	if !ok || req.Method != http.MethodPatch || req.URL.RawQuery != "" || req.URL.EscapedPath() != management.Prefix+path {
		return false
	}
	id, ok := strings.CutPrefix(path, "/accounts/")
	return ok && id != "" && id != "." && id != ".." && !strings.Contains(id, "/")
}
