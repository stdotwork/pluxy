package packages

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

var indexSeeds = []string{
	validIndex,
	`{"registry_version":0,"packages":{"acme/x":{"title":"X","releases":[]}}}`,
	`{"registry_version":1,"key_id":"0123456789ABCDEF","packages":{}}`,
	`{"registry_version":0,"key_id":"0123456789ABCDEF","packages":{}}`,
	`{"registry_version":2,"packages":{}}`,
	`{"registry_version":1,"revoked":[{"id":"acme/y","versions":["1.0.0","*"],"reason":"r"}],"packages":{"acme/x":{"title":"a\nb","releases":[]}}}`,
	`{"registry_version":1,"packages":{"acme/x":{"releases":[{"version":"1.0.0","artifacts":{"linux/amd64":{"url":"u","sha256":"` + strings.Repeat("0", 64) + `","size":1}}},{"version":"1.0.0"}]}}}`,
	`{"registry_version":1,"packages":{"acme/x":{"slots":["home.card"],"permissions":["a.b.c.d.e"],"suggest":["setup"],"categories":["llm"],"kinds":["theme"],"releases":[]}}}`,
	`[]`, `null`, `{}`, ``,
}

func holdsNoControl(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && !strings.ContainsFunc(s, unicode.IsControl)
}

func checkValidIndex(t *testing.T, data []byte, ix *Index) {
	t.Helper()
	for _, r := range ix.Revoked {
		if r.Reason == "" || !holdsNoControl(r.Reason, maxSummary) || len(r.Versions) == 0 {
			t.Fatalf("%q: accepted revocation %+v", data, r)
		}
	}
	for id, p := range ix.Packages {
		if strings.Count(id, "/") != 1 || strings.ContainsFunc(id, unicode.IsSpace) {
			t.Fatalf("%q: accepted package ID %q", data, id)
		}
		if !holdsNoControl(p.Title, maxTitle) || !holdsNoControl(p.Summary, maxSummary) {
			t.Fatalf("%q: %s: accepted title %q or summary %q", data, id, p.Title, p.Summary)
		}
		for _, r := range p.Releases {
			for plat, a := range r.Artifacts {
				if raw, err := hex.DecodeString(a.SHA256); err != nil || len(raw) != 32 || a.SHA256 != strings.ToLower(a.SHA256) {
					t.Fatalf("%q: %s %s %s: accepted sha256 %q", data, id, r.Version, plat, a.SHA256)
				}
				if a.Size < 1 || a.Size > maxArchiveSize || a.URL == "" {
					t.Fatalf("%q: %s %s %s: accepted artifact %+v", data, id, r.Version, plat, a)
				}
			}
		}
	}
}

func FuzzIndex(f *testing.F) {
	for _, s := range indexSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var ix Index
		if err := json.Unmarshal(data, &ix); err != nil {
			return
		}
		err := ix.validate()
		var again Index
		if json.Unmarshal(data, &again) != nil || (again.validate() == nil) != (err == nil) {
			t.Fatalf("%q: validating twice disagrees", data)
		}
		if err != nil {
			return
		}
		checkValidIndex(t, data, &ix)
		out, err := json.Marshal(ix)
		if err != nil {
			t.Fatalf("%q: Marshal: %v", data, err)
		}
		var back Index
		if err := json.Unmarshal(out, &back); err != nil || back.validate() != nil {
			t.Fatalf("%q: the marshalled index %q does not read back as valid: %v", data, out, err)
		}
		if out2, err := json.Marshal(back); err != nil || !bytes.Equal(out, out2) {
			t.Fatalf("%q: marshalling does not hold still: %q then %q", data, out, out2)
		}
		for id, p := range ix.Packages {
			for _, r := range p.Releases {
				for _, platform := range []string{"linux/amd64", "windows/amd64", AnyPlatform} {
					ix.pick(id, r.Version, []int{0, 1}, platform, "1.2.3")
					ix.whyNot(id, p, r, []int{0}, platform, "")
				}
				ix.Revocation(id, r.Version)
			}
			ix.pick(id, "", []int{0}, "linux/amd64", "1.2.3")
			ix.TierOf(id)
		}
	})
}

func hostlessRef(ref string) bool {
	if !strings.HasPrefix(ref, "//") {
		return false
	}
	u, err := url.Parse("https:" + ref)
	return err != nil || u.Host == ""
}

var knownResolveFailures = []string{"//@/x", "//u:p@/x.tar.gz", "//:::::::#x"}

func TestKnownResolveFailures(t *testing.T) {
	for _, ref := range knownResolveFailures {
		if !hostlessRef(ref) {
			t.Fatalf("%q is not a scheme-relative reference with no usable host", ref)
		}
		got, err := resolve("https://registry.example/reg/index.json", ref)
		if u, perr := url.Parse(got); err != nil || (perr == nil && u.Host != "") {
			t.Errorf("resolve(%q) = %q, %v; a scheme-relative reference with no usable host is now refused or given one, so drop it from knownResolveFailures and hostlessRef", ref, got, err)
		}
	}
}

func FuzzResolve(f *testing.F) {
	for _, ref := range []string{
		"x.tar.gz", "sub/x.tar.gz", "../x.tar.gz", "..\\x.tar.gz", "/etc/passwd", "C:\\x", "C:/x", "https://cdn.example/x", "http://cdn.example/x", "file:///etc/passwd",
		"//cdn.example/x", "https:///x", "x?token=1", "x#frag", "%2e%2e/x", "a/%2e%2e/%2e%2e/x", ".", "", "a/./b", "nul", "con.txt", "x:y", "\x00", "https://u:p@cdn.example/x",
	} {
		f.Add(ref, false)
		f.Add(ref, true)
	}
	local := filepath.Join(os.TempDir(), "registry", "index.json")
	f.Fuzz(func(t *testing.T, ref string, remote bool) {
		index := local
		if remote {
			index = "https://registry.example/reg/index.json"
			if hostlessRef(ref) {
				return
			}
		}
		got, err := resolve(index, ref)
		if err != nil {
			if !errors.Is(err, ErrRefused) {
				t.Fatalf("resolve(%q, %q): error %v is not a refusal", index, ref, err)
			}
			return
		}
		if remote || strings.HasPrefix(got, "https://") {
			u, perr := url.Parse(got)
			if perr != nil || u.Scheme != "https" || u.Host == "" {
				t.Fatalf("resolve(%q, %q) = %q: not an https URL with a host (%v)", index, ref, got, perr)
			}
			return
		}
		rel, rerr := filepath.Rel(filepath.Dir(index), got)
		if rerr != nil || !filepath.IsLocal(rel) {
			t.Fatalf("resolve(%q, %q) = %q: outside the registry's folder (%q, %v)", index, ref, got, rel, rerr)
		}
	})
}

func FuzzRedactURL(f *testing.F) {
	for _, s := range []string{"", "pw", "p w", "a/b", "%41", "x?y=z", "é", "a@b", "a:b", "#"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, secret string) {
		if secret == "" || strings.Contains("https://registry.example/index.json?redacted", secret) {
			return
		}
		esc := url.QueryEscape(secret)
		for _, loc := range []string{
			"https://user:" + esc + "@registry.example/index.json",
			"https://" + esc + "@registry.example/index.json",
			"https://registry.example/index.json?token=" + esc,
			"https://registry.example/index.json?" + esc,
			"https://registry.example/index.json#" + esc,
			"HTTPS://u:" + esc + "@registry.example/index.json?a=" + esc + "#" + esc,
		} {
			shown := RedactURL(loc)
			if strings.Contains(shown, secret) || strings.Contains(shown, esc) {
				t.Fatalf("RedactURL(%q) = %q shows the secret %q", loc, shown, secret)
			}
			if err := CheckLocation(loc); err != nil && (strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), esc)) {
				t.Fatalf("CheckLocation(%q) error %q shows the secret %q", loc, err, secret)
			}
		}
	})
}

func FuzzRedactURLShape(f *testing.F) {
	for _, s := range []string{"https://u:p@h/x?q=1#f", "https://h", "http://u:p@h", "/local/path", "https://%zz", "https://[::1]:80/x", "HTTPS://h/?a", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, loc string) {
		shown := RedactURL(loc)
		if !isHTTPS(loc) {
			if shown != loc {
				t.Fatalf("RedactURL(%q) = %q, want a local path unchanged", loc, shown)
			}
			return
		}
		if _, err := url.Parse(loc); err != nil {
			if shown != "(an https:// URL that does not parse)" {
				t.Fatalf("RedactURL(%q) = %q, want the fixed text for a URL that does not parse", loc, shown)
			}
			return
		}
		u, err := url.Parse(shown)
		if err != nil {
			t.Fatalf("RedactURL(%q) = %q does not parse: %v", loc, shown, err)
		}
		if u.User != nil || u.Fragment != "" || (u.RawQuery != "" && u.RawQuery != "redacted") {
			t.Fatalf("RedactURL(%q) = %q keeps userinfo, a fragment or a query", loc, shown)
		}
		if again := RedactURL(shown); again != shown {
			t.Fatalf("RedactURL(%q) = %q, redacted again %q", loc, shown, again)
		}
	})
}

func FuzzKeysAndSignatures(f *testing.F) {
	pair, err := GenerateKey()
	if err != nil {
		f.Fatal(err)
	}
	pub, err := ParsePublicKey("fuzz", pair.Public)
	if err != nil {
		f.Fatal(err)
	}
	other, err := GenerateKey()
	if err != nil {
		f.Fatal(err)
	}
	otherPub, err := ParsePublicKey("other", other.Public)
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte(validIndex), "index.json", int64(1700000000))
	f.Add([]byte(""), "", int64(0))
	f.Add([]byte("x"), "a\tb", int64(-1))
	f.Fuzz(func(t *testing.T, index []byte, file string, unix int64) {
		if strings.ContainsAny(file, "\r\n") || unix < -1<<40 || unix > 1<<40 {
			return
		}
		sigText, err := Sign([]byte(pair.Secret), index, file, time.Unix(unix, 0))
		if err != nil {
			t.Fatalf("Sign: %v", err)
		}
		sig, err := parseSignature(sigText)
		if err != nil {
			t.Fatalf("a signature Sign wrote does not parse: %v\n%q", err, sigText)
		}
		if err := sig.verify(pub, index); err != nil {
			t.Fatalf("a signature does not verify against its own index: %v", err)
		}
		if got, ok := sig.timestamp(); !ok || got != unix {
			t.Fatalf("timestamp() = %d, %t, signed at %d", got, ok, unix)
		}
		if sig.keyID() != pair.ID || pub.ID() != pair.ID {
			t.Fatalf("key IDs %q, %q, want %q", sig.keyID(), pub.ID(), pair.ID)
		}
		if err := sig.verify(pub, append(bytes.Clone(index), 'x')); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("a signature verified against a changed index: %v", err)
		}
		if err := sig.verify(otherPub, index); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("a signature verified against another key: %v", err)
		}
	})
}

func FuzzParseKeyAndSignatureText(f *testing.F) {
	pair, err := GenerateKey()
	if err != nil {
		f.Fatal(err)
	}
	sig, err := Sign([]byte(pair.Secret), []byte("index"), "index.json", time.Unix(1700000000, 0))
	if err != nil {
		f.Fatal(err)
	}
	f.Add("fuzz", pair.Public, pair.Secret, sig)
	f.Add("pluxy", strings.Split(pair.Public, "\n")[1], "", sig[:len(sig)-1])
	f.Add("", "", "", []byte(nil))
	f.Add("a", "Ed", "untrusted comment: pluxy-pack secret key x\nAAAA", []byte("untrusted comment:\n\ntrusted comment: \n\n"))
	f.Fuzz(func(t *testing.T, name, pubText, secretText string, sigText []byte) {
		if k, err := ParsePublicKey(name, pubText); err == nil {
			back, err := ParsePublicKey(name, FormatPublicKey(k))
			if err != nil || back.ID() != k.ID() || FormatPublicKey(back) != FormatPublicKey(k) {
				t.Fatalf("a public key %q does not survive FormatPublicKey: %v", pubText, err)
			}
		}
		if id, err := SecretKeyID([]byte(secretText)); err == nil {
			if s, err := parseSecretKey([]byte(secretText)); err != nil || s.ID() != id {
				t.Fatalf("SecretKeyID and parseSecretKey disagree on %q", secretText)
			}
		}
		if s, err := parseSignature(sigText); err == nil {
			s.timestamp()
			s.keyID()
		}
	})
}
