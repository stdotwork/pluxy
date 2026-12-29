package link

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestSwitchLosesToAReconnectEvenIfTheHomeGoesOfflineAgain(t *testing.T) {
	for _, hold := range []string{WellKnown, joinPath} {
		t.Run(hold, func(t *testing.T) {
			p, network, at := linkedThrough(t, atHome)
			var got usageLog
			p.home.OnUsage(got.take)
			network.lose(atHome)
			eventually(t, "offline", func() bool { return p.node.Status().Connection == management.ConnectionOffline })
			p.node.SendUsage(record(1))
			rev := p.node.Status().SwitchRevision

			held, release := make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			other := newPairWithHome(t, otherID, func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != hold {
						next.ServeHTTP(w, r)
						return
					}
					rec := httptest.NewRecorder()
					next.ServeHTTP(rec, r)
					close(held)
					<-release
					w.WriteHeader(rec.Code)
					_, _ = w.Write(rec.Body.Bytes())
				})
			})
			t.Cleanup(resume)
			network.put(movedTo, other.srv.Listener.Addr().String())
			code := madeCode(t, other, 1, movedTo).Join
			done := make(chan error, 1)
			go func() {
				_, err := p.node.Switch(t.Context(), rev, code, "")
				done <- err
			}()
			select {
			case <-held:
			case err := <-done:
				t.Fatalf("switch ended before the new home answered: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("switch did not reach the new home")
			}
			if _, err := p.node.Switch(t.Context(), rev, code, ""); !errors.Is(err, ErrAsking) {
				t.Fatalf("overlapping switch = %v, want busy", err)
			}
			if _, err := p.node.Unlink(t.Context()); !errors.Is(err, ErrAsking) {
				t.Fatalf("unlink while asking = %v, want busy", err)
			}
			if _, err := p.node.Replace(t.Context()); !errors.Is(err, ErrAsking) {
				t.Fatalf("takeover while asking = %v, want busy", err)
			}
			p.node.SendUsage(record(2))
			network.put(atHome, at)
			if hold == joinPath && !p.node.Reconnect(rev) {
				t.Fatal("switch prevented a reconnect")
			}
			eventually(t, "old home reconnected and received both records", func() bool {
				return online(p.node) && slices.Equal(got.got(), records(1, 2))
			})
			network.lose(atHome)
			eventually(t, "offline again", func() bool { return p.node.Status().Connection == management.ConnectionOffline })
			resume()
			if err := <-done; !errors.Is(err, ErrLinkChanged) {
				t.Fatalf("switch after reconnect = %v, want a conflict", err)
			}
			if s := p.node.Status(); s.Home == nil || s.Home.CoreID != homeID || s.SwitchRevision == "" || s.SwitchRevision == rev {
				t.Fatalf("the reconnected link did not survive: %+v", s)
			}
			devices := list(t, other.home).Devices
			if hold == WellKnown && len(devices) != 0 || hold == joinPath && (len(devices) != 1 || devices[0].Online) {
				t.Fatalf("unexpected devices at the new home: %+v", devices)
			}
		})
	}
}

func TestSwitchCanRetryTheSameCodeAfterTheNewLinkCouldNotBeSaved(t *testing.T) {
	var offline atomic.Bool
	p := newPairBehind(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == connectPath && offline.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	p.home.ShareKeys(HomeKeys{Client: []HomeKey{{ID: "tools", SHA256: sumA}}})
	p.home.ShareSettings(HomeSettings{Config: []byte(`{"one":1}`)})
	p.approve(t, p.link(t).Match)
	eventually(t, "old home keys and settings", func() bool {
		return len(p.node.HomeKeys().Client) == 1 && !p.node.HomeSettings().Empty()
	})
	if err := p.node.AllowUpdates(management.UpdatePermission{HomeID: homeID, Allow: true}); err != nil {
		t.Fatal(err)
	}
	offline.Store(true)
	restartNode(t, p, func(*Node) {})
	n := p.node
	n.OnUpdate(func(func() bool) {})
	fastStatus(n)
	eventually(t, "offline", func() bool { return n.Status().Connection == management.ConnectionOffline })
	oldReport := n.MissingReporter().Report
	oldReport(lacks("acme/private"))
	report := n.AccountReporter()
	report([]management.DeviceAccount{
		{ID: "lent", Source: "home", State: "ok"},
		{ID: "local", Source: "login", State: "ok"},
	})
	n.SendUsage(record(1))
	rev := n.Status().SwitchRevision

	other := newPairWithHome(t, otherID, func(next http.Handler) http.Handler { return next })
	var got usageLog
	other.home.OnUsage(got.take)
	code := madeCode(t, other, 1).Join
	path := n.file.Path()
	if err := errors.Join(os.Rename(path, path+".held"), os.Mkdir(path, 0o700)); err != nil {
		t.Fatal(err)
	}
	_, err := n.Switch(t.Context(), rev, code, "")
	if err == nil || !strings.Contains(err.Error(), "same code") || strings.Contains(err.Error(), code) {
		t.Fatal("no advice to retry with the same code after a local save failure")
	}
	if err := errors.Join(os.Remove(path), os.Rename(path+".held", path)); err != nil {
		t.Fatal(err)
	}
	if devices := list(t, other.home).Devices; len(devices) != 1 || devices[0].Online {
		t.Fatalf("expected the new home to accept, without starting a session: %+v", devices)
	}
	s := n.Status()
	if s.SwitchRevision != rev || s.Home == nil || s.Home.CoreID != homeID || !s.Update.Allowed ||
		s.UsagePending == nil || *s.UsagePending != 1 || !slices.Equal(clientIDs(n.HomeKeys()), []string{"tools"}) ||
		string(n.HomeSettings().Config) != `{"one":1}` || len(list(t, p.home).Devices) != 1 {
		t.Fatal("failed save changed the old home or its data")
	}
	if len(s.Providers) != 1 || s.Providers[0].ID != "acme/private" {
		t.Errorf("failed switch lost the old report: %+v", s.Providers)
	}
	s, err = n.Switch(t.Context(), rev, code, "")
	if saved, _ := LinkedHome(path); err != nil || s.Home == nil || s.Home.CoreID != otherID || s.Update.Allowed || saved != otherID {
		t.Fatalf("retry = %+v, %v", s, err)
	}
	if len(s.Providers) != 0 {
		t.Errorf("old providers in the new link: %+v", s.Providers)
	}
	oldReport(lacks("acme/late"))
	report([]management.DeviceAccount{{ID: "late", Source: "home", State: "ok"}})
	n.SetPackageStatus([]management.DevicePackage{{ID: "test/provider", State: "running"}})
	eventually(t, "old home told and new home online", func() bool {
		return len(list(t, p.home).Devices) == 0 && online(n)
	})
	eventually(t, "new home has the report made after the switch", func() bool {
		status := list(t, other.home).Devices[0].Status
		return status != nil && len(status.Packages) == 1
	})
	if accounts := list(t, other.home).Devices[0].Status.Accounts; len(accounts) != 1 || accounts[0].ID != "local" {
		t.Fatalf("account report after switch = %+v, want only local accounts", accounts)
	}
	eventually(t, "the new home has received its first provider report", func() bool {
		_, err := other.home.AskToInstall(t.Context(), nodeID)
		return err == nil
	})
	if got := list(t, other.home).Devices[0].MissingProviders; len(got) != 0 {
		t.Errorf("new home received old providers: %v", got)
	}
	n.SetMissing(lacks("acme/private"))
	oldReport(nil)
	if got := n.Status().Providers; len(got) != 1 || got[0].ID != "acme/private" {
		t.Fatalf("a late report cleared the new link's providers: %+v", got)
	}
	eventually(t, "the new home sees its own report, even for the same provider", func() bool {
		return slices.Equal(list(t, other.home).Devices[0].MissingProviders, []string{"acme/private"})
	})
	if !n.HomeSettings().Empty() || len(n.HomeKeys().Client) != 0 {
		t.Fatal("the old home's settings or keys crossed the switch")
	}
	n.SendUsage(record(2))
	eventually(t, "new usage delivered", func() bool { return len(got.got()) != 0 })
	if !slices.Equal(got.got(), records(2, 2)) {
		t.Fatalf("usage sent to the new home: %q", got.got())
	}
	n.Stop()
	reopened := p.newNode(t)
	eventually(t, "reconnected to the new home after restart", func() bool {
		s := reopened.Status()
		return s.Home != nil && s.Home.CoreID == otherID && s.Connection == management.ConnectionOnline
	})
}

func TestSwitchRefusesAnInvalidApprovalAndCanRetryALostReply(t *testing.T) {
	p, network, _ := linkedThrough(t, atHome)
	network.lose(atHome)
	eventually(t, "offline", func() bool { return p.node.Status().Connection == management.ConnectionOffline })
	rev := p.node.Status().SwitchRevision
	var replies atomic.Int32
	other := newPairWithHome(t, otherID, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != joinPath {
				next.ServeHTTP(w, r)
				return
			}
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			var a answer
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &a) != nil {
				t.Error("the new home did not accept the join")
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			switch replies.Add(1) {
			case 1:
				a.CoreID = homeID
			case 2:
				a.State = answerDeclined
			case 3:
				a.Token = a.Token[:12]
			case 4:
				panic(http.ErrAbortHandler)
			}
			_ = json.NewEncoder(w).Encode(a)
		})
	})
	network.put(movedTo, other.srv.Listener.Addr().String())
	code := madeCode(t, other, 1, movedTo).Join
	for _, reason := range []string{"wrong home", "declined", "truncated token", "lost reply"} {
		if _, err := p.node.Switch(t.Context(), rev, code, ""); err == nil || strings.Contains(err.Error(), code) {
			t.Fatalf("%s: want a refusal without the code", reason)
		}
		if saved, _ := LinkedHome(p.node.file.Path()); p.node.Status().SwitchRevision != rev || saved != homeID {
			t.Fatalf("%s: lost the old link", reason)
		}
	}
	if s, err := p.node.Switch(t.Context(), rev, code, ""); err != nil || s.Home == nil || s.Home.CoreID != otherID {
		t.Fatalf("retry after a lost reply: %+v, %v", s, err)
	}
	eventually(t, "online after retry", func() bool { return online(p.node) })
}
