package proxyurl

import (
	"encoding/base64"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	for _, ok := range []string{"", "  ", "direct", "NONE", " Direct ", "http://proxy:3128", "https://u:p@proxy", "socks5://proxy:1080/", "socks5h://u@proxy:1080"} {
		if err := Check("proxy_url", ok); err != nil {
			t.Errorf("Check(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"proxy:3128", "ftp://proxy:21", "http://", "http://proxy:0", "http://proxy:70000", "http://proxy/path", "http://proxy?x=1", "http://proxy#f", "mailto:a@b"} {
		err := Check("proxy_url", bad)
		if err == nil || !strings.HasPrefix(err.Error(), "proxy_url ") {
			t.Errorf("Check(%q) = %v, want an error naming proxy_url", bad, err)
		}
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"":                                    "",
		" Direct ":                            "Direct",
		"none":                                "none",
		"http://proxy:3128":                   "http://proxy:3128",
		"http://alice:s3cret@proxy:3128":      "http://redacted@proxy:3128",
		"socks5h://alice@proxy.example:1080/": "socks5h://redacted@proxy.example:1080",
		"https://alice:@[::1]:8443":           "https://redacted@[::1]:8443",
		"http://@proxy:8080":                  "http://@proxy:8080",
		"http://:@proxy:8080":                 "http://:@proxy:8080",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPassword(t *testing.T) {
	basic := func(user string) string { return base64.StdEncoding.EncodeToString([]byte(user + ":")) }
	for _, c := range []struct {
		in      string
		want    []string
		absent  []string
		nothing bool
	}{
		{in: "http://proxy:3128", nothing: true},
		{in: "http://@proxy:3128", nothing: true},
		{in: "http://:@proxy:3128", nothing: true},
		{in: "direct", nothing: true},
		{in: "http://alice:pass@proxy:3128", want: []string{"alice:pass"}, absent: []string{"pass", "alice"}},
		{in: "http://u:1@proxy:3128", want: []string{"u:1"}, absent: []string{"1", "u"}},
		{in: "http://alice:p%40ss@proxy:3128", want: []string{"alice:p%40ss", "alice:p@ss"}, absent: []string{"p@ss", "p%40ss"}},
		{in: "http://alice:Long-Secret-1@proxy:3128", want: []string{"alice:Long-Secret-1", "Long-Secret-1"}, absent: []string{"alice"}},
		{in: "http://alice:p%40ss-Long-Secret@proxy:3128", want: []string{"alice:p%40ss-Long-Secret", "alice:p@ss-Long-Secret", "p%40ss-Long-Secret", "p@ss-Long-Secret"}},
		{in: "http://operator-account:x@proxy:3128", want: []string{"operator-account:x", "operator-account"}, absent: []string{"x"}},
		{in: "http://alice@proxy:3128", want: []string{basic("alice")}, absent: []string{"alice", "alice:"}},
		{in: "http://alice:@proxy:3128", want: []string{basic("alice")}, absent: []string{"alice", "alice:"}},
		{in: "http://proxy@proxy:3128", want: []string{basic("proxy")}, absent: []string{"proxy", "proxy:"}},
		{in: "http://tok_0123456789abcdef@proxy:3128", want: []string{"tok_0123456789abcdef", "tok_0123456789abcdef:"}},
		{in: "http://:pw@proxy:3128", want: []string{":pw"}},
	} {
		got := Password(c.in)
		if c.nothing {
			if len(got) != 0 {
				t.Errorf("Password(%q) = %q, want none", c.in, got)
			}
			continue
		}
		for _, w := range c.want {
			if !slices.Contains(got, w) {
				t.Errorf("Password(%q) = %q, missing %q", c.in, got, w)
			}
		}
		for _, a := range c.absent {
			if slices.Contains(got, a) {
				t.Errorf("Password(%q) = %q, holds %q on its own", c.in, got, a)
			}
		}
	}
}

func secretWord(r *rand.Rand) string {
	var b strings.Builder
	for range 3 + r.IntN(12) {
		b.WriteByte('A' + byte(r.IntN(26)))
	}
	return b.String()
}

func TestRedactAndCheckNeverQuoteUserinfo(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	defects := []string{"valid", "separator-in-password", "scheme", "port", "no-host", "no-scheme", "path"}
	for range 4000 {
		user, pass := secretWord(r), ""
		if r.IntN(3) > 0 {
			pass = secretWord(r)
		}
		host := "proxy.example:" + []string{"1080", "3128", "8080"}[r.IntN(3)]
		scheme := []string{"http", "https", "socks5", "socks5h"}[r.IntN(4)]
		defect := defects[r.IntN(len(defects))]
		switch defect {
		case "separator-in-password":
			if pass == "" {
				pass = secretWord(r)
			}
			pass = pass[:len(pass)/2] + string("?#/"[r.IntN(3)]) + pass[len(pass)/2:]
		case "scheme":
			scheme = []string{"ftp", "mailto", "gopher"}[r.IntN(3)]
		case "port":
			host = "proxy.example:" + []string{"0", "70000", "99999", "x"}[r.IntN(4)]
		case "no-host":
			host = ""
		case "path":
			host += "/" + secretWord(r)
		}
		info := user
		if pass != "" || r.IntN(2) == 0 {
			info += ":" + pass
		}
		in := scheme + "://" + info + "@" + host
		if defect == "no-scheme" {
			in = info + "@" + host
		}
		secrets := []string{user, pass}
		if before, after, ok := strings.Cut(info, ":"); ok {
			secrets = append(secrets, before, after)
		}
		shown, err := Redact(in), Check("proxy_url", in)
		for _, secret := range secrets {
			if secret != "" && (strings.Contains(shown, secret) || err != nil && strings.Contains(err.Error(), secret)) {
				t.Fatalf("%q shows %q in Redact %q or Check %v", in, secret, shown, err)
			}
		}
		if (err == nil) != (Check("proxy_url", shown) == nil) {
			t.Fatalf("Check(%q) = %v but Check(Redact) = %v on %q", in, err, Check("proxy_url", shown), shown)
		}
		if again := Redact(shown); again != shown {
			t.Fatalf("Redact(Redact(%q)) = %q, want %q", in, again, shown)
		}
		switch {
		case defect == "valid" && err != nil:
			t.Fatalf("Check(%q) = %v, want nil", in, err)
		case defect == "valid" && shown != scheme+"://redacted@"+host:
			t.Fatalf("Redact(%q) = %q, want the userinfo replaced by redacted", in, shown)
		case defect != "valid" && err == nil:
			t.Fatalf("Check(%q) = nil, want an error (%s)", in, defect)
		case defect != "valid" && shown != "(not a valid proxy URL)":
			t.Fatalf("Redact(%q) = %q, want the fixed text", in, shown)
		}
	}
}

func TestResolve(t *testing.T) {
	values := []string{"", "  ", "direct", "NONE", " none ", "http://own:1", " socks5://own:2 "}
	for _, own := range values {
		for _, global := range values {
			chosen := strings.TrimSpace(own)
			if chosen == "" {
				chosen = strings.TrimSpace(global)
			}
			if strings.EqualFold(chosen, "direct") || strings.EqualFold(chosen, "none") {
				chosen = ""
			}
			if got := Resolve(own, global); got != chosen {
				t.Errorf("Resolve(%q, %q) = %q, want %q", own, global, got, chosen)
			}
		}
	}
}

func TestPasswordListsEveryFormTheUserinfoCanTakeAndNoShortBareWord(t *testing.T) {
	r := rand.New(rand.NewPCG(13, 14))
	for range 3000 {
		user, pass := secretWord(r), secretWord(r)
		if r.IntN(4) == 0 {
			pass = ""
		}
		info := user
		if pass != "" || r.IntN(2) == 0 {
			info += ":" + pass
		}
		in := "http://" + info + "@proxy:3128"
		got := Password(in)
		if len(got) == 0 {
			t.Fatalf("Password(%q) = none, want forms of the login", in)
		}
		for i, f := range got {
			if f == "" || slices.Index(got, f) != i {
				t.Fatalf("Password(%q) = %q holds an empty or repeated form", in, got)
			}
			if (f == user || f == pass) && len(f) < minBare {
				t.Fatalf("Password(%q) = %q holds the short bare word %q", in, got, f)
			}
		}
		if pass == "" && len(user) < minBare {
			if want := base64.StdEncoding.EncodeToString([]byte(user + ":")); !slices.Equal(got, []string{want}) {
				t.Fatalf("Password(%q) = %q, want only %q", in, got, want)
			}
			continue
		}
		for _, w := range []string{info, user + ":" + pass} {
			if !slices.Contains(got, w) {
				t.Fatalf("Password(%q) = %q, missing %q", in, got, w)
			}
		}
		for _, w := range []string{user, pass} {
			if len(w) >= minBare && !slices.Contains(got, w) {
				t.Fatalf("Password(%q) = %q, missing the long word %q", in, got, w)
			}
		}
	}
}
