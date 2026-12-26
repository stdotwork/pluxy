package link

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
)

const (
	printableHome   = "SyntheticHomeIDs"
	printableSecret = "SyntheticSecretZ"
)

func codeHolding(addresses string) string {
	b := []byte("\x01" + printableHome + printableSecret + addresses)
	if n := codeShortest - len(b); n > 0 {
		b = append(b, bytes.Repeat([]byte(" "), n)...)
	}
	return management.JoinCodePrefix + base64.RawURLEncoding.EncodeToString(b)
}

type watchedNetwork struct {
	mu    sync.Mutex
	asked []string
	dials func(ctx context.Context, network, address string) (net.Conn, error)
}

func refuseDial(_ context.Context, network, _ string) (net.Conn, error) {
	return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
}

func (w *watchedNetwork) saw(host string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked = append(w.asked, host)
}

func (w *watchedNetwork) seen() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	seen := w.asked
	w.asked = nil
	return seen
}

func nodeOn(t *testing.T, w *watchedNetwork) *Node {
	t.Helper()
	n := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	n.resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		w.saw(host)
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	n.dialIP = func(ctx context.Context, network, address string) (net.Conn, error) {
		w.saw(address)
		return w.dials(ctx, network, address)
	}
	t.Cleanup(n.Stop)
	return n
}

func TestADamagedJoinCodeIsRefusedBeforeAnythingIsLookedUp(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	network := &watchedNetwork{dials: refuseDial}
	n := nodeOn(t, network)
	for _, c := range []struct{ addresses, last string }{
		{"192.168.1.99", ""},
		{"192.168.1.99 10.20.30.40:8443 my_nas", "my_nas"},
	} {
		code := codeHolding(c.addresses)
		bare := strings.TrimPrefix(code, management.JoinCodePrefix)
		checked := len(bare)
		if c.last != "" {
			checked = base64.RawURLEncoding.EncodedLen(1 + 2*codeHalf + strings.Index(c.addresses, c.last))
		}
		refuse := func(damage, text string, surely bool) {
			t.Helper()
			_, err := n.Link(t.Context(), text, "")
			looked := network.seen()
			if surely && (len(looked) > 0 || !errors.Is(err, errBadCode) && !errors.Is(err, errNewerCode)) {
				t.Errorf("%q with %s: looked up %q, then %v; want it refused at once", c.addresses, damage, looked, err)
			}
			if err == nil {
				t.Fatalf("%q with %s linked", c.addresses, damage)
			}
			for _, private := range append(looked, "192.168", "10.20.30", "8443", "my_na", "Synthetic", bare[len(bare)-8:]) {
				if strings.Contains(err.Error()+logged.String(), private) {
					t.Errorf("%q with %s: %v; it shows %q", c.addresses, damage, err, private)
				}
			}
		}
		refuse("a second copy", code+code, true)
		refuse("a second copy on the next line", code+"\n"+code, true)
		refuse("a second copy without its prefix", code+bare, true)
		for i := range len(bare) {
			head, tail := management.JoinCodePrefix+bare[:i], bare[i:]
			at := fmt.Sprintf(" at character %d", i)
			refuse("one character missing"+at, head+tail[1:], i < checked)
			refuse("one character twice"+at, head+tail[:1]+tail, i < checked)
			refuse("its end cut off"+at, head, c.last == "")
			if i > 0 {
				refuse("a piece before the whole code"+at, head+code, true)
				refuse("a piece before the code without its prefix"+at, head+bare, true)
			}
		}
	}
}

func TestACodePastedAfterAPartOfItselfIsRefusedBeforeAnythingIsLookedUp(t *testing.T) {
	t.Parallel()
	network := &watchedNetwork{dials: refuseDial}
	n := nodeOn(t, network)
	for _, addresses := range []string{"my_nas.lan:9000", "office-server.lan:9000", "my_nas 192.168.1.99", "home.example.test https://home.example.test", "192.168.1.99 10.20.30.40"} {
		code := codeHolding(addresses)
		bare := strings.TrimPrefix(code, management.JoinCodePrefix)
		if _, err := n.Link(t.Context(), code, ""); !errors.Is(err, ErrUnreachable) || len(network.seen()) == 0 {
			t.Fatalf("the whole code for %q: %v; want its home looked for", addresses, err)
		}
		for i := range len(bare) + 1 {
			for _, between := range []string{management.JoinCodePrefix, " " + management.JoinCodePrefix, "\r\n\t" + management.JoinCodePrefix, "pluxy link " + management.JoinCodePrefix, "", "\n"} {
				if i == 0 && strings.TrimSpace(between) == "" {
					continue
				}
				typed := management.JoinCodePrefix + bare[:i] + between + bare
				wrapped := typed[:20] + "\n  " + typed[20:40] + "\r\n" + typed[40:]
				for _, text := range []string{typed, wrapped} {
					_, err := n.Link(t.Context(), text, "")
					if looked := network.seen(); len(looked) > 0 || !errors.Is(err, errBadCode) && !errors.Is(err, errNewerCode) {
						t.Errorf("%q after %d characters of itself and %q: looked up %q, then %v; want it refused at once", addresses, i, between, looked, err)
					}
				}
			}
		}
	}
}

func TestACodeThatHappensToHoldThePrefixOrRepeatItsStartIsRead(t *testing.T) {
	for _, addresses := range []string{"192.168.1.99", "my_nas", "my_nas.lan:9000", "192.168.1.99 my_nas.lan:9000"} {
		bare := strings.TrimPrefix(codeHolding(addresses), management.JoinCodePrefix)
		codes := map[string]string{"its start twice": bare[:4] + bare[:4] + bare[8:]}
		for i := 2; i+prefixLong <= base64.RawURLEncoding.EncodedLen(codeHead)-1; i++ {
			codes[fmt.Sprintf("the prefix at character %d", i)] = bare[:i] + management.JoinCodePrefix + bare[i+prefixLong:]
		}
		for what, payload := range codes {
			c, err := parseJoinCode(management.JoinCodePrefix + payload)
			if short := strings.Fields(addresses); err != nil || len(c.addresses) != len(short) {
				t.Errorf("a code for %q with %s: %+v, %v", addresses, what, c, err)
			}
		}
	}
	versionAgain := "\x01" + printableHome[:2] + "\xa7\x18\xff\x01" + printableHome[6:] + printableSecret
	for _, addresses := range []string{"192.168.1.99   ", "192.168.1.99 my_nas.lan:9000"} {
		payload := base64.RawURLEncoding.EncodeToString([]byte(versionAgain + addresses))
		if _, err := parseJoinCode(management.JoinCodePrefix + payload); err != nil {
			t.Errorf("a code for %q that holds the prefix and a version: %v", addresses, err)
		}
	}
}

func TestOneMalformedAddressRefusesTheWholeJoinCode(t *testing.T) {
	network := &watchedNetwork{dials: refuseDial}
	n := nodeOn(t, network)
	for _, bad := range []string{
		"a\xa7b", "tail\x18ed", "a7Q192.168.1.99", "5192.168.1.99", ".168.1.99", "192.168.1", "192.168.1.256", "nas..lan", "-nas", "nas-", "na$s", "na%20s", "user@nas",
		"nas/path", "nas?q", "nas#f", "nas:0", "nas:65536", "nas:port", "nas:7589", "http://nas", "ftp://nas", "HTTPS://nas", "fd00::5", "[fd00::5", "[fd00::zz]", "[192.168.1.99]",
		"[fe80::1%]", "[fe80::1%a$b]", "nas%eth0]", strings.Repeat("n", 64), strings.Repeat("n.", 127) + "n", "\u00a0", " 192.168.1.98", "192.168.1.98 ",
	} {
		for _, addresses := range []string{"192.168.1.99 10.20.30.40 " + bad, bad + " 192.168.1.99 10.20.30.40"} {
			if _, err := n.Link(t.Context(), codeHolding(addresses), ""); !errors.Is(err, errBadCode) || len(network.seen()) > 0 {
				t.Errorf("a code with %q in it: %v; want it refused whole", bad, err)
			}
		}
	}
	if _, err := n.Link(t.Context(), codeHolding("10.0.0.1 10.0.0.2 10.0.0.3 10.0.0.4 10.0.0.5 10.0.0.6 10.0.0.7 10.0.0.8 10.0.0.9"), ""); !errors.Is(err, errBadCode) {
		t.Errorf("a code with more addresses than a home puts in one: %v", err)
	}
}

func TestEveryJoinCodeAHomeMakesIsRead(t *testing.T) {
	p := newPair(t)
	for _, addresses := range [][]string{
		{"http://10.0.0.5:7589"},
		{"http://my_nas:7589"},
		{"http://_nas_:7589", "http://my_nas.home_lan:8080"},
		{"http://a:7589", "https://a", "http://3com.example:7589", "http://nas.example.com.:7589"},
		{"https://pluxy.example.com", "https://pluxy.example.com:8443", "https://10.0.0.5:7589", "https://[fd00::5]"},
		{"http://[fd00::5]:7589", "http://[fd7a:115c:a1e0::5]:80", "http://[::ffff:10.0.0.5]:7589"},
		{"http://höme.example:7589", "http://家.example:7589"},
		{"http://" + strings.Repeat("n", 63) + ":7589", "http://10.0.0.1:1", "http://10.0.0.2:65535", "http://10.0.0.3:7589", "http://10.0.0.4:7589", "http://10.0.0.5:7589", "http://10.0.0.6:7589", "http://10.0.0.7:7589"},
	} {
		for _, address := range addresses {
			if normal, err := NormalizeAddress(address); err != nil || normal != address {
				t.Fatalf("the fixture %q is not how a home writes an address: %q, %v", address, normal, err)
			}
		}
		made, err := p.home.NewCode(1, 0, addresses, nil)
		if err != nil {
			t.Errorf("a code for %q: %v", addresses, err)
			continue
		}
		if c, err := parseJoinCode(made.Join); err != nil || c.home != homeID || !slices.Equal(c.addresses, addresses) {
			t.Errorf("the code for %q reads as %+v, %v", addresses, c, err)
		}
	}
}

func TestAHomeThatListensOnALinkLocalAddressMakesACodeForItsOthers(t *testing.T) {
	p := newPair(t)
	listens := HomeAddresses("[fe80::1%eth0]:7589", false, nil, true, nil)
	if len(listens.Addresses) != 1 {
		t.Fatalf("the home gives %+v", listens)
	}
	zoned, err := NormalizeAddress(listens.Addresses[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	made, err := p.home.NewCode(1, 0, []string{zoned, p.srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := p.node.Link(t.Context(), made.Join, ""); err != nil || s.State != management.LinkLinked || len(s.Addresses) != 1 {
		t.Errorf("Link = %+v, %v; want it linked at the address other computers can use", s, err)
	}
	if _, err := p.home.NewCode(1, 0, []string{zoned}, nil); !errors.Is(err, errCodeAddress) {
		t.Errorf("a code with only a link-local address of the home's own interface: %v", err)
	}
}

func TestAHomeMakesNoJoinCodeThatNoComputerCanRead(t *testing.T) {
	p := newPair(t)
	for _, unusable := range []string{"http://:7589", "http://na$s:7589", "http://nas:99999", "http://192.168.1:7589"} {
		if _, err := p.home.NewCode(1, 0, []string{unusable, p.srv.URL}, nil); !errors.Is(err, errCodeAddress) {
			t.Errorf("a code for %q: %v, want what address to give", unusable, err)
		}
	}
	if l := list(t, p.home); len(l.Codes) != 0 {
		t.Errorf("the home keeps %+v for codes it did not give", l.Codes)
	}
}

func TestAJoinThatReachesNoHomeSaysWhyWithoutItsAddresses(t *testing.T) {
	const host = "192.168.1.99"
	fails := func(err error) func(context.Context, string, string) (net.Conn, error) {
		return func(context.Context, string, string) (net.Conn, error) { return nil, err }
	}
	answers := func(h http.HandlerFunc) func(context.Context, string, string) (net.Conn, error) {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srv.Listener.Addr().String())
		}
	}
	home := fmt.Sprintf("%x", printableHome)
	meets := func(join http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == joinPath {
				join(w, r)
				return
			}
			respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: home})
		}
	}
	sealed := httptest.NewUnstartedServer(http.NotFoundHandler())
	sealed.Config.ErrorLog = log.New(io.Discard, "", 0)
	sealed.StartTLS()
	t.Cleanup(sealed.Close)
	for name, c := range map[string]struct {
		addresses string
		dials     func(context.Context, string, string) (net.Conn, error)
		says      string
	}{
		"refused":          {host, refuseDial, "a connection was refused"},
		"too slow":         {host, fails(&net.OpError{Op: "dial " + host, Err: syscall.ETIMEDOUT}), "no answer came in time"},
		"an unknown name":  {"my_nas", refuseDial, "a name could not be looked up"},
		"off the network":  {"203.0.113.9", refuseDial, "plain http outside a local network needs a tailnet"},
		"an error with it": {host, fails(errors.New(host + " " + printableSecret)), "no pluxy home answered"},
		"several":          {host + " my_nas 192.168.1.98", refuseDial, "(a connection was refused; a name could not be looked up)"},
		"no trusted one":   {sealed.URL, refuseDial, "a certificate is not one this computer trusts"},
		"a web server":     {host, answers(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Host) }), "no pluxy home answered"},
		"a refusing server": {host, answers(func(w http.ResponseWriter, r *http.Request) {
			respond.Error(w, http.StatusForbidden, "forbidden", r.Host)
		}), "no pluxy home answered"},
		"another pluxy": {host, answers(func(w http.ResponseWriter, r *http.Request) {
			respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: strings.Repeat("9", 32), Name: r.Host})
		}), "another pluxy answered"},
		"a join that breaks off": {host, answers(meets(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })), "no pluxy home answered"},
		"a join with no answer":  {host, answers(meets(func(w http.ResponseWriter, r *http.Request) { http.Error(w, r.Host, http.StatusBadGateway) })), "no pluxy home answered"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := nodeOn(t, &watchedNetwork{dials: c.dials}).Link(t.Context(), codeHolding(c.addresses), "")
			if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), "Check that") {
				t.Fatalf("Link = %v, want %q and what to do", err, c.says)
			}
			for _, private := range append(strings.Fields(c.addresses), host, "127.0.0.1", "Synthetic", "no such host") {
				if strings.Contains(err.Error(), private) {
					t.Errorf("Link = %v; it shows %q", err, private)
				}
			}
		})
	}
}
