package link

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func connectWith(t *testing.T, ctx context.Context, p *pair, token string) *websocket.Conn {
	t.Helper()
	ws := dialWith(t, ctx, p, token)
	if err := wsjson.Write(ctx, ws, message{Type: msgHello, CoreID: nodeID, Name: "raw"}); err != nil {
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

func stopsWithin(t *testing.T, most time.Duration, stop func()) {
	t.Helper()
	start := time.Now()
	stop()
	if took := time.Since(start); took > most {
		t.Fatalf("Stop took %s, want under %s", took, most)
	}
}
