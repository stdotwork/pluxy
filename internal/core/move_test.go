package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func movedAccount(id string, c protocol.Credential) lentAccount {
	return lentAccount{ID: id, Extension: "example/oauth", Credential: c}
}

func TestMoveRecordKeepsTheRefreshTokenThatLendingWouldStrip(t *testing.T) {
	a := movedAccount("mine", protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a", RefreshToken: "r"})
	a.FromFile = true
	rec, err := moveRecord(a)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Credential.RefreshToken != "r" || !rec.FromFile || rec.ID != "mine" || rec.Extension != "example/oauth" {
		t.Fatalf("moveRecord = %+v", rec)
	}
}

func TestMoveRecordRefusesWhatHoldsNoSignIn(t *testing.T) {
	for name, a := range map[string]lentAccount{
		"no ID":         {Extension: "example/oauth", Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a"}},
		"no extension":  {ID: "mine", Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a"}},
		"no credential": movedAccount("mine", protocol.Credential{}),
		"no secret":     movedAccount("mine", protocol.Credential{Kind: protocol.CredentialOAuth}),
	} {
		if _, err := moveRecord(a); err == nil {
			t.Errorf("%s: moveRecord accepted it", name)
		}
	}
	if _, err := moveRecord(movedAccount("mine", protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"})); err != nil {
		t.Errorf("an API key: %v", err)
	}
	if _, err := moveRecord(lentAccount{ID: "mine", Extension: "example/oauth", Label: strings.Repeat("x", 300),
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}}); err == nil {
		t.Error("an overlong label was accepted")
	}
}

func backupJSON(t *testing.T, change func(map[string]any)) json.RawMessage {
	t.Helper()
	r := map[string]any{"format": 0, "id": "work", "extension": "example/oauth", "registration": "reg", "version": 1,
		"state": "active", "account": map[string]any{"id": "work"},
		"credential": map[string]any{"kind": "oauth", "access_token": "a", "refresh_token": "r"}}
	change(r)
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBackupRecordChecksEachRecordAsAMovedAccount(t *testing.T) {
	if _, err := backupRecord(1, backupJSON(t, func(map[string]any) {})); err != nil {
		t.Fatalf("a good record: %v", err)
	}
	for name, change := range map[string]func(map[string]any){
		"lent by a home":    func(r map[string]any) { r["home"] = "home-1" },
		"invalid ID":        func(r map[string]any) { r["id"] = "bad id!" },
		"no extension":      func(r map[string]any) { r["extension"] = "" },
		"overlong label":    func(r map[string]any) { r["label"] = strings.Repeat("x", 300) },
		"identity too big":  func(r map[string]any) { r["identity"] = bigIdentity() },
		"no secret":         func(r map[string]any) { r["credential"] = map[string]any{"kind": "oauth"} },
		"bad routing field": func(r map[string]any) { r["account"] = map[string]any{"max_concurrency": -1} },
	} {
		if _, err := backupRecord(1, backupJSON(t, change)); !errors.Is(err, cred.ErrInvalid) {
			t.Errorf("%s: %v, want invalid", name, err)
		}
	}
}

func TestRejectedBackupPointsToTheRecordAndKeepsTheLink(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	askToLink(t, home, device)()
	valid := string(backupJSON(t, func(map[string]any) {}))
	for i, pair := range []string{`{},` + valid, valid + `,{"id":"bad id"}`} {
		rec := manageCall(t, device.Management(), http.MethodPost, "/home/take-over", `{"accounts":[`+pair+`]}`)
		var body struct {
			BackupIndex *int `json:"backup_index"`
		}
		if rec.Code != http.StatusBadRequest || errorCodeOf(t, rec) != "invalid_request" ||
			json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.BackupIndex == nil || *body.BackupIndex != i {
			t.Fatalf("POST /home/take-over = %d %s, want invalid request at index %d", rec.Code, rec.Body, i)
		}
		if s := linkOf(t, device); s.Home == nil || s.Home.CoreID != home.CoreID() {
			t.Fatal("rejecting the backup changed the current home")
		}
	}
}

func bigIdentity() map[string]string {
	id := map[string]string{}
	for i := range protocol.MaxIdentityFields + 1 {
		id[fmt.Sprintf("field%d", i)] = "x"
	}
	return id
}

func lanAddress(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		if ok && ip.Unmap().Is4() && !ip.Unmap().IsLoopback() && !ip.IsLinkLocalUnicast() {
			return ip.Unmap().String()
		}
	}
	t.Skip("this computer has no IPv4 address besides loopback and link-local ones")
	return ""
}

func TestAMoveRefusesAnAddressOnTheDeviceWhenTheHomeIsElsewhere(t *testing.T) {
	signIn := func(proxy, settings string) cred.Record {
		return cred.Record{ID: "mine", Extension: "example/oauth", Account: route.Account{ProxyURL: proxy, Settings: json.RawMessage(settings)}}
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	lan := lanAddress(t)
	const own, local = "their own computer", "only while this computer is on"
	for name, c := range map[string]struct {
		rec  cred.Record
		home string
		bad  string
		why  string
	}{
		"loopback proxy":            {signIn("http://127.0.0.1:3128", ""), "https://home.example.net", "proxy_url", own},
		"localhost socks proxy":     {signIn("socks5://user:pw@localhost:1080", ""), "https://home.example.net", "proxy_url", own},
		"loopback base_url":         {signIn("", `{"base_url":"http://localhost:11434/v1"}`), "https://home.example.net", "base_url", own},
		"loopback in a nested list": {signIn("", `{"hosts":{"token":["https://[::1]:9/t"]}}`), "http://100.64.1.2:7589", "hosts", own},
		"unspecified IPv4":          {signIn("", `{"base_url":"http://0.0.0.0:8080"}`), "https://home.example.net", "base_url", own},
		"unspecified IPv6":          {signIn("http://[::]:3128", ""), "https://home.example.net", "proxy_url", own},
		"no scheme":                 {signIn("", `{"host":"localhost:11434"}`), "https://home.example.net", "host", own},
		"a LAN IP of this computer": {signIn("", `{"base_url":"http://`+lan+`:11434/v1"}`), "https://home.example.net", "base_url", local},
		"a LAN IP with no scheme":   {signIn("", `{"endpoint":"`+lan+`:11434"}`), "https://home.example.net", "endpoint", local},
		"this computer's name":      {signIn("http://"+host+":3128", ""), "https://home.example.net", "proxy_url", local},
		"its .local name":           {signIn("", `{"base_url":"http://`+host+`.local:11434"}`), "https://home.example.net", "base_url", local},
		"a proxy on another host":   {signIn("http://proxy.lan:3128", `{"base_url":"https://api.example.com","model":"gpt-x","note":"local only"}`), "https://home.example.net", "", ""},
		"a home on this computer":   {signIn("http://127.0.0.1:3128", `{"base_url":"http://localhost:1"}`), "http://127.0.0.1:7589", "", ""},
		"a home at this LAN IP":     {signIn("", `{"base_url":"http://`+lan+`:1"}`), "http://" + lan + ":7589", "", ""},
		"no proxy":                  {signIn("direct", ""), "https://home.example.net", "", ""},
	} {
		err := deviceLocal(c.rec, c.home)
		switch {
		case c.bad == "" && err != nil:
			t.Errorf("%s: refused: %v", name, err)
		case c.bad != "" && (!errors.Is(err, cred.ErrConflict) || !strings.Contains(err.Error(), c.bad) || !strings.Contains(err.Error(), c.why)):
			t.Errorf("%s: %v, want a conflict naming %s that says %q", name, err, c.bad, c.why)
		case strings.Contains(fmt.Sprint(err), "pw@"):
			t.Errorf("%s: the refusal shows the proxy's password: %v", name, err)
		case strings.Contains(fmt.Sprint(err), "cannot reach"):
			t.Errorf("%s: the refusal says the home cannot reach it: %v", name, err)
		}
	}
}
