//go:build linux || darwin || windows

package server

import (
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestAPanelCodeIsRefusedWhenNoOwnerIsFoundForTheConnection(t *testing.T) {
	m, _ := panelManagement(t)
	sameUser = openedByThisUser
	code := issuePanelCode(t, m)
	w := servePanel(m, panelSignInRequest(code))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"local_only"`) {
		t.Errorf("a connection no socket table lists: %d %s, want 403 local_only", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "could not tell which user opened this connection") {
		t.Errorf("a connection no socket table lists: %s, want it to say pluxy could not tell which user opened it", w.Body)
	}
	sameUser = func(peer, local netip.AddrPort) connUser { return connUserThis }
	signedInKey(t, servePanel(m, panelSignInRequest(code)))
}
