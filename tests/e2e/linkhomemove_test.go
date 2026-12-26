package e2e

import (
	"net/http"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/management"
)

func joinCodeOf(t *testing.T, home linkCore, computers int) string {
	t.Helper()
	var made mgmt.JoinCodeReply
	if code := manage(t, home.base, http.MethodPost, "/devices/codes", mgmt.MakeJoinCodeRequest{Computers: computers, Address: home.base}, &made); code != http.StatusOK {
		t.Fatalf("making a join code: status %d", code)
	}
	return made.Join
}

func TestAHomeMovesToAnotherComputerWithItsSignInsAndDevicesFollow(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	old, next, dev := oauthLinkCore(t), oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, old.base, srv, "mine")
	linkDevice(t, old, dev)

	spent := joinCodeOf(t, next, 1)
	if status := manage(t, next.base, http.MethodDelete, "/devices/linking", nil, nil); status != http.StatusOK {
		t.Fatalf("ending the code: status %d", status)
	}
	if status := manage(t, old.base, http.MethodPost, "/home/move", mgmt.MoveHomeRequest{Join: spent}, nil); status != http.StatusConflict {
		t.Fatalf("a move with an ended code: status %d, want 409", status)
	}
	join := joinCodeOf(t, next, 2)
	var seen mgmt.MoveHomeReply
	if status := manage(t, old.base, http.MethodPost, "/home/move", mgmt.MoveHomeRequest{Join: join, Check: true}, &seen); status != http.StatusOK || seen.Moved || !seen.SignInsTravel || seen.Home.Name == "" {
		t.Fatalf("checking the move: status %d, %+v", status, seen)
	}
	if got := old.devices(t).Devices; len(got) != 1 || old.linkStatus(t).State != mgmt.LinkNone {
		t.Fatalf("a refused move and a check left the old home with %+v, want its device", got)
	}

	var moved mgmt.MoveHomeReply
	if status := manage(t, old.base, http.MethodPost, "/home/move", mgmt.MoveHomeRequest{Join: join}, &moved); status != http.StatusOK || !moved.Moved || len(moved.Unlinked) != 1 || len(moved.SignIns) != 1 {
		t.Fatalf("the move: status %d, %+v", status, moved)
	}
	lendsBack(t, next, old, "mine")
	within(t, 30*time.Second, "the device hears that your home moved", func() bool {
		s := dev.linkStatus(t)
		return s.State == mgmt.LinkNone && s.Ended != nil && s.Ended.MovedTo == moved.Home.Name
	})

	if status := manage(t, dev.base, http.MethodPost, "/link", mgmt.LinkToHomeRequest{Address: join}, nil); status != http.StatusOK {
		t.Fatalf("the device joins the new home with the same code: status %d", status)
	}
	within(t, 60*time.Second, "your new home lends the sign-in to the device", func() bool { return dev.sources(t)["mine"] == "home" })
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device after the home moved: status %d", status)
	}
	var all mgmt.HomeComputers
	if status := manage(t, dev.base, http.MethodGet, "/link/computers", nil, &all); status != http.StatusOK || len(all.Computers) != 2 || !all.Computers[0].Home {
		t.Fatalf("the device sees status %d, %+v, want the new home and the old one", status, all)
	}
}
