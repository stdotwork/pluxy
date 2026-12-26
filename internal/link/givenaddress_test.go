package link

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/management"
)

func exampleCode(t *testing.T, i int, addresses ...string) string {
	t.Helper()
	sum := sha256.Sum256(fmt.Appendf(nil, "example %d", i))
	if len(addresses) == 0 {
		addresses = []string{"http://192.168.1.20:7589"}
	}
	c := joinCode{home: hex.EncodeToString(sum[:codeHalf]), secret: base64.RawURLEncoding.EncodeToString(sum[codeHalf:]), addresses: addresses}
	text, err := c.encode()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(text, management.JoinCodePrefix)
}

func repeats(said, typed string) bool {
	said, typed = strings.ToLower(said), strings.ToLower(typed)
	for i := 0; i+8 <= len(typed); i++ {
		if strings.Contains(said, typed[i:i+8]) {
			return true
		}
	}
	return false
}

func TestTextWithTheStructureOfAJoinCodeIsRefusedBeforeAnyLookup(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var lookups atomic.Int32
	p.node.resolve = func(context.Context, string) ([]netip.Addr, error) {
		lookups.Add(1)
		return nil, errors.New("looked up")
	}
	kinds := [][]string{nil, {"https://home.example.net"}, {"http://[fd7a:115c:a1e0::5]:7589"}, {"http://box:7589"}, {"http://my_nas:7589"}, {"http://my_nas.lan:9000"}, {"http://büro-nas:7589"}, {"https://home.example.net", "http://192.168.1.20:7589", "http://10.0.0.7:9000"}}
	for i := range 200 {
		addresses := kinds[i%len(kinds)]
		bare := exampleCode(t, i, addresses...)
		whole := management.JoinCodePrefix + bare
		pieces := map[string]string{
			"all but the prefix": bare, "https and all but the prefix": "https://" + bare + ":7589", "the prefix in capitals": "PXJ_" + bare, "the code as a host": "http://" + whole,
			"the code as a path": "http://home.invalid/" + whole, "the code in a query": "http://home.invalid?c=" + whole, "the code as a user": "http://" + whole + "@home.invalid",
			"the code as a port": "http://home.invalid:" + whole, "the code after a bad escape": "http://%zz" + whole, "a code with a stray character": whole[:40] + "!" + whole[40:],
			"the code in a domain": whole[:50] + ".lan", "a start with a port": "http://pxj_" + bare[:30] + ":7589",
			"60 characters as a host": "https://" + bare[:60], "50 characters with a port": bare[:50] + ":7589", "50 characters in a domain": bare[:50] + ".lan", "46 characters": bare[:46],
		}
		if !strings.Contains(strings.Join(addresses, " "), "my_nas.lan") {
			pieces["the end"], pieces["the end with a port"] = bare[20:], bare[20:]+":7589"
			pieces["the end with no whole secret"] = bare[30:]
		}
		for _, n := range []int{23, 30, 44, 45, 55, 60, 63} {
			pieces[fmt.Sprintf("the first %d characters", n)] = bare[:n]
		}
		for n := 46; n <= 63; n++ {
			pieces[fmt.Sprintf("the first %d characters with a port", n)] = bare[:n] + ":7589"
			pieces[fmt.Sprintf("https and the first %d characters", n)] = "https://" + bare[:n]
		}
		for _, prefix := range []string{"_", "j_", "xj_", "XJ_", "pj_", "px_", "pjx_", "pxj", "pxj-", "Pxj-", "pxj."} {
			for _, n := range []int{23, 40, 55} {
				pieces[fmt.Sprintf("%q and %d characters", prefix, n)] = prefix + bare[:n]
				pieces[fmt.Sprintf("http, %q and %d characters", prefix, n)] = "http://" + prefix + bare[:n] + ":7589"
			}
		}
		for what, typed := range pieces {
			_, err := p.node.Link(t.Context(), typed, "")
			var he *HomeError
			if !errors.As(err, &he) || he.Code != "invalid_request" {
				t.Errorf("example %d, %s: taken for an address", i, what)
				continue
			}
			if repeats(err.Error(), bare) {
				t.Errorf("example %d, %s: the refusal repeats it", i, what)
			}
			if p.node.Status().Attempt != nil {
				t.Errorf("example %d, %s: the status has an attempt", i, what)
			}
		}
	}
	if n := lookups.Load(); n != 0 {
		t.Errorf("%d were looked up as names", n)
	}
}

func TestAComputersNameOrIPAddressIsTaken(t *testing.T) {
	for _, address := range []string{
		"localhost", "server-x", "home.example.net", "box.tail1234.ts.net", "192.168.1.20", "10.0.0.7:9000", "[fd7a:115c:a1e0:ab12:4843:cd96:6258:b240]",
		"[FD7A:115C:A1E0:Ab12:4843:Cd96:6258:B240]:9000", "[::1]", "[::ffff:192.168.1.20]", "https://[2001:db8::1]",
		"WDMyCloudEX2Ultra", "WDMyCloudPR4100", "TrueNASCore13U2", "ReadyNASDuoV2", "ReadyNASPro6v4Backup", "DiskStation918PlusBackup", "QNAPTVS672XTNas", "ThinkPadX1CarbonGen9",
		"iMacPro2017Studio", "JBsM2MacBookAir", "NUC8i7BEHProxmox", "RaspberryPi4ModelB8GB", "ASUSROGZephyrusG14", "AppleTV4KLivingRoom", "AlienwareAuroraR15", "HPEliteDesk800G4Mini",
		"Johns-MacBook-Pro", "John-Smiths-MacBook-Pro-14-inch-2023.local", "MacBook-Pro-M3-von-Katharina", "JAdams-MacBook-Pro-14-inch-2023", "Bobs-ThinkPad-T14s-Gen2",
		"DESKTOP-4F7K2L9", "WIN-9K3JQ7RTL2V.corp.example.com", "Synology-DS920Plus", "HomeLab-K3s-Node-01", "UniFiDreamMachinePro",
		"MyVeryLongOfficeServerNameForTheThirdFloor", "My_Office_Server_Room", "OpenMediaVaultNAS2024Server", "Schlafzimmer-RaspberryPi5", "Office-Of-Dr-Alexandra-Papadopoulos-MacBook-Pro-16-inch-2024",
		"Adams-MacBook-Pro", "Adams-MacBook-Pro-14-inch.local", "Adams-MacBook-Pro-14-inch:7589", "http://Adams-MacBook-Pro-14-inch", "https://AbdulsSynologyDiskStation920",
		"ip-10-0-12-34.eu-west-1.compute.internal", "i-0abc123def4567890", "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f0",
		strings.Repeat("a", 63), strings.Repeat("long-", 12) + "one.lan", "xn--bro-pc-kva.example",
	} {
		want, err := NormalizeAddress(address)
		if err != nil {
			t.Fatalf("%q: %v", address, err)
		}
		if got, err := GivenAddress(address); err != nil || got != want {
			t.Errorf("GivenAddress(%q) = %q, %v; want %q", address, got, err, want)
		}
	}
}

func TestANameBuiltLikeAPieceOfACodeIsTakenInSmallLetters(t *testing.T) {
	for _, name := range []string{
		"Adams-MacBook-Pro-14-inch", "Abigails-MacBook-Pro-16-inch-2024-Media-Server", "http://Abigails-MacBook-Pro-16-inch-2024-Media-Server",
		"https://Abigails-MacBook-Pro-16-inch-2024-Media-Server.lan:9000", "_Abigails-MacBook-Pro-14-inch",
	} {
		_, err := GivenAddress(name)
		if err == nil || !strings.Contains(err.Error(), "type the name in small letters") || repeats(err.Error(), name) {
			t.Errorf("GivenAddress(%q) = %v, want it to say how to give a name", name, err)
		}
		small := strings.ToLower(name)
		want, err := NormalizeAddress(small)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := GivenAddress(small); err != nil || got != want {
			t.Errorf("GivenAddress(%q) = %q, %v; want %q", small, got, err, want)
		}
	}
	if _, err := GivenAddress("http://home.invalid/pxj_abc"); err == nil || strings.Contains(err.Error(), "small letters") {
		t.Errorf("GivenAddress of text with pxj_ = %v, want no advice that would not help", err)
	}
}

func TestNoPartOfACodeThatIsRefusedIsAllInSmallLetters(t *testing.T) {
	t.Parallel()
	const small = "abcdefghijklmnopqrstuvwxyz0123456789-_"
	seed := sha256.Sum256([]byte("small letters"))
	for range 20000 {
		name := make([]byte, 0, longestLabel)
		for len(name) < longestLabel {
			seed = sha256.Sum256(seed[:])
			for _, b := range seed {
				name = append(name, small[int(b)%len(small)])
			}
		}
		if _, err := GivenAddress("http://" + string(name[:longestLabel])); errors.Is(err, errNameOrPiece) {
			t.Fatalf("%s is refused as a part of a join code", name[:longestLabel])
		}
	}
	marked := regexp.MustCompile(`^[a-z0-9_-]+$`)
	for _, address := range []string{"https://", "1.1.1.1", "255.255.255.255", "[fd7a:115c:a1e0::5]", "[::ffff:1.2.3.4]", "    "} {
		for before := range 3 {
			text := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("x", before) + address))
			if marked.MatchString(text) {
				t.Errorf("%q after %d bytes is all in small letters in a code", address, before)
			}
		}
	}
}

func TestEveryCharacterAHomesAddressCanHaveIsKnownInACode(t *testing.T) {
	for b := range rune(utf8.RuneSelf) {
		host := "a" + string(b) + "b"
		if _, err := NormalizeAddress("http://" + host); err == nil && !startsAddresses([]byte(host)) {
			t.Errorf("a home can be at %q, but a part of its code is not known by it", host)
		}
	}
	for _, addresses := range []string{"büro-nas", "https://[fd7a:115c:a1e0::5]:9000 my_nas ~x"} {
		for end := range len(addresses) + 1 {
			if !startsAddresses([]byte(addresses[:end])) {
				t.Errorf("%q cut after %d bytes is not known as addresses", addresses, end)
			}
		}
	}
	for _, other := range []string{"a\x00", "a\xff\xfe", "a\n", "a\x7f"} {
		if startsAddresses([]byte(other)) {
			t.Errorf("%q is taken for addresses", other)
		}
	}
}

const typedName = "Kf7QmxT2vKp9ZrLw4sNcY8"

func echo(status int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://"+r.Host+"/elsewhere")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, strings.ReplaceAll(body, "HOST", r.Host))
	})
}

func homeRefusing(status int, code string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == WellKnown {
			_ = json.NewEncoder(w).Encode(management.Descriptor{CoreID: homeID, Name: "server-x", Link: management.LinkOpen})
			return
		}
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"error":{"code":%q,"message":"nothing at %s"}}`, code, r.Host)
	})
}

func noneOf(err error) func(context.Context, string) ([]netip.Addr, error) {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		if lookup := (*net.DNSError)(nil); errors.As(err, &lookup) {
			named := *lookup
			named.Name = host
			return nil, &named
		}
		return nil, fmt.Errorf("%s: %w", host, err)
	}
}

func useTLS(t *testing.T, config *tls.Config) {
	t.Helper()
	previous := tlsClient
	transport := previous.Transport.(*http.Transport).Clone()
	transport.TLSClientConfig = config
	tlsClient = &http.Client{Transport: transport, CheckRedirect: previous.CheckRedirect}
	t.Cleanup(func() { tlsClient = previous })
}

func TestANameIsNotShownWhileAskedOrWhenAskingFails(t *testing.T) {
	drop := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	cut := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "{")
	})
	const certified = "example.com"
	trusting := func(issuer *x509.Certificate) *x509.CertPool {
		roots := x509.NewCertPool()
		roots.AddCert(issuer)
		return roots
	}
	for what, c := range map[string]struct {
		handler      http.Handler
		tls          func(issuer *x509.Certificate) *tls.Config
		gone         bool
		resolve      func(context.Context, string) ([]netip.Addr, error)
		says, linked string
		code         string
	}{
		"no such name":           {resolve: noneOf(&net.DNSError{Err: "no such host", IsNotFound: true}), says: "no computer has that name"},
		"a slow name server":     {resolve: noneOf(&net.DNSError{Err: "i/o timeout", IsTimeout: true}), says: "took too long"},
		"a broken name server":   {resolve: noneOf(&net.DNSError{Err: "server misbehaving"}), says: "could not be looked up"},
		"another lookup failure": {resolve: noneOf(errors.New("odd")), says: "did not answer as a pluxy home"},
		"a lookup out of time":   {resolve: noneOf(context.DeadlineExceeded), says: "did not answer in time"},
		"an address not allowed": {resolve: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("203.0.113.5")}, nil
		}, says: "plain http carries", code: "invalid_request"},
		"nothing at the port":       {gone: true, says: "refused"},
		"a page that is not there":  {handler: echo(404, "no HOST"), says: "HTTP 404", linked: "did not answer as a pluxy home", code: "unexpected"},
		"a redirect":                {handler: echo(302, "HOST"), says: "HTTP 302", linked: "did not answer as a pluxy home", code: "unexpected"},
		"a page":                    {handler: echo(200, "<p>HOST"), says: "did not answer as a pluxy home", code: "unexpected"},
		"a value of the wrong kind": {handler: echo(200, `{"core_id":["HOST"]}`), says: "did not answer as a pluxy home", code: "unexpected"},
		"a core id that is not one": {handler: echo(200, `{"core_id":"HOST"}`), says: "did not answer as a pluxy home", code: "unexpected"},
		"too long an answer":        {handler: echo(200, strings.Repeat(" ", maxMessage+1)), says: "did not answer as a pluxy home", code: "unexpected"},
		"an error in pluxy's shape": {handler: echo(404, `{"error":{"code":"no_site","message":"no site HOST"}}`), says: "your home says: it refused, with HTTP 404", linked: "did not answer as a pluxy home", code: "no_site"},
		"a dropped connection":      {handler: drop, says: "the connection closed"},
		"an answer cut short":       {handler: cut, says: "the connection closed"},
		"a home that takes none":    {handler: homeRefusing(403, "link_closed"), says: "is not taking link requests", linked: "still", code: "link_closed"},
		"a home with too many":      {handler: homeRefusing(429, "too_many_requests"), says: "your home says: too many link requests", linked: "still", code: "too_many_requests"},
		"a home that fails":         {handler: homeRefusing(500, "internal"), says: "your home says: it refused, with HTTP 500", linked: "still", code: "internal"},
		"a closed home": {handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(management.Descriptor{CoreID: strings.Repeat("e", 32), Name: "other", Link: management.LinkClosed})
		}), says: "the pluxy at that address is not taking link requests", linked: "another pluxy", code: "link_closed"},
		"a certificate for another name": {tls: func(issuer *x509.Certificate) *tls.Config {
			return &tls.Config{RootCAs: trusting(issuer)}
		}, says: "the certificate there is for another name"},
		"a certificate from an unknown authority": {tls: func(*x509.Certificate) *tls.Config {
			return &tls.Config{RootCAs: x509.NewCertPool(), ServerName: certified}
		}, says: "the certificate there is signed by an authority this computer does not trust"},
		"a trusted certificate for the right name": {tls: func(issuer *x509.Certificate) *tls.Config {
			return &tls.Config{RootCAs: trusting(issuer), ServerName: certified}
		}, says: "HTTP 404", linked: "did not answer as a pluxy home", code: "unexpected"},
	} {
		t.Run(what, func(t *testing.T) {
			handler := c.handler
			if handler == nil {
				handler = http.NotFoundHandler()
			}
			srv := httptest.NewUnstartedServer(handler)
			srv.Config.ErrorLog = log.New(io.Discard, "", 0)
			scheme, name := "http://", typedName+".invalid"
			if c.tls != nil {
				srv.StartTLS()
				useTLS(t, c.tls(srv.Certificate()))
				scheme, name = "https://", "localhost"
			} else {
				srv.Start()
			}
			t.Cleanup(srv.Close)
			u, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			if c.gone {
				srv.Close()
			}
			p := newPair(t)
			p.node.resolve = func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			}
			if c.resolve != nil {
				p.node.resolve = c.resolve
			}
			address := scheme + name + ":" + u.Port()

			check := func(when, says string, err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), says) {
					t.Fatalf("%s: %v, want %q", when, err, says)
				}
				b, jerr := json.Marshal(p.node.Status())
				if jerr != nil || repeats(err.Error()+string(b), name) {
					t.Errorf("%s: the name is in the reply or the status:\n%v\n%s", when, err, b)
				}
			}
			_, err = p.node.Link(t.Context(), address, "")
			check("a first link", c.says, err)
			var he *HomeError
			if got := errors.As(err, &he); got != (c.code != "") || got && he.Code != c.code || !got && !errors.Is(err, ErrUnreachable) {
				t.Errorf("the refusal is %#v, want the code %q", err, c.code)
			}
			if a := p.node.Status().Attempt; a == nil || a.EndedAt == nil || a.JoinCode || a.Address != "" || !strings.Contains(a.Error, c.says) {
				t.Errorf("the status shows the attempt %+v, want why it failed", a)
			}
			resolve := p.node.resolve
			p.link(t)
			p.approve(t, p.node.Status().Match)
			eventually(t, "the device is linked", func() bool { return p.node.Status().State == management.LinkLinked })
			p.node.resolve = resolve
			_, err = p.node.Link(t.Context(), address, "")
			if c.linked == "still" {
				if err != nil {
					t.Errorf("the home's own new name is refused: %v", err)
				}
				return
			}
			check("a home's new address", cmpOr(c.linked, c.says), err)
		})
	}
}

func TestANameBeingLookedUpIsNotShown(t *testing.T) {
	p := newPair(t)
	asked := make(chan struct{})
	p.node.resolve = func(ctx context.Context, _ string) ([]netip.Addr, error) {
		close(asked)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := p.node.Link(ctx, typedName, "")
		done <- err
	}()
	<-asked
	s := p.node.Status()
	if s.Attempt == nil || s.Attempt.EndedAt != nil || s.Attempt.JoinCode || s.Attempt.Address != "" {
		t.Errorf("while the name is looked up the attempt is %+v", s.Attempt)
	}
	leave()
	err := <-done
	b, jerr := json.Marshal(p.node.Status())
	if err == nil || jerr != nil || repeats(err.Error()+string(b), typedName) {
		t.Errorf("once the asker left: %v, %s", err, b)
	}
	if a := p.node.Status().Attempt; a == nil || a.Error != errAskerLeft.Error() {
		t.Errorf("the attempt is %+v, want that its asker left", a)
	}
}

func TestANameThatLeadsToAHomeLinks(t *testing.T) {
	for _, name := range []string{"WDMyCloudEX2Ultra", "abigails-macbook-pro-16-inch-2024-media-server"} {
		t.Run(name, func(t *testing.T) {
			p := newPair(t)
			if _, err := p.home.Open(0); err != nil {
				t.Fatal(err)
			}
			p.node.resolve = func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			}
			u, err := url.Parse(p.srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			address := "http://" + name + ":" + u.Port()
			s, err := p.node.Link(t.Context(), address, "")
			if err != nil || s.State != management.LinkWaiting || s.Home == nil || s.Home.Address != address {
				t.Fatalf("Link = %+v, %v; want it waiting for the home by the name given", s, err)
			}
		})
	}
}

func TestWhyANameCannotBeReachedIsSaidWithoutTheUnderlyingText(t *testing.T) {
	for says, cause := range map[string]error{
		"does not trust":             x509.UnknownAuthorityError{},
		"expired":                    x509.CertificateInvalidError{Reason: x509.Expired},
		"not one this computer":      &tls.CertificateVerificationError{Err: errors.New(typedName)},
		"does not speak https":       http.ErrSchemeMismatch,
		"no secure connection":       &net.OpError{Op: "remote error", Err: errors.New(typedName)},
		syscall.EHOSTUNREACH.Error(): &net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH},
		"did not answer":             errors.New(typedName),
	} {
		err := withoutName("https://"+typedName, &unreachableError{cause: &url.Error{Op: "Get", URL: "https://" + typedName, Err: cause}})
		if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), says) || repeats(err.Error(), typedName) {
			t.Errorf("%v: %v, want %q", cause, err, says)
		}
		same := &unreachableError{cause: cause}
		if got := withoutName("http://192.168.1.20:7589", same); got != error(same) {
			t.Errorf("an IP address: %v, want the error as it was", got)
		}
	}
}
