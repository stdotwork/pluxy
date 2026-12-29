package link

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
)

func approvedToken(t *testing.T, p *pair) string {
	t.Helper()
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	_, b := linkCall(t, http.MethodPost, p.srv.URL+requestsPath, "", askBody{CoreID: nodeID, Name: "raw"})
	var r askReply
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if _, err := p.home.Approve(r.ID); err != nil {
		t.Fatal(err)
	}
	_, ab := linkCall(t, http.MethodGet, p.srv.URL+requestsPath+"/"+r.ID, r.Secret, nil)
	var ans answer
	if err := json.Unmarshal(ab, &ans); err != nil || ans.Token == "" {
		t.Fatalf("fetching the approval: %s", ab)
	}
	return ans.Token
}

func dialWith(t *testing.T, ctx context.Context, p *pair, token string) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(p.srv.URL, "http")+connectPath, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	return ws
}

func connectWith(t *testing.T, ctx context.Context, p *pair, token string, tells ...string) *websocket.Conn {
	t.Helper()
	ws := dialWith(t, ctx, p, token)
	if err := wsjson.Write(ctx, ws, message{Type: msgHello, CoreID: nodeID, Name: "raw", Tells: tells}); err != nil {
		t.Fatal(err)
	}
	var hello message
	if err := wsjson.Read(ctx, ws, &hello); err != nil {
		t.Fatal(err)
	}
	return ws
}

func (h *Home) connOf(id string) *homeConn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.conns[id]
}

func TestAReconnectingDeviceDoesNotWaitForItsOldConnectionToClose(t *testing.T) {
	p := newPair(t)
	p.home.Lend([]json.RawMessage{json.RawMessage(`{"id":"a"}`)}, nil, nil)
	token := approvedToken(t, p)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	silent := connectWith(t, ctx, p, token)
	readHelloAck(t, ctx, silent)
	old := p.home.connOf(nodeID)

	start := time.Now()
	ws := connectWith(t, ctx, p, token)
	readHelloAck(t, ctx, ws)
	var leases leasesMessage
	if err := wsjson.Read(ctx, ws, &leases); err != nil || leases.Type != msgLeases || len(leases.Accounts) != 1 {
		t.Fatalf("after the acknowledgement the home sent %+v, %v; want its leases", leases, err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the leases took %s while the old connection never answered its close, want under 2s", took)
	}

	_ = silent.CloseNow()
	old.end("")
	if c := p.home.connOf(nodeID); c == nil || c == old {
		t.Fatalf("once the old connection ended the home holds %p, want the new connection and not %p", c, old)
	}
	if err := wsjson.Write(ctx, ws, message{Type: msgPing}); err != nil {
		t.Fatal(err)
	}
	var pong message
	if err := wsjson.Read(ctx, ws, &pong); err != nil || pong.Type != msgPong {
		t.Fatalf("once the old connection ended the new one answered a ping with %+v, %v", pong, err)
	}
}

func TestAReplacedConnectionCannotOverwriteWhatTheNewOneReported(t *testing.T) {
	p := newPair(t)
	token := approvedToken(t, p)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	connectWith(t, ctx, p, token)
	eventually(t, "the first connection is registered", func() bool { return p.home.connOf(nodeID) != nil })
	old := p.home.connOf(nodeID)
	connectWith(t, ctx, p, token)
	eventually(t, "the second connection took its place", func() bool { return p.home.connOf(nodeID) != old })
	report := func(c *homeConn, account, missing string) {
		t.Helper()
		hs := p.home.fromDevice(c, nodeID)
		for typ, m := range map[string]any{
			msgStatus:  statusMessage{Type: msgStatus, Accounts: []management.DeviceAccount{{ID: account, State: "ok"}}},
			msgMissing: missingMessage{Type: msgMissing, Extensions: []string{missing}},
		} {
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if err := hs[typ](ctx, raw); err != nil {
				t.Fatal(err)
			}
		}
	}
	report(p.home.connOf(nodeID), "new", "acme/newer")
	report(old, "old", "acme/older")

	p.home.mu.Lock()
	defer p.home.mu.Unlock()
	if got := p.home.statuses[nodeID].Accounts; len(got) != 1 || got[0].ID != "new" {
		t.Errorf("the home shows accounts %+v, want the new connection's", got)
	}
	if got := p.home.devices.list[0].Missing; !slices.Equal(got, []string{"acme/newer"}) {
		t.Errorf("the home shows missing extensions %q, want the new connection's", got)
	}
}

func TestUsageSentAgainOnANewConnectionIsStoredOnceWhileTheOldOneStillStoresIt(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(*Home){
		"replaced by the new one": func(*Home) {},
		"dropped before the new one": func(h *Home) {
			h.mu.Lock()
			h.conns[nodeID].proxied = true
			h.mu.Unlock()
			h.EndLocallyProxied()
		},
	} {
		t.Run(name, func(t *testing.T) { storesUsageOnce(t, leave) })
	}
}

func storesUsageOnce(t *testing.T, leave func(*Home)) {
	t.Helper()
	p := newPair(t)
	var got usageLog
	storing, release := make(chan struct{}, 2), make(chan struct{})
	p.home.OnUsage(func(device, name string, records []json.RawMessage) (int, error) {
		storing <- struct{}{}
		<-release
		return got.take(device, name, records)
	})
	token := approvedToken(t, p)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	usage := usageMessage{Type: msgUsage, Seq: 1, Records: []json.RawMessage{record(1)(), record(2)()}}

	first := connectWith(t, ctx, p, token)
	readHelloAck(t, ctx, first)
	if err := wsjson.Write(ctx, first, usage); err != nil {
		t.Fatal(err)
	}
	<-storing
	leave(p.home)
	second := connectWith(t, ctx, p, token)
	readHelloAck(t, ctx, second)
	if err := wsjson.Write(ctx, second, usage); err != nil {
		t.Fatal(err)
	}
	select {
	case <-storing:
		t.Error("the home stores the same usage from both connections at once")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	var ack usageAck
	if err := wsjson.Read(ctx, second, &ack); err != nil || ack.Type != msgUsageAck || ack.Seq != 2 {
		t.Fatalf("the new connection got %+v, %v; want an acknowledgement up to 2", ack, err)
	}
	if !slices.Equal(got.got(), records(1, 2)) {
		t.Errorf("the home stored %q, want each record once", got.got())
	}
}

func TestAConnectionWhoseFirstAcknowledgementFailsIsNotKept(t *testing.T) {
	p := newPair(t)
	token := approvedToken(t, p)
	broke := make(chan struct{})
	var once sync.Once
	p.home.OnChange(func() {
		if c := p.home.conns[nodeID]; c != nil {
			once.Do(func() {
				_ = c.ws.CloseNow()
				close(broke)
			})
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	connectWith(t, ctx, p, token)
	<-broke
	eventually(t, "the home forgets the connection it could not acknowledge", func() bool { return p.home.connOf(nodeID) == nil })
	if d := list(t, p.home).Devices; len(d) != 1 || d[0].Online {
		t.Errorf("the home lists %+v, want the device offline", d)
	}
}

func TestStopDoesNotWaitForAnOldConnectionThatIsStillEnding(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	token := approvedToken(t, p)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	readHelloAck(t, ctx, connectWith(t, ctx, p, token))
	old := p.home.connOf(nodeID)
	readHelloAck(t, ctx, connectWith(t, ctx, p, token))
	ended := make(chan struct{})
	go func() {
		old.end("")
		close(ended)
	}()
	select {
	case <-ended:
		t.Fatal("the old connection ended although its device never answered the close")
	case <-time.After(100 * time.Millisecond):
	}
	start := time.Now()
	p.home.Stop()
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Stop took %s, want under 2s", took)
	}
	<-ended
	if c := p.home.connOf(nodeID); c != nil {
		t.Error("the home still holds a connection after Stop")
	}
}

func TestStopDoesNotWaitForADeviceThatNeverAnswersTheClose(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		hello message
		sent  string
		code  websocket.StatusCode
	}{
		"its core id changed":    {message{Type: msgHello, CoreID: homeID, Name: "raw"}, msgUnlinked, websocket.StatusNormalClosure},
		"it did not start hello": {message{Type: msgPing}, "", websocket.StatusPolicyViolation},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPair(t)
			token := approvedToken(t, p)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			ws := dialWith(t, ctx, p, token)
			if err := wsjson.Write(ctx, ws, tc.hello); err != nil {
				t.Fatal(err)
			}
			if tc.sent != "" {
				var m message
				if err := wsjson.Read(ctx, ws, &m); err != nil || m.Type != tc.sent {
					t.Fatalf("the home sent %+v, %v; want %q", m, err, tc.sent)
				}
			}
			time.Sleep(200 * time.Millisecond)
			stopsWithin(t, 2*time.Second, p.home.Stop)
			if _, _, err := ws.Read(ctx); websocket.CloseStatus(err) != tc.code {
				t.Errorf("the device read %v, want close code %d", err, tc.code)
			}
		})
	}
}

func TestStopTellsConnectedDevicesThatTheHomeGoesAway(t *testing.T) {
	t.Parallel()
	for range 30 {
		p := newPair(t)
		token := approvedToken(t, p)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		ws := connectWith(t, ctx, p, token)
		readHelloAck(t, ctx, ws)
		read := make(chan error, 1)
		go func() {
			_, _, err := ws.Read(ctx)
			read <- err
		}()
		stopsWithin(t, 2*time.Second, p.home.Stop)
		if err := <-read; websocket.CloseStatus(err) != websocket.StatusGoingAway {
			t.Errorf("the device read %v, want close code %d", err, websocket.StatusGoingAway)
		}
		cancel()
	}
}

func TestDeviceStopDoesNotWaitForAHomeThatNeverAnswersTheClose(t *testing.T) {
	t.Parallel()
	sent, release := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+WellKnown, func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: homeID, Name: "server-x", Link: management.LinkClosed})
	})
	mux.HandleFunc("GET "+connectPath, func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		var hello message
		if wsjson.Read(r.Context(), ws, &hello) != nil {
			return
		}
		_ = wsjson.Write(r.Context(), ws, message{Type: msgHello, CoreID: homeID, Name: "server-x"})
		_ = wsjson.Write(r.Context(), ws, message{Type: msgUnlinked, Reason: EndedByHome})
		close(sent)
		<-release
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	dir := t.TempDir()
	l := homeLink{HomeID: homeID, HomeName: "server-x", Address: srv.URL, Token: "pxd_x", Name: "laptop", CoreID: nodeID}
	if err := (&jsonFile[homeLink]{path: filepath.Join(dir, "home-link.json")}).save(l); err != nil {
		t.Fatal(err)
	}
	n := newNodeIn(dir, Self{CoreID: nodeID, Name: "laptop"})
	n.Start()
	select {
	case <-sent:
	case <-time.After(10 * time.Second):
		t.Fatal("the device did not connect to its home within 10s")
	}
	time.Sleep(200 * time.Millisecond)
	stopsWithin(t, 2*time.Second, n.Stop)
}

func TestStopWaitsUntilNothingIsSharedWithADeviceAnymore(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	token := approvedToken(t, p)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	ws := connectWith(t, ctx, p, token)
	readHelloAck(t, ctx, ws)
	go func() { _, _, _ = ws.Read(ctx) }()
	conn := p.home.connOf(nodeID)
	conn.writeMu.Lock()
	lendWorkAndPlay(p.home)
	eventually(t, "the home records the keys it is about to send", func() bool {
		p.home.mu.Lock()
		defer p.home.mu.Unlock()
		return len(p.home.devices.list[0].Keys) == 2
	})
	stopped := make(chan struct{})
	go func() {
		p.home.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Error("Stop returned while the home was still sharing its accounts with a device")
	case <-time.After(time.Second):
	}
	conn.writeMu.Unlock()
	<-stopped
}

func TestStopDoesNotWaitForADeviceThatStoppedReading(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	token := approvedToken(t, p)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ws := connectWith(t, ctx, p, token)
	readHelloAck(t, ctx, ws)
	conn := p.home.connOf(nodeID)
	filled := make(chan struct{})
	go func() {
		defer close(filled)
		for chunk := make([]byte, 4<<20); conn.ws.Write(ctx, websocket.MessageText, chunk) == nil; {
		}
	}()
	time.Sleep(300 * time.Millisecond)
	go conn.end(EndedByHome)
	eventually(t, "the home is telling the device that it is unlinked", func() bool {
		if conn.writeMu.TryLock() {
			conn.writeMu.Unlock()
			return false
		}
		return true
	})
	lendWorkAndPlay(p.home)
	if err := wsjson.Write(ctx, ws, map[string]any{"type": msgUsage, "seq": "not a number"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the home stopped reading from the device", func() bool { return p.home.connOf(nodeID) == nil })
	stopsWithin(t, 2*time.Second, p.home.Stop)
	cancel()
	<-filled
}

func TestAnUnlinkFromASupersededHandshakeDoesNotDropTheNewAddress(t *testing.T) {
	t.Parallel()
	waiting, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != connectPath {
			describeHome(w, r)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		var hello message
		if err := wsjson.Read(ctx, ws, &hello); err != nil {
			t.Error(err)
			return
		}
		close(waiting)
		select {
		case <-release:
		case <-ctx.Done():
			return
		}
		if err := wsjson.Write(ctx, ws, message{Type: msgUnlinked, Reason: EndedByHome}); err != nil {
			t.Error(err)
			return
		}
		if _, _, err := ws.Read(ctx); err != nil && ctx.Err() == nil {
			close(closed)
		}
	}))
	t.Cleanup(old.Close)
	p, m, at := linkedThrough(t, atHome)
	m.lose(atHome)
	m.put(atHome, old.Listener.Addr().String())
	select {
	case <-waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("the device did not greet its old home address")
	}
	m.put(atHome, "")
	m.put(movedTo, at)
	p.node.OnChange(sync.OnceFunc(func() {
		close(release)
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Error("the device did not finish reading the old reply")
		}
	}))
	if _, err := p.node.Link(t.Context(), movedTo, ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the device finishes reconnecting", func() bool {
		return online(p.node) || p.node.Status().State == management.LinkNone
	})
	if inUse(p.node) != movedTo {
		t.Fatalf("the device lost its new address after the old reply: %+v", p.node.Status())
	}
}

func TestADeviceThatMissedUnlinkedBecauseTheHomeStoppedDropsTheHomeWhenItConnectsAgain(t *testing.T) {
	t.Parallel()
	for name, others := range map[string]bool{"the only device": false, "one of two devices": true} {
		t.Run(name, func(t *testing.T) {
			p := newPair(t)
			p.approve(t, p.link(t).Match)
			eventually(t, "the home has read the device's first report", func() bool { return list(t, p.home).Devices[0].Status != nil })
			if others {
				other := newNodeIn(t.TempDir(), Self{CoreID: strings.Repeat("3", 32), Name: "other"})
				if _, err := other.Link(t.Context(), madeCode(t, p, 1).Join, ""); err != nil {
					t.Fatal(err)
				}
				other.Stop()
			}
			conn := p.home.connOf(nodeID)
			conn.writeMu.Lock()
			if _, err := p.home.Remove(nodeID); err != nil {
				t.Fatal(err)
			}
			down := http.NewServeMux()
			down.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
			p.serving.Store(down)
			stopsWithin(t, 2*time.Second, p.home.Stop)
			conn.writeMu.Unlock()
			eventually(t, "the device lost its home", func() bool { return p.node.Status().Connection == management.ConnectionOffline })
			if s := p.node.Status(); s.State != management.LinkLinked {
				t.Fatalf("the device is %s, want it linked: it was not told", s.State)
			}

			restartHome(p)
			if lost := p.home.Restored(); lost != "" {
				t.Fatalf("the restarted home says %q, want its list of devices as it left it", lost)
			}
			eventually(t, "the device learns that its home unlinked it", func() bool {
				s := p.node.Status()
				return s.State == management.LinkNone && s.Ended != nil && s.Ended.Why == management.EndedUnlinkedByHome
			})
			if _, err := os.Stat(filepath.Join(p.nodeDir, "home-link.json")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the device keeps its link to the home: %v", err)
			}
		})
	}
}

func TestADeviceWritesNothingAfterStop(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	o := p.node.usage
	eventually(t, "the device knows what the home has", func() bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		return !o.awaiting
	})
	sending := make(chan struct{})
	var once sync.Once
	o.mu.Lock()
	o.now = func() time.Time {
		once.Do(func() {
			close(sending)
			time.Sleep(300 * time.Millisecond)
		})
		return time.Now()
	}
	o.mu.Unlock()
	p.node.SendUsage(record(1))
	<-sending
	p.node.Stop()
	before := filesIn(t, p.nodeDir)
	time.Sleep(600 * time.Millisecond)
	if after := filesIn(t, p.nodeDir); !maps.Equal(before, after) {
		t.Errorf("the device changed its files after Stop:\n%v\nthen\n%v", before, after)
	}
}

func filesIn(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(b)
	}
	return files
}

func stopsWithin(t *testing.T, most time.Duration, stop func()) {
	t.Helper()
	start := time.Now()
	stop()
	if took := time.Since(start); took > most {
		t.Fatalf("Stop took %s, want under %s", took, most)
	}
}
