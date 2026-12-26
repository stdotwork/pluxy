package link

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
)

func madeCode(t *testing.T, p *pair, computers int, addresses ...string) management.JoinCodeReply {
	t.Helper()
	if len(addresses) == 0 {
		addresses = []string{p.srv.URL}
	}
	r, err := p.home.NewCode(computers, 0, addresses, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func computer(t *testing.T, i int) *Node {
	t.Helper()
	n := newNodeIn(t.TempDir(), Self{CoreID: fmt.Sprintf("%032x", 0xa000+i), Name: fmt.Sprintf("computer-%d", i), Version: "1.0.1", OS: "linux"})
	n.Start()
	t.Cleanup(n.Stop)
	return n
}

func TestAJoinCodeLinksAComputerWithNothingToApprove(t *testing.T) {
	p := newPair(t)
	made := madeCode(t, p, 0)
	if made.Code.Computers != 1 || !strings.HasPrefix(made.Join, "pxj_") {
		t.Fatalf("the code is %+v, want one for a single computer", made)
	}
	s, err := p.node.Link(t.Context(), "  "+made.Join[:30]+"\n"+made.Join[30:]+" ", "work laptop")
	if err != nil || s.State != management.LinkLinked || s.Home == nil || s.Home.Name != "server-x" {
		t.Fatalf("Link with the code = %+v, %v; want it linked at once", s, err)
	}
	eventually(t, "the device is online", func() bool { return online(p.node) })
	l := list(t, p.home)
	if len(l.Devices) != 1 || l.Devices[0].Name != "work laptop" || l.Devices[0].Code != made.Code.ID || len(l.Requests) != 0 || len(l.Codes) != 0 {
		t.Fatalf("the home lists %+v, want the device with the code it joined with, and the code used up", l)
	}
	if s, err := p.node.Link(t.Context(), made.Join, ""); err != nil || s.State != management.LinkLinked {
		t.Errorf("the same code again on the linked device: %+v, %v; want it still linked", s, err)
	}
	if _, err := computer(t, 1).Link(t.Context(), made.Join, ""); err == nil || !strings.Contains(err.Error(), "linked every computer it was made for") {
		t.Errorf("a second computer with a code for one: %v", err)
	}
}

func TestOneJoinCodeLinksManyComputersAtOnce(t *testing.T) {
	t.Parallel()
	const computers = 3 * maxPending
	p := newPair(t)
	made := madeCode(t, p, computers)
	var wg sync.WaitGroup
	for i := range computers {
		n := computer(t, i)
		wg.Go(func() {
			if s, err := n.Link(context.Background(), made.Join, ""); err != nil || s.State != management.LinkLinked {
				t.Errorf("computer %d: %+v, %v", i, s, err)
			}
		})
	}
	wg.Wait()
	l := list(t, p.home)
	if len(l.Devices) != computers || len(l.Codes) != 0 {
		t.Fatalf("%d devices and codes %+v after %d computers joined from one address", len(l.Devices), l.Codes, computers)
	}
	if _, err := computer(t, computers).Link(t.Context(), made.Join, ""); err == nil {
		t.Error("the code linked one computer more than it was made for")
	}
}

func TestAJoinCodeThatEndedSaysSoAndNeverLocksAnAddressOut(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	ran, revoked := madeCode(t, p, 1), madeCode(t, p, 1)
	stays := madeCode(t, p, 1)
	if err := p.home.RevokeCode(revoked.Code.ID); err != nil {
		t.Fatal(err)
	}
	if err := p.home.RevokeCode(revoked.Code.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking it again: %v, want not found", err)
	}
	p.home.mu.Lock()
	p.home.devices.codes[0].ExpiresAt = time.Now().Add(-time.Second)
	p.home.mu.Unlock()
	for range 10 {
		for join, want := range map[string]string{ran.Join: "ran out", revoked.Join: "was revoked"} {
			if _, err := p.node.Link(t.Context(), join, ""); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Link = %v, want that the code %s", err, want)
			}
		}
	}
	if s, err := p.node.Link(t.Context(), stays.Join, ""); err != nil || s.State != management.LinkLinked {
		t.Fatalf("a good code after them: %+v, %v", s, err)
	}
}

func TestAWrongJoinCodeCountsOnTheLockout(t *testing.T) {
	p := newPair(t)
	made := madeCode(t, p, 1)
	for range 5 {
		wrong, err := joinCode{home: homeID, secret: randomText(codeHalf), addresses: []string{p.srv.URL}}.encode()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.node.Link(t.Context(), wrong, ""); err == nil || !strings.Contains(err.Error(), "does not know this join code") && !strings.Contains(err.Error(), "too many") {
			t.Fatalf("a wrong code: %v", err)
		}
	}
	if _, err := p.node.Link(t.Context(), made.Join, ""); err == nil || len(list(t, p.home).Devices) != 0 {
		t.Fatalf("a right code after five wrong ones: %v, want the address refused for a while", err)
	}
}

func TestAJoinCodeIsSentOnlyToItsHome(t *testing.T) {
	p := newPair(t)
	var seen tokensSeen
	other := httptest.NewServer(seen.watch(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: strings.Repeat("9", 32), Name: "someone-else"})
	})))
	defer other.Close()
	_, err := p.node.Link(t.Context(), madeCode(t, p, 1, other.URL).Join, "")
	if err == nil || !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "another pluxy answered") {
		t.Errorf("a code whose address is another pluxy's: %v, want that another one answers there", err)
	}
	if s, err := p.node.Link(t.Context(), madeCode(t, p, 1, other.URL, p.srv.URL).Join, ""); err != nil || s.State != management.LinkLinked {
		t.Errorf("a code whose second address is the home's: %+v, %v", s, err)
	}
	if asks, tokens := seen.read(); asks < 2 || len(tokens) > 0 {
		t.Errorf("the other pluxy was asked %d times and given a secret at %v, want none", asks, tokens)
	}
}

func TestAComputerThatNeverHeardTheAnswerJoinsAgain(t *testing.T) {
	var lose sync.Once
	p := newPairBehind(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			lost := false
			if r.URL.Path == joinPath {
				lose.Do(func() { lost = true })
			}
			if !lost {
				h.ServeHTTP(w, r)
				return
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		})
	})
	made := madeCode(t, p, 1)
	if _, err := p.node.Link(t.Context(), made.Join, ""); err == nil {
		t.Fatal("the join whose reply was lost says it linked")
	}
	if s := p.node.Status(); s.State != management.LinkNone {
		t.Fatalf("after a lost reply the device is %+v", s)
	}
	if s, err := p.node.Link(t.Context(), made.Join, ""); err != nil || s.State != management.LinkLinked {
		t.Fatalf("joining again: %+v, %v", s, err)
	}
	eventually(t, "the device is online", func() bool { return online(p.node) })
	if l := list(t, p.home); len(l.Devices) != 1 {
		t.Errorf("the home lists %d devices, want one", len(l.Devices))
	}
	if _, err := p.node.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.node.Link(t.Context(), made.Join, ""); err == nil {
		t.Error("the used code links again a device that was online with it")
	}
}

func TestTwoComputersWithOneCoreIDDoNotTakeEachOthersPlace(t *testing.T) {
	p := newPair(t)
	made := madeCode(t, p, 2)
	if _, err := p.node.Link(t.Context(), made.Join, "first"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first is online", func() bool { return online(p.node) && list(t, p.home).Devices[0].Online })
	copied := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "copy"})
	copied.Start()
	t.Cleanup(copied.Stop)
	if _, err := copied.Link(t.Context(), made.Join, "copy"); err == nil || !strings.Contains(err.Error(), "core id") {
		t.Fatalf("a copy of a device that is online: %v, want it refused", err)
	}
	if l := list(t, p.home); l.Devices[0].Name != "first" || !l.Devices[0].Online || l.Codes[0].Joined != 1 {
		t.Errorf("the home lists %+v, want the first device untouched", l)
	}
}

func TestJoinCodesSurviveARestartAndAreStoredHashed(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	p := newPair(t)
	made := madeCode(t, p, 2)
	code, err := parseJoinCode(made.Join)
	if err != nil {
		t.Fatal(err)
	}
	secret := code.secret
	restartHome(p)
	if l := list(t, p.home); len(l.Codes) != 1 || l.Codes[0] != made.Code {
		t.Fatalf("after a restart the codes are %+v, want %+v", l.Codes, made.Code)
	}
	if _, err := p.node.Link(t.Context(), made.Join, ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(p.homeDir, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(secret)
	log.SetOutput(os.Stderr)
	for where, text := range map[string]string{"devices.json": string(b), "the log": logged.String()} {
		if strings.Contains(text, secret) || strings.Contains(text, made.Join) || strings.Contains(text, base64.StdEncoding.EncodeToString(raw)) {
			t.Errorf("%s holds the join code", where)
		}
	}
	if !strings.Contains(logged.String(), "with join code "+made.Code.ID) {
		t.Errorf("the log does not say which code the device joined with:\n%s", logged.String())
	}
}

func TestClosingEndsEveryJoinCode(t *testing.T) {
	p := newPair(t)
	made := madeCode(t, p, 5)
	if err := p.home.LinkBlocker(); !errors.Is(err, ErrIsHome) {
		t.Errorf("a pluxy with a join code may link to a home: %v", err)
	}
	if d := p.home.Descriptor(); d.Name == "" || d.Link != management.LinkClosed {
		t.Errorf("a pluxy with a join code says %+v, want its name and that it takes no requests", d)
	}
	if closed := p.home.Close(); closed.Open || closed.CodesRevoked != 1 {
		t.Errorf("Close = %+v, want the one code ended", closed)
	}
	if p.home.LinkBlocker() != nil || p.home.Active() {
		t.Error("a pluxy with no device and no code left still counts as a home")
	}
	if _, err := p.node.Link(t.Context(), made.Join, ""); err == nil || !strings.Contains(err.Error(), "takes no join codes now") {
		t.Errorf("a code after its home closed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(p.homeDir, "devices.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("devices.json stays with no device, request or code: %v", err)
	}
}

func TestAJoinCodeGivesADeviceItsHomesNewAddress(t *testing.T) {
	t.Parallel()
	p, m, at := linkedThrough(t, atHome)
	m.lose(atHome)
	eventually(t, "the device is offline", func() bool { return p.node.Status().Connection == management.ConnectionOffline })
	m.put(movedTo, at)
	made := madeCode(t, p, 1, movedTo)
	if s, err := p.node.Link(t.Context(), made.Join, ""); err != nil || s.State != management.LinkLinked {
		t.Fatalf("a code of its home on a linked device: %+v, %v", s, err)
	}
	eventually(t, "the device is online at the new address", func() bool { return inUse(p.node) == movedTo })
	if l := list(t, p.home); len(l.Codes) != 1 || l.Codes[0].Joined != 0 {
		t.Errorf("the code is %+v, want it not used", l.Codes)
	}
}

func TestAJoinPrefersAnAddressThatIsEncrypted(t *testing.T) {
	p := newPair(t)
	at := p.srv.Listener.Addr().String()
	m := &machines{at: map[string]string{atHome: at, onTailnet: at}, open: map[string][]net.Conn{}, sealed: true}
	n := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	m.tune(n)
	n.Start()
	t.Cleanup(n.Stop)
	if s, err := n.Link(t.Context(), madeCode(t, p, 1, onTailnet, atHome).Join, ""); err != nil || s.Home.Address != onTailnet {
		t.Fatalf("Link = %+v, %v; want it to join over the tailnet", s, err)
	}
	if a := n.Status().Addresses; len(a) != 2 || slices.ContainsFunc(a, func(a management.LinkAddress) bool { return a.Given != (a.URL == onTailnet) }) {
		t.Errorf("the device knows %+v, want both addresses, the tailnet's as the one given", a)
	}
}

func TestJoinCodesThatAreNotWhole(t *testing.T) {
	good, err := joinCode{home: homeID, secret: randomText(codeHalf), addresses: []string{"http://10.0.0.5:7589"}}.encode()
	if err != nil {
		t.Fatal(err)
	}
	if label := strings.TrimPrefix(good, "http://"); len(label) <= 63 {
		t.Errorf("the shortest code has %d characters: an older pluxy would look it up as a host name", len(label))
	}
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(good, "pxj_"))
	raw[0] = 2
	for text, want := range map[string]error{
		"pxj_": errBadCode, "pxj_abc": errBadCode, good[:len(good)/2]: errBadCode, good + "!": errBadCode,
		"pxj_" + base64.RawURLEncoding.EncodeToString(raw): errNewerCode,
	} {
		if _, err := parseJoinCode(text); !errors.Is(err, want) || strings.Contains(err.Error(), text) && len(text) > 10 {
			t.Errorf("a code of %d characters: %v, want %v without the code in it", len(text), err, want)
		}
	}
	for _, addresses := range [][]string{{"http://10.0.0.5:7589"}, {"https://pluxy.example.com", "http://server.example.ts.net:80", "http://[fd00::5]:7589", "http://192.168.1.20:8000"}} {
		text, err := joinCode{home: homeID, secret: "AAAAAAAAAAAAAAAAAAAAAA", addresses: addresses}.encode()
		if err != nil {
			t.Fatal(err)
		}
		if c, err := parseJoinCode(text); err != nil || c.home != homeID || c.secret != "AAAAAAAAAAAAAAAAAAAAAA" || !slices.Equal(c.addresses, addresses) {
			t.Errorf("the code for %v reads as %+v, %v", addresses, c, err)
		}
	}
}

func TestThereAreLimitsOnJoinCodes(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	for _, c := range []struct {
		computers int
		lasts     time.Duration
	}{{-1, 0}, {management.JoinCodeMostComputers + 1, 0}, {1, -time.Second}, {1, management.JoinCodeLongest + time.Second}} {
		if _, err := p.home.NewCode(c.computers, c.lasts, []string{p.srv.URL}, nil); err == nil {
			t.Errorf("a code for %d computers and %s was made", c.computers, c.lasts)
		}
	}
	for range maxCodes {
		madeCode(t, p, 1)
	}
	if _, err := p.home.NewCode(1, 0, []string{p.srv.URL}, nil); !errors.Is(err, ErrTooManyCodes) {
		t.Errorf("one code more than the most: %v", err)
	}
	if err := p.home.RevokeCode(list(t, p.home).Codes[0].ID); err != nil {
		t.Fatal(err)
	}
	madeCode(t, p, 1)
	node := NewHome(filepath.Join(t.TempDir(), "devices.json"), Self{CoreID: nodeID})
	node.SetIsNode(func() error { return ErrIsNode })
	t.Cleanup(node.Stop)
	if _, err := node.NewCode(1, 0, []string{p.srv.URL}, nil); !errors.Is(err, ErrIsNode) {
		t.Errorf("a pluxy that is a device made a join code: %v", err)
	}
}

func TestARemovedComputerCannotComeBackWithItsJoinCode(t *testing.T) {
	p := newPair(t)
	made := madeCode(t, p, 3)
	kept := madeCode(t, p, 3)
	if _, err := p.node.Link(t.Context(), made.Join, ""); err != nil {
		t.Fatal(err)
	}
	if d, err := p.home.Expel(nodeID); err != nil || d.CodeEnded != made.Code.ID {
		t.Fatalf("removing it = %+v, %v; want its code ended", d, err)
	}
	for i := range 2 {
		if _, err := computer(t, i).Link(t.Context(), made.Join, ""); err == nil || !strings.Contains(err.Error(), "was revoked") {
			t.Errorf("a computer with the removed one's code: %v", err)
		}
	}
	if l := list(t, p.home); len(l.Devices) != 0 || len(l.Codes) != 1 || l.Codes[0].ID != kept.Code.ID {
		t.Errorf("the home lists %+v, want no device and only the other code", l)
	}
}
