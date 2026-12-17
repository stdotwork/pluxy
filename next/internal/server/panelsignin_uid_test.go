//go:build linux || darwin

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
	sameUser = func(peer, local netip.AddrPort) bool { return true }
	signedInKey(t, servePanel(m, panelSignInRequest(code)))
}
