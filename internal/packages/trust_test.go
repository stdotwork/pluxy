package packages

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
)

var signedAt = time.Unix(1700000000, 0)

func newKey(t *testing.T, name string) (KeyPair, PublicKey) {
	t.Helper()
	kp, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ParsePublicKey(name, kp.Public)
	if err != nil {
		t.Fatal(err)
	}
	return kp, pub
}

func decodeMap(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func writeSignedIndex(t *testing.T, dir string, m map[string]any, kp *KeyPair) (path string, body []byte) {
	t.Helper()
	return writeSignedIndexAt(t, dir, m, kp, signedAt)
}

func writeSignedIndexAt(t *testing.T, dir string, m map[string]any, kp *KeyPair, at time.Time) (path string, body []byte) {
	t.Helper()
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(dir, "index.json")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if kp != nil {
		sig, err := Sign([]byte(kp.Secret), body, "index.json", at)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+SignatureSuffix, sig, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return path, body
}

func readLocal(path string, v Verifier, bundled bool) (*Index, error) {
	return ReadIndex(context.Background(), nil, Registry{Name: "test", URL: path, Bundled: bundled}, v)
}

func tieredIndex(t *testing.T, keyID string) map[string]any {
	t.Helper()
	m := decodeMap(t, `{"registry_version": 1, "packages": {
		"acme/verified": {"title": "Alpha", "tier": "verified"},
		"acme/pick": {"tier": "pick"},
		"acme/plain": {},
		"acme/unverified": {"tier": "unverified"},
		"acme/cloak": {"tier": "verified", "categories": ["cloaking"]},
		"acme/filter": {"tier": "verified", "categories": ["filter-rewrite"]},
		"acme/benign": {"tier": "verified", "categories": ["themes"]}
	}}`)
	if keyID != "" {
		m["key_id"] = keyID
	}
	return m
}

func TestSignedIndexTiersFollowTheEntry(t *testing.T) {
	kp, pub := newKey(t, "acme")
	path, _ := writeSignedIndex(t, t.TempDir(), tieredIndex(t, kp.ID), &kp)
	ix, err := readLocal(path, Verifier{Keys: []PublicKey{pub}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if tr := ix.Trust(); tr.Signer != "acme" || tr.KeyID != kp.ID || tr.Official {
		t.Errorf("trust = %+v, want signer acme with key %s, not official", tr, kp.ID)
	}
	for id, want := range map[string]string{
		"acme/verified":   TierVerified,
		"acme/pick":       TierVerified,
		"acme/plain":      TierUnverified,
		"acme/unverified": TierUnverified,
		"acme/cloak":      TierUnverified,
		"acme/filter":     TierUnverified,
		"acme/benign":     TierVerified,
		"acme/missing":    TierUnverified,
	} {
		tier, signer := ix.TierOf(id)
		wantSigner := ""
		if want == TierVerified {
			wantSigner = "acme"
		}
		if tier != want || signer != wantSigner {
			t.Errorf("%s: tier %q signer %q, want %q signer %q", id, tier, signer, want, wantSigner)
		}
	}
}

func TestTamperedIndexNeverReads(t *testing.T) {
	kp, pub := newKey(t, "acme")
	v := Verifier{Keys: []PublicKey{pub}}
	dir := t.TempDir()
	path, body := writeSignedIndex(t, dir, tieredIndex(t, kp.ID), &kp)
	sig, err := os.ReadFile(path + SignatureSuffix)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readLocal(path, v, false); err != nil {
		t.Fatalf("the untouched pair does not read: %v", err)
	}

	edited := bytes.Replace(body, []byte("Alpha"), []byte("Alphb"), 1)
	if bytes.Equal(edited, body) {
		t.Fatal("the edit changed nothing")
	}
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readLocal(path, v, false); !errors.Is(err, ErrBadSignature) {
		t.Errorf("an index changed by one byte: %v, want ErrBadSignature", err)
	}

	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	comment := strings.Replace(string(sig), "timestamp:1700000000", "timestamp:1700000001", 1)
	if comment == string(sig) {
		t.Fatal("the trusted comment edit changed nothing")
	}
	if err := os.WriteFile(path+SignatureSuffix, []byte(comment), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readLocal(path, v, false); !errors.Is(err, ErrBadSignature) {
		t.Errorf("a signature with an edited trusted comment: %v, want ErrBadSignature", err)
	}
}

func TestSignatureOfAnotherAlgorithmIsRefusedByName(t *testing.T) {
	kp, pub := newKey(t, "acme")
	path, _ := writeSignedIndex(t, t.TempDir(), tieredIndex(t, kp.ID), &kp)
	sig, err := os.ReadFile(path + SignatureSuffix)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(sig), "\n")
	raw, err := base64.StdEncoding.DecodeString(lines[1])
	if err != nil {
		t.Fatal(err)
	}
	raw[0], raw[1] = 'E', 'D'
	lines[1] = base64.StdEncoding.EncodeToString(raw)
	if err := os.WriteFile(path+SignatureSuffix, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = readLocal(path, Verifier{Keys: []PublicKey{pub}}, false)
	if err == nil || !strings.Contains(err.Error(), "algorithm") || !strings.Contains(err.Error(), "ED") {
		t.Errorf("a prehashed signature: %v, want an error naming the algorithm ED", err)
	}
	if errors.Is(err, ErrBadSignature) {
		t.Errorf("the prehashed signature was checked as an Ed25519 one: %v", err)
	}
}

func TestIndexSignedByAKeyCoreDoesNotTrustReadsAsUnverified(t *testing.T) {
	kp, _ := newKey(t, "acme")
	_, other := newKey(t, "other")
	path, _ := writeSignedIndex(t, t.TempDir(), tieredIndex(t, kp.ID), &kp)
	for name, v := range map[string]Verifier{"no keys": {}, "another key": {Keys: []PublicKey{other}}} {
		ix, err := readLocal(path, v, false)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tr := ix.Trust(); tr.KeyID != kp.ID || tr.Signer != "" || tr.Official {
			t.Errorf("%s: trust = %+v, want the key ID %s and no signer", name, tr, kp.ID)
		}
		if ix.Verified() {
			t.Errorf("%s: an index signed by an untrusted key is verified", name)
		}
		for id := range ix.Packages {
			if tier, signer := ix.TierOf(id); tier != TierUnverified || signer != "" {
				t.Errorf("%s: %s is %q signer %q, want unverified", name, id, tier, signer)
			}
		}
	}
}

func TestSignatureAndKeyIDComeTogether(t *testing.T) {
	kp, pub := newKey(t, "acme")
	other, _ := newKey(t, "other")
	v := Verifier{Keys: []PublicKey{pub}}
	cases := map[string]struct {
		keyID string
		sign  *KeyPair
		want  string
	}{
		"key_id with no signature":      {kp.ID, nil, "has no .sig"},
		"signature with no key_id":      {"", &kp, ""},
		"key_id of another key":         {other.ID, &kp, "its signature is by the key " + kp.ID},
		"matching key_id and signature": {kp.ID, &kp, ""},
		"neither key_id nor signature":  {"", nil, ""},
	}
	for name, c := range cases {
		path, _ := writeSignedIndex(t, t.TempDir(), tieredIndex(t, c.keyID), c.sign)
		ix, err := readLocal(path, v, false)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.want == "" && c.keyID == "" && ix.Trust().Signer != "":
			t.Errorf("%s: an index without key_id is signed by %q, want unsigned", name, ix.Trust().Signer)
		case c.want != "" && (err == nil || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want a refusal containing %q", name, err, c.want)
		}
	}
}

func TestBundledTierNeedsTheMatchingDigest(t *testing.T) {
	dir := t.TempDir()
	path, body := writeSignedIndex(t, dir, decodeMap(t, `{"registry_version": 0, "packages": {"acme/x": {}}}`), nil)
	for name, c := range map[string]struct {
		bundled bool
		digest  string
		want    string
	}{
		"bundled with its digest":  {true, digest(body), TierBundled},
		"bundled with another":     {true, digest([]byte("other")), TierUnverified},
		"bundled with no digest":   {true, "", TierUnverified},
		"not bundled, same digest": {false, digest(body), TierUnverified},
	} {
		ix, err := readLocal(path, Verifier{BundledDigest: c.digest}, c.bundled)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tier, signer := ix.TierOf("acme/x"); tier != c.want || signer != "" {
			t.Errorf("%s: tier %q signer %q, want %q", name, tier, signer, c.want)
		}
		if ix.Trust().Bundled != (c.want == TierBundled) {
			t.Errorf("%s: Trust().Bundled = %v", name, ix.Trust().Bundled)
		}
	}
}

func TestBundledIndexSignedByATrustedKeyKeepsItsVerifiedEntries(t *testing.T) {
	kp, pub := newKey(t, "acme")
	path, body := writeSignedIndex(t, t.TempDir(), tieredIndex(t, kp.ID), &kp)
	ix, err := readLocal(path, Verifier{Keys: []PublicKey{pub}, BundledDigest: digest(body)}, true)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"acme/verified": TierVerified, "acme/plain": TierBundled, "acme/cloak": TierBundled} {
		if tier, _ := ix.TierOf(id); tier != want {
			t.Errorf("%s: tier %q, want %q", id, tier, want)
		}
	}
}

const validIndex = `{"registry_version": 1,
	"revoked": [{"id": "acme/y", "versions": ["*"], "reason": "stole tokens"}],
	"packages": {"acme/x": {"title": "X", "summary": "An extension.", "kinds": ["provider"], "suggest": ["setup"],
		"permissions": ["notify", "config.read"], "categories": ["llm"],
		"releases": [{"version": "1.0.0", "protocol": [0], "requires": {"core": "1.0.0"},
			"artifacts": {"any": {"url": "x.tar.gz", "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "size": 10}}}]}}}`

func entryOf(m map[string]any) map[string]any {
	return m["packages"].(map[string]any)["acme/x"].(map[string]any)
}

func downgraded(m map[string]any) map[string]any {
	m["registry_version"] = 0
	delete(m, "revoked")
	e := entryOf(m)
	delete(e, "suggest")
	delete(e, "permissions")
	delete(e, "categories")
	return m
}

func TestIndexVersionRules(t *testing.T) {
	cases := []struct {
		name   string
		change func(m map[string]any)
		want   string
	}{
		{"version 1 as written", func(m map[string]any) {}, ""},
		{"version 0 without the new fields", func(m map[string]any) { downgraded(m) }, ""},
		{"version 0 with key_id", func(m map[string]any) { downgraded(m)["key_id"] = "0123456789ABCDEF" }, "need registry_version"},
		{"version 0 with revoked", func(m map[string]any) {
			downgraded(m)["revoked"] = []any{map[string]any{"id": "acme/y", "versions": []any{"*"}, "reason": "bad"}}
		}, "need registry_version"},
		{"version 0 with suggest", func(m map[string]any) { entryOf(downgraded(m))["suggest"] = []any{"setup"} }, "need registry_version"},
		{"version 0 with permissions", func(m map[string]any) { entryOf(downgraded(m))["permissions"] = []any{"notify"} }, "need registry_version"},
		{"version 0 with categories", func(m map[string]any) { entryOf(downgraded(m))["categories"] = []any{"llm"} }, "need registry_version"},
		{"version 2", func(m map[string]any) { m["registry_version"] = 2 }, "registry_version 2 is not supported"},
		{"key_id in lower case", func(m map[string]any) { m["key_id"] = "0123456789abcdef" }, "16 upper-case hex digits"},
		{"key_id too short", func(m map[string]any) { m["key_id"] = "0123" }, "16 upper-case hex digits"},
		{"revocation without a reason", func(m map[string]any) {
			m["revoked"] = []any{map[string]any{"id": "acme/y", "versions": []any{"*"}}}
		}, "one-line reason"},
		{"revocation without versions", func(m map[string]any) {
			m["revoked"] = []any{map[string]any{"id": "acme/y", "versions": []any{}, "reason": "bad"}}
		}, "versions"},
		{"revocation with a bad version", func(m map[string]any) {
			m["revoked"] = []any{map[string]any{"id": "acme/y", "versions": []any{"not a version"}, "reason": "bad"}}
		}, "is not a version"},
		{"revocation of a bad ID", func(m map[string]any) {
			m["revoked"] = []any{map[string]any{"id": "nope", "versions": []any{"*"}, "reason": "bad"}}
		}, "package ID"},
		{"permission in upper case", func(m map[string]any) { entryOf(m)["permissions"] = []any{"Notify"} }, "not a permission name"},
		{"permission with a space", func(m map[string]any) { entryOf(m)["permissions"] = []any{"two words"} }, "not a permission name"},
		{"empty permission", func(m map[string]any) { entryOf(m)["permissions"] = []any{""} }, "not a permission name"},
		{"requires.core that is not a version", func(m map[string]any) {
			entryOf(m)["releases"].([]any)[0].(map[string]any)["requires"] = map[string]any{"core": "not a version"}
		}, "requires.core"},
	}
	for _, c := range cases {
		m := decodeMap(t, validIndex)
		c.change(m)
		path, _ := writeSignedIndex(t, t.TempDir(), m, nil)
		_, err := readLocal(path, Verifier{}, false)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want a refusal containing %q", c.name, err, c.want)
		}
	}
}

func testRelease(version, core string) Release {
	r := Release{Version: version, Protocol: []int{0}, Artifacts: map[string]Artifact{AnyPlatform: {URL: "x.tar.gz", SHA256: strings.Repeat("a", 64), Size: 10}}}
	if core != "" {
		r.Requires = &Requires{Core: core}
	}
	return r
}

func TestRevokedReleasesAreSkippedOrRefusedWithTheirReason(t *testing.T) {
	ix := &Index{RegistryVersion: 1,
		Revoked: []Revocation{{ID: "acme/x", Versions: []string{"2.0.0"}, Reason: "leaks tokens"}, {ID: "acme/gone", Versions: []string{AllVersions}, Reason: "withdrawn"}},
		Packages: map[string]Package{
			"acme/x":    {Releases: []Release{testRelease("2.0.0", ""), testRelease("1.0.0", "")}},
			"acme/gone": {Releases: []Release{testRelease("1.0.0", ""), testRelease("0.9.0", "")}},
		}}
	for _, c := range []struct {
		id, version string
		reason      string
		revoked     bool
	}{
		{"acme/x", "2.0.0", "leaks tokens", true},
		{"acme/x", "1.0.0", "", false},
		{"acme/gone", "1.0.0", "withdrawn", true},
		{"acme/gone", "0.9.0", "withdrawn", true},
		{"acme/other", "2.0.0", "", false},
	} {
		reason, ok := ix.Revocation(c.id, c.version)
		if ok != c.revoked || reason != c.reason {
			t.Errorf("Revocation(%s, %s) = %q, %v, want %q, %v", c.id, c.version, reason, ok, c.reason, c.revoked)
		}
	}

	rel, _, _, err := ix.pick("acme/x", "", []int{0}, Platform, "1.0.0")
	if err != nil || rel.Version != "1.0.0" {
		t.Errorf("latest of acme/x = %v, %v, want 1.0.0, the release after the revoked one", rel.Version, err)
	}
	if _, _, _, err := ix.pick("acme/x", "2.0.0", []int{0}, Platform, "1.0.0"); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "leaks tokens") {
		t.Errorf("asking for the revoked 2.0.0: %v, want a refusal with the reason", err)
	}
	if _, _, _, err := ix.pick("acme/gone", "", []int{0}, Platform, "1.0.0"); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "withdrawn") {
		t.Errorf("a package revoked in every version: %v, want a refusal with the reason", err)
	}
}

func TestReleaseNeedingANewerCoreIsSkippedOrRefusedNamingTheCore(t *testing.T) {
	ix := &Index{RegistryVersion: 1, Packages: map[string]Package{
		"acme/x": {Releases: []Release{testRelease("2.0.0", "2.0.0"), testRelease("1.0.0", "")}},
	}}
	rel, _, _, err := ix.pick("acme/x", "", []int{0}, Platform, "1.5.0")
	if err != nil || rel.Version != "1.0.0" {
		t.Errorf("latest on core 1.5.0 = %v, %v, want 1.0.0", rel.Version, err)
	}
	_, _, _, err = ix.pick("acme/x", "2.0.0", []int{0}, Platform, "1.5.0")
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "needs core 2.0.0") || !strings.Contains(err.Error(), "1.5.0") {
		t.Errorf("2.0.0 on core 1.5.0: %v, want a refusal naming core 2.0.0 and 1.5.0", err)
	}
	rel, _, _, err = ix.pick("acme/x", "", []int{0}, Platform, "2.0.0")
	if err != nil || rel.Version != "2.0.0" {
		t.Errorf("latest on core 2.0.0 = %v, %v, want 2.0.0", rel.Version, err)
	}
}

type trustedRegistry struct {
	index string
	root  string
	in    *Installer
}

func newTrustedRegistry(t *testing.T, arc []byte, version int, pkg Package, signer *KeyPair, trust ...PublicKey) trustedRegistry {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ext.tar.gz"), arc, 0o644); err != nil {
		t.Fatal(err)
	}
	pkg.Releases = []Release{{Version: "1.0.0", Protocol: []int{0},
		Artifacts: map[string]Artifact{Platform: {URL: "ext.tar.gz", SHA256: digest(arc), Size: int64(len(arc))}}}}
	ix := Index{RegistryVersion: version, Packages: map[string]Package{"test/ext": pkg}}
	if signer != nil {
		ix.KeyID = signer.ID
	}
	b, err := json.Marshal(ix)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "index.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if signer != nil {
		sig, err := Sign([]byte(signer.Secret), b, "index.json", signedAt)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+SignatureSuffix, sig, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	in, root := installer(t, path)
	in.CoreVersion = "1.0.0"
	in.Verifier = Verifier{Keys: trust}
	return trustedRegistry{index: path, root: root, in: in}
}

func TestFolderSourceNeedsConsentAndStagesNothingWithout(t *testing.T) {
	in, root := installer(t, "")
	dir := goodFolder(t)
	src := Source{Kind: SourceFolder, Path: dir}

	_, err := in.Fetch(context.Background(), Request{Source: src})
	var gate *UnverifiedError
	if !errors.Is(err, ErrUnverified) || !errors.As(err, &gate) {
		t.Fatalf("a folder with no consent: %v, want an UnverifiedError", err)
	}
	if gate.Gate.Tier != TierUnverified || gate.Gate.Notice != UnverifiedNotice || gate.Gate.Source.Path != dir {
		t.Errorf("gate = %+v", gate.Gate)
	}
	if left, err := os.ReadDir(filepath.Join(root, stagingDir)); err == nil && len(left) != 0 {
		t.Errorf("the refused install staged %v", left)
	}
	nothingInstalled(t, root)

	s, err := in.Fetch(context.Background(), Request{Source: src, AllowUnverified: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Discard()
	if s.Tier != TierUnverified || s.Signer != "" {
		t.Errorf("a folder install is %q signed by %q, want unverified", s.Tier, s.Signer)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if p.Tier != TierUnverified || p.Trust() != TierUnverified {
		t.Errorf("committed record tier %q trust %q, want unverified", p.Tier, p.Trust())
	}
}

func TestRegistryGateDescribesTheEntryAndDownloadsNothing(t *testing.T) {
	arc := archive(t, good())
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/reg/index.json":
			_ = json.NewEncoder(w).Encode(Index{RegistryVersion: 1, Packages: map[string]Package{"test/ext": {
				Title: "Test extension", Summary: "Does a thing.", Kinds: []string{KindProvider}, Permissions: []string{"notify", "usage.read"},
				Releases: []Release{{Version: "1.0.0", Protocol: []int{0}, Artifacts: map[string]Artifact{Platform: {URL: "ext.tar.gz", SHA256: digest(arc), Size: int64(len(arc))}}}}}}})
		case "/reg/ext.tar.gz":
			_, _ = w.Write(arc)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	in, root := installer(t, srv.URL+"/reg/index.json")
	in.Client = srv.Client()
	in.CoreVersion = "1.0.0"

	_, err := in.Fetch(context.Background(), byName("test/ext"))
	var gate *UnverifiedError
	if !errors.Is(err, ErrUnverified) || !errors.As(err, &gate) {
		t.Fatalf("an unsigned registry with no consent: %v, want an UnverifiedError", err)
	}
	g := gate.Gate
	if g.ID != "test/ext" || g.Version != "1.0.0" || g.Title != "Test extension" || g.Summary != "Does a thing." ||
		!slices.Equal(g.Kinds, []string{KindProvider}) || !slices.Equal(g.Permissions, []string{"notify", "usage.read"}) ||
		g.Tier != TierUnverified || g.KeyID != "" || g.Notice != UnverifiedNotice {
		t.Errorf("gate = %+v", g)
	}
	mu.Lock()
	downloaded := hits["/reg/ext.tar.gz"]
	mu.Unlock()
	if downloaded != 0 {
		t.Errorf("the archive was requested %d times before the user consented", downloaded)
	}
	nothingInstalled(t, root)

	s, err := in.Fetch(context.Background(), Request{Source: Source{Kind: SourceRegistry, ID: "test/ext"}, AllowUnverified: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Discard()
	mu.Lock()
	downloaded = hits["/reg/ext.tar.gz"]
	mu.Unlock()
	if downloaded != 1 || s.Tier != TierUnverified || s.Signer != "" {
		t.Errorf("with consent: %d downloads, tier %q signer %q, want 1, unverified", downloaded, s.Tier, s.Signer)
	}
}

func TestTrustedSignatureSkipsTheGateAndRecordsTheSigner(t *testing.T) {
	arc := archive(t, good())
	kp, pub := newKey(t, "acme")
	r := newTrustedRegistry(t, arc, 1, Package{Tier: TierVerified}, &kp, pub)
	s, err := r.in.Fetch(context.Background(), byName("test/ext"))
	if err != nil {
		t.Fatalf("a verified package with no consent: %v", err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if p.Tier != TierVerified || p.Signer != "acme" || p.Trust() != TierVerified {
		t.Errorf("record = tier %q signer %q, want verified by acme", p.Tier, p.Signer)
	}
}

func TestTrustedSignatureDoesNotVouchForAnEntryThatClaimsNothing(t *testing.T) {
	arc := archive(t, good())
	kp, pub := newKey(t, "acme")
	for name, pkg := range map[string]Package{
		"no tier":             {},
		"tier unverified":     {Tier: TierUnverified},
		"verified but cloaks": {Tier: TierVerified, Categories: []string{"cloaking"}},
	} {
		r := newTrustedRegistry(t, arc, 1, pkg, &kp, pub)
		_, err := r.in.Fetch(context.Background(), byName("test/ext"))
		if !errors.Is(err, ErrUnverified) {
			t.Errorf("%s: %v, want the gate", name, err)
		}
		nothingInstalled(t, r.root)
	}
}

func TestIndexSignedByAnUntrustedKeyGatesAndNamesTheKey(t *testing.T) {
	arc := archive(t, good())
	kp, _ := newKey(t, "acme")
	_, other := newKey(t, "other")
	r := newTrustedRegistry(t, arc, 1, Package{Tier: TierVerified}, &kp, other)
	_, err := r.in.Fetch(context.Background(), byName("test/ext"))
	var gate *UnverifiedError
	if !errors.As(err, &gate) || gate.Gate.KeyID != kp.ID {
		t.Fatalf("an untrusted key's index: %v, want a gate naming the key %s", err, kp.ID)
	}
	if !strings.Contains(err.Error(), kp.ID) || !strings.Contains(err.Error(), "does not trust") {
		t.Errorf("error text = %q", err)
	}
	nothingInstalled(t, r.root)
}

func permissionArchive(t *testing.T, top, ui []string) []byte {
	t.Helper()
	m := map[string]any{"manifest_version": 2, "id": "test/ext", "version": "1.0.0", "title": "Test", "summary": "Test.",
		"protocol": []int{0}, "programs": map[string]string{Platform: "bin/ext"}}
	files := []entry{{name: "bin/ext", body: "#!/bin/sh\n"}}
	if top != nil {
		m["permissions"] = top
	}
	if ui != nil {
		m["ui"] = map[string]any{"version": 0, "dir": "ui", "permissions": ui,
			"pages": []any{map[string]any{"id": "main", "title": "Main", "short": "Main", "path": "index.html"}}}
		files = append(files, entry{name: "ui/index.html", body: "<p>hi</p>"})
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return archive(t, append([]entry{{name: "pluxy-extension.json", body: string(b)}}, files...))
}

func TestManifestPermissionsMustBeListedByTheEntry(t *testing.T) {
	for _, c := range []struct {
		name    string
		top, ui []string
		version int
		listed  []string
		refused string
	}{
		{"top-level permission not listed", []string{"notify"}, nil, 1, nil, "notify"},
		{"top-level permission listed", []string{"notify"}, nil, 1, []string{"notify"}, ""},
		{"one of two not listed", []string{"notify", "usage.read"}, nil, 1, []string{"notify"}, "usage.read"},
		{"ui permission not listed", nil, []string{"config.read"}, 1, []string{"notify"}, "config.read"},
		{"ui permission listed", nil, []string{"config.read"}, 1, []string{"config.read"}, ""},
		{"version 0 index asks nothing", []string{"notify"}, []string{"config.read"}, 0, nil, ""},
	} {
		r := newTrustedRegistry(t, permissionArchive(t, c.top, c.ui), c.version, Package{Permissions: c.listed}, nil)
		s, err := r.in.Fetch(context.Background(), Request{Source: Source{Kind: SourceRegistry, ID: "test/ext"}, AllowUnverified: true})
		if c.refused == "" {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
				continue
			}
			s.Discard()
			continue
		}
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.refused) || !strings.Contains(err.Error(), "registry entry does not list") {
			t.Errorf("%s: %v, want a refusal naming %s", c.name, err, c.refused)
		}
		nothingInstalled(t, r.root)
	}
}

func TestPublicKeyParsing(t *testing.T) {
	kp, _ := newKey(t, "acme")
	lines := strings.Split(strings.TrimSpace(kp.Public), "\n")
	if len(lines) != 2 {
		t.Fatalf("the .pub file is %q, want two lines", kp.Public)
	}
	for name, text := range map[string]string{"both lines": kp.Public, "the key line": lines[1], "the key line with a newline": lines[1] + "\n"} {
		k, err := ParsePublicKey("acme", text)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if k.ID() != kp.ID || k.Name != "acme" {
			t.Errorf("%s: parsed %q with ID %s, want acme with %s", name, k.Name, k.ID(), kp.ID)
		}
		if got := FormatPublicKey(k); got != lines[1] {
			t.Errorf("%s: FormatPublicKey = %q, want the key line %q", name, got, lines[1])
		}
		again, err := ParsePublicKey("acme", FormatPublicKey(k))
		if err != nil || again.ID() != k.ID() || FormatPublicKey(again) != FormatPublicKey(k) {
			t.Errorf("%s: no round trip: %v", name, err)
		}
	}

	raw, err := base64.StdEncoding.DecodeString(lines[1])
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.StdEncoding.EncodeToString
	wrongPrefix := slices.Clone(raw)
	wrongPrefix[0] = 'X'
	for name, c := range map[string]struct{ name, text string }{
		"empty name":                         {"", lines[1]},
		"upper-case name":                    {"Acme", lines[1]},
		"leading dash":                       {"-acme", lines[1]},
		"space in name":                      {"a b", lines[1]},
		"name too long":                      {strings.Repeat("a", 33), lines[1]},
		"too short":                          {"acme", enc(raw[:len(raw)-1])},
		"too long":                           {"acme", enc(append(slices.Clone(raw), 0))},
		"wrong prefix":                       {"acme", enc(wrongPrefix)},
		"not base64":                         {"acme", "not a key!"},
		"empty":                              {"acme", ""},
		"two lines, the first not a comment": {"acme", "a line\n" + lines[1]},
	} {
		if _, err := ParsePublicKey(c.name, c.text); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := ParsePublicKey("a", lines[1]); err != nil {
		t.Errorf("a one-letter name: %v", err)
	}
	if _, err := ParsePublicKey(strings.Repeat("a", 32), lines[1]); err != nil {
		t.Errorf("a 32-letter name: %v", err)
	}
}

func TestGateCarriesTheFilesShownAndConsentIsBoundToThem(t *testing.T) {
	arc := archive(t, good())
	r := newTrustedRegistry(t, arc, 1, Package{Kinds: []string{KindProvider}}, nil)
	_, err := r.in.Fetch(context.Background(), byName("test/ext"))
	var gate *UnverifiedError
	if !errors.As(err, &gate) {
		t.Fatalf("an unsigned registry with no consent: %v, want the gate", err)
	}
	if gate.Gate.SHA256 != digest(arc) || gate.Gate.Size != int64(len(arc)) {
		t.Fatalf("gate offers sha256 %q size %d, want %s and %d", gate.Gate.SHA256, gate.Gate.Size, digest(arc), len(arc))
	}
	shown := Request{Source: Source{Kind: SourceRegistry, ID: "test/ext"}, Version: gate.Gate.Version, AllowUnverified: true, ExpectSHA256: gate.Gate.SHA256}

	s, err := r.in.Fetch(context.Background(), shown)
	if err != nil {
		t.Fatalf("consent to the files that were shown: %v", err)
	}
	s.Discard()

	swapped := archive(t, append(good(), entry{name: "extra.txt", body: "not what was shown"}))
	if digest(swapped) == gate.Gate.SHA256 {
		t.Fatal("the swapped archive has the digest of the shown one")
	}
	r.in.Registries[0].URL = newTrustedRegistry(t, swapped, 1, Package{Kinds: []string{KindProvider}}, nil).index
	_, err = r.in.Fetch(context.Background(), shown)
	if !errors.Is(err, ErrChanged) || !strings.HasPrefix(err.Error(), "registry test now offers test/ext 1.0.0 ") || !strings.Contains(err.Error(), "Nothing was installed") ||
		strings.Contains(err.Error(), digest(swapped)) || strings.Contains(err.Error(), gate.Gate.SHA256) {
		t.Fatalf("consent after the index offers other files: %v, want a plain conflict naming the registry and release, with no digest", err)
	}
	nothingInstalled(t, r.root)

	shown.ExpectSHA256 = ""
	s, err = r.in.Fetch(context.Background(), shown)
	if err != nil {
		t.Fatalf("a request that expects no digest: %v", err)
	}
	s.Discard()
}

func TestEntryKindsMustMatchWhatTheManifestAdds(t *testing.T) {
	for _, c := range []struct {
		name    string
		kinds   []string
		version int
		refused bool
	}{
		{"entry says theme, program runs", []string{KindTheme}, 1, true},
		{"entry says provider, program runs", []string{KindProvider}, 1, false},
		{"entry lists both, manifest adds one", []string{KindTheme, KindProvider}, 1, true},
		{"entry lists no kinds", nil, 1, false},
		{"version 0 index asks nothing", []string{KindTheme}, 0, false},
	} {
		r := newTrustedRegistry(t, archive(t, good()), c.version, Package{Kinds: c.kinds}, nil)
		s, err := r.in.Fetch(context.Background(), Request{Source: Source{Kind: SourceRegistry, ID: "test/ext"}, AllowUnverified: true})
		if !c.refused {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
				continue
			}
			s.Discard()
			continue
		}
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), KindProvider) || !strings.Contains(err.Error(), KindTheme) || !strings.Contains(err.Error(), "registry entry says") {
			t.Errorf("%s: %v, want a refusal naming the manifest's and the entry's kinds", c.name, err)
		}
		nothingInstalled(t, r.root)
	}
}

func TestRegistryGateCarriesReadsPrompt(t *testing.T) {
	arc := archive(t, []entry{{name: "pluxy-extension.json", body: virtualModelManifest("prompt")}, {name: "bin/ext", body: "#!/bin/sh\n"}})
	for name, c := range map[string]struct {
		version int
		pkg     Package
		want    bool
	}{
		"v1 says true":          {1, Package{Kinds: []string{host.KindVirtualModel}, ReadsPrompt: true}, true},
		"v1 omits flag":         {1, Package{Kinds: []string{host.KindVirtualModel}}, false},
		"v0 with virtual_model": {0, Package{Kinds: []string{host.KindVirtualModel}}, true},
		"v0 with provider only": {0, Package{Kinds: []string{KindProvider}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTrustedRegistry(t, arc, c.version, c.pkg, nil)
			_, err := r.in.Fetch(context.Background(), byName("test/ext"))
			g := gateOf(t, err)
			if g.ReadsPrompt != c.want {
				t.Errorf("gate ReadsPrompt = %v, want %v", g.ReadsPrompt, c.want)
			}
			nothingInstalled(t, r.root)
		})
	}
}

func TestManifestPromptReadingMustBeListedByTheEntry(t *testing.T) {
	reads := archive(t, []entry{{name: "pluxy-extension.json", body: virtualModelManifest("prompt")}, {name: "bin/ext", body: "#!/bin/sh\n"}})
	blind := archive(t, []entry{{name: "pluxy-extension.json", body: virtualModelManifest()}, {name: "bin/ext", body: "#!/bin/sh\n"}})
	for _, c := range []struct {
		name    string
		arc     []byte
		version int
		listed  bool
		kind    string
		refused bool
	}{
		{"reads prompt but v1 entry omits it", reads, 1, false, "", true},
		{"reads prompt and v1 entry says so", reads, 1, true, "", false},
		{"does not read prompt but v1 entry says so", blind, 1, true, "", false},
		{"reads prompt in a v0 index that lists a virtual model", reads, 0, false, host.KindVirtualModel, false},
		{"reads prompt in a v0 index that lists a provider", reads, 0, false, KindProvider, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newTrustedRegistry(t, c.arc, c.version, Package{ReadsPrompt: c.listed, Kind: c.kind}, nil)
			s, err := r.in.Fetch(context.Background(), Request{Source: Source{Kind: SourceRegistry, ID: "test/ext"}, AllowUnverified: true})
			if !c.refused {
				if err != nil {
					t.Fatalf("%v", err)
				}
				s.Discard()
				return
			}
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "reads the text of your requests") || !strings.Contains(err.Error(), "registry entry does not say") {
				t.Errorf("%v, want ErrRefused saying it reads prompts", err)
			}
			nothingInstalled(t, r.root)
		})
	}
}

func TestRegistryBehindARedirectResolvesItsSignatureAndArchiveAgainstTheFinalURL(t *testing.T) {
	arc := archive(t, good())
	kp, pub := newKey(t, "acme")
	body, err := json.Marshal(Index{RegistryVersion: 1, KeyID: kp.ID, Packages: map[string]Package{"test/ext": {Tier: TierVerified, Releases: []Release{{Version: "1.0.0", Protocol: []int{0},
		Artifacts: map[string]Artifact{Platform: {URL: "ext.tar.gz", SHA256: digest(arc), Size: int64(len(arc))}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := Sign([]byte(kp.Secret), body, "index.json", signedAt)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var hits []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/old/index.json":
			http.Redirect(w, r, "/new/index.json", http.StatusFound)
		case "/new/index.json":
			_, _ = w.Write(body)
		case "/new/index.json.sig":
			_, _ = w.Write(sig)
		case "/new/ext.tar.gz":
			_, _ = w.Write(arc)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ix, err := ReadIndex(context.Background(), srv.Client(), Registry{Name: "moved", URL: srv.URL + "/old/index.json"}, Verifier{Keys: []PublicKey{pub}})
	if err != nil {
		t.Fatalf("a signed index behind a redirect: %v", err)
	}
	if !ix.Verified() || ix.Base() != srv.URL+"/new/index.json" {
		t.Errorf("verified %v, base %q, want verified and %s", ix.Verified(), ix.Base(), srv.URL+"/new/index.json")
	}

	in, _ := installer(t, srv.URL+"/old/index.json")
	in.Client = srv.Client()
	in.CoreVersion = "1.0.0"
	in.Verifier = Verifier{Keys: []PublicKey{pub}}
	s, err := in.Fetch(context.Background(), byName("test/ext"))
	if err != nil {
		t.Fatalf("installing from a registry behind a redirect: %v", err)
	}
	defer s.Discard()
	if s.Tier != TierVerified || s.Signer != "acme" {
		t.Errorf("tier %q signer %q, want verified by acme", s.Tier, s.Signer)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range hits {
		if strings.HasPrefix(p, "/old/") && p != "/old/index.json" {
			t.Errorf("%s was requested: the signature and the archive belong next to the final index", p)
		}
	}
}

func TestGateSaysWhoSignedTheRegistryAndWhetherCoreTrustsThem(t *testing.T) {
	arc := archive(t, good())
	kp, pub := newKey(t, "acme")
	_, other := newKey(t, "other")
	for _, c := range []struct {
		name         string
		trust        PublicKey
		wantSignedBy string
		wantKeyID    string
		wantText     string
		notText      string
	}{
		{"trusted key, entry claims nothing", pub, "acme", "", "does not mark this package as verified", "does not trust"},
		{"untrusted key", other, "", kp.ID, "which core does not trust", "does not mark"},
	} {
		r := newTrustedRegistry(t, arc, 1, Package{}, &kp, c.trust)
		_, err := r.in.Fetch(context.Background(), byName("test/ext"))
		var gate *UnverifiedError
		if !errors.As(err, &gate) {
			t.Errorf("%s: %v, want the gate", c.name, err)
			continue
		}
		if gate.Gate.SignedBy != c.wantSignedBy || gate.Gate.KeyID != c.wantKeyID {
			t.Errorf("%s: gate signed by %q key %q, want %q and %q", c.name, gate.Gate.SignedBy, gate.Gate.KeyID, c.wantSignedBy, c.wantKeyID)
		}
		if !strings.Contains(err.Error(), c.wantText) || strings.Contains(err.Error(), c.notText) {
			t.Errorf("%s: error text = %q, want it to say %q and not %q", c.name, err, c.wantText, c.notText)
		}
		nothingInstalled(t, r.root)
	}
}

func signWithComment(t *testing.T, secret, index []byte, trusted string) []byte {
	t.Helper()
	s, err := parseSecretKey(secret)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(s.priv, index)
	global := ed25519.Sign(s.priv, slices.Concat(sig, []byte(trusted)))
	return []byte(sigComment + "\n" + encodeKey(s.id, sig) + "\n" + trustedPrefix + trusted + "\n" + base64.StdEncoding.EncodeToString(global) + "\n")
}

func TestReplayedOlderSignedIndexIsRefused(t *testing.T) {
	kp, pub := newKey(t, "acme")
	untrusted, untrustedPub := newKey(t, "stranger")
	t1 := signedAt
	t2 := signedAt.Add(time.Hour)
	t3 := signedAt.Add(2 * time.Hour)

	var saves int
	var saved map[string]SignedAt
	times := NewSignedTimes(nil, func(m map[string]SignedAt) {
		saves++
		saved = m
	})
	v := Verifier{Keys: []PublicKey{pub}, Times: times}

	dir := t.TempDir()
	path, _ := writeSignedIndexAt(t, dir, tieredIndex(t, kp.ID), &kp, t2)
	if _, err := readLocal(path, v, false); err != nil {
		t.Fatalf("first read at t2: %v", err)
	}
	if saves != 1 || saved[signedTimeKey(path)] != (SignedAt{Time: t2.Unix(), KeyID: kp.ID}) {
		t.Fatalf("after t2: saves=%d saved=%v, want 1 save with key %s=%d", saves, saved, signedTimeKey(path), t2.Unix())
	}

	if _, err := readLocal(path, v, false); err != nil {
		t.Fatalf("equal timestamp read: %v", err)
	}
	if saves != 1 {
		t.Errorf("equal timestamp triggered save: saves=%d, want 1", saves)
	}

	writeSignedIndexAt(t, dir, tieredIndex(t, kp.ID), &kp, t1)
	_, err := readLocal(path, v, false)
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), t1.UTC().Format(time.RFC3339)) || !strings.Contains(err.Error(), t2.UTC().Format(time.RFC3339)) {
		t.Fatalf("older signed index: %v, want ErrRefused naming %s and %s", err, t1.UTC().Format(time.RFC3339), t2.UTC().Format(time.RFC3339))
	}
	if saves != 1 {
		t.Errorf("refused older index triggered save: saves=%d", saves)
	}

	writeSignedIndexAt(t, dir, tieredIndex(t, kp.ID), &kp, t3)
	if _, err := readLocal(path, v, false); err != nil {
		t.Fatalf("newer index at t3: %v", err)
	}
	if saves != 2 || saved[signedTimeKey(path)].Time != t3.Unix() {
		t.Errorf("after t3: saves=%d saved=%v, want 2 saves with %d", saves, saved, t3.Unix())
	}

	untrustedDir := t.TempDir()
	untrustedPath, _ := writeSignedIndexAt(t, untrustedDir, tieredIndex(t, untrusted.ID), &untrusted, t1)
	if _, err := readLocal(untrustedPath, v, false); err != nil {
		t.Fatalf("untrusted-key index: %v", err)
	}
	unsignedDir := t.TempDir()
	unsignedPath, _ := writeSignedIndexAt(t, unsignedDir, tieredIndex(t, ""), nil, t1)
	if _, err := readLocal(unsignedPath, v, false); err != nil {
		t.Fatalf("unsigned index: %v", err)
	}
	if saves != 2 {
		t.Errorf("untrusted or unsigned index recorded a time: saves=%d, want 2", saves)
	}

	writeSignedIndexAt(t, dir, tieredIndex(t, ""), nil, t3)
	if _, err := readLocal(path, v, false); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "not signed by a key core trusts") {
		t.Errorf("unsigned copy of a registry read signed before: %v, want ErrRefused", err)
	}
	writeSignedIndexAt(t, dir, tieredIndex(t, untrusted.ID), &untrusted, t3)
	if _, err := readLocal(path, v, false); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "not signed by a key core trusts") {
		t.Errorf("copy signed by an untrusted key of a registry read signed before: %v, want ErrRefused", err)
	}
	if ix, err := readLocal(path, Verifier{Keys: []PublicKey{untrustedPub}, Times: times}, false); err != nil || !ix.Verified() {
		t.Errorf("once its key is no longer trusted, the time recorded under it binds nothing: %v", err)
	}
	if saves != 3 || saved[signedTimeKey(path)] != (SignedAt{Time: t3.Unix(), KeyID: untrusted.ID}) {
		t.Errorf("a read verified by another trusted key records it: saves=%d saved=%v", saves, saved)
	}
	writeSignedIndexAt(t, dir, tieredIndex(t, kp.ID), &kp, t3.Add(time.Hour))
	if _, err := readLocal(path, Verifier{Keys: []PublicKey{pub, untrustedPub}, Times: times}, false); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "signed by another key") {
		t.Errorf("a newer copy signed by another trusted key than the one recorded: %v, want ErrRefused", err)
	}
	times.Forget(untrusted.ID)
	if _, ok := saved[signedTimeKey(path)]; saves != 4 || ok {
		t.Errorf("Forget left the time recorded under the key: saves=%d saved=%v", saves, saved)
	}
	writeSignedIndexAt(t, dir, tieredIndex(t, kp.ID), &kp, t1)
	if _, err := readLocal(path, v, false); err != nil {
		t.Errorf("after Forget, an older index reads: %v", err)
	}
	ahead := time.Now().Add(48 * time.Hour)
	writeSignedIndexAt(t, dir, tieredIndex(t, kp.ID), &kp, ahead)
	if _, err := readLocal(path, v, false); err != nil {
		t.Fatalf("index signed ahead of core's clock: %v", err)
	}
	writeSignedIndexAt(t, dir, tieredIndex(t, kp.ID), &kp, t2)
	if _, err := readLocal(path, v, false); err != nil {
		t.Errorf("a time more than a day ahead of core's clock was recorded and refused the next index: %v", err)
	}
	saves = 0

	bundledDir := t.TempDir()
	bundledPath, bundledBody := writeSignedIndexAt(t, bundledDir, tieredIndex(t, kp.ID), &kp, t3)
	bv := Verifier{Keys: []PublicKey{pub}, BundledDigest: digest(bundledBody), Times: times}
	if _, err := readLocal(bundledPath, bv, true); err != nil {
		t.Fatalf("bundled index at t3: %v", err)
	}
	writeSignedIndexAt(t, bundledDir, tieredIndex(t, kp.ID), &kp, t1)
	if _, err := readLocal(bundledPath, bv, true); err != nil {
		t.Fatalf("older bundled index: %v", err)
	}
	if saves != 0 {
		t.Errorf("bundled index recorded a time: saves=%d, want 0", saves)
	}
	unstamped := Verifier{Keys: []PublicKey{pub}, BundledDigest: digest([]byte("another build")), Times: times}
	writeSignedIndexAt(t, bundledDir, tieredIndex(t, kp.ID), &kp, t3)
	if _, err := readLocal(bundledPath, unstamped, true); err != nil {
		t.Fatalf("bundled registry whose index is not the build's, at t3: %v", err)
	}
	writeSignedIndexAt(t, bundledDir, tieredIndex(t, kp.ID), &kp, t1)
	if _, err := readLocal(bundledPath, unstamped, true); !errors.Is(err, ErrRefused) {
		t.Errorf("an older copy in the bundled registry that is not the build's index: %v, want ErrRefused", err)
	}
	saves = 0

	for name, comment := range map[string]string{
		"no timestamp":  "file:index.json",
		"bad timestamp": "timestamp:soon\tfile:index.json",
	} {
		badDir := t.TempDir()
		badPath, badBody := writeSignedIndexAt(t, badDir, tieredIndex(t, kp.ID), nil, t3)
		if err := os.WriteFile(badPath+SignatureSuffix, signWithComment(t, []byte(kp.Secret), badBody, comment), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readLocal(badPath, v, false); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v, want ErrRefused", name, err)
		}
	}

	body, err := json.Marshal(tieredIndex(t, kp.ID))
	if err != nil {
		t.Fatal(err)
	}
	sigT2, err := Sign([]byte(kp.Secret), body, "index.json", t2)
	if err != nil {
		t.Fatal(err)
	}
	sigT1, err := Sign([]byte(kp.Secret), body, "index.json", t1)
	if err != nil {
		t.Fatal(err)
	}
	var targetMu sync.Mutex
	target := "/v2/index.json"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/entry/index.json":
			targetMu.Lock()
			dst := target
			targetMu.Unlock()
			http.Redirect(w, r, dst, http.StatusFound)
		case "/v2/index.json", "/v1/index.json":
			_, _ = w.Write(body)
		case "/v2/index.json.sig":
			_, _ = w.Write(sigT2)
		case "/v1/index.json.sig":
			_, _ = w.Write(sigT1)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	configuredURL := srv.URL + "/entry/index.json?token=secret-value"
	reg := Registry{Name: "redirected", URL: configuredURL}
	if _, err := ReadIndex(context.Background(), srv.Client(), reg, v); err != nil {
		t.Fatalf("redirected index at t2: %v", err)
	}
	for k := range saved {
		if strings.Contains(k, "secret-value") || strings.Contains(k, "https://") {
			t.Errorf("recorded key leaked URL: %q", k)
		}
	}
	if saved[signedTimeKey(configuredURL)].Time != t2.Unix() {
		t.Errorf("redirected index not keyed by configured URL: %v", saved)
	}
	targetMu.Lock()
	target = "/v1/index.json"
	targetMu.Unlock()
	if _, err := ReadIndex(context.Background(), srv.Client(), reg, v); !errors.Is(err, ErrRefused) {
		t.Errorf("replayed older index via another redirect target: %v, want ErrRefused", err)
	}
}

func TestGitHubReleaseAssetsBehindTheirStorageRedirectInstall(t *testing.T) {
	arc := archive(t, good())
	kp, pub := newKey(t, "acme")
	body, err := json.Marshal(Index{RegistryVersion: 1, KeyID: kp.ID, Packages: map[string]Package{"test/ext": {Tier: TierVerified, Releases: []Release{{Version: "1.0.0", Protocol: []int{0},
		Artifacts: map[string]Artifact{Platform: {URL: "ext.tar.gz", SHA256: digest(arc), Size: int64(len(arc))}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := Sign([]byte(kp.Secret), body, "index.json", signedAt)
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string][]byte{"index.json": body, "index.json.sig": sig, "ext.tar.gz": arc}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(r.URL.Path, "/acme/ext/releases/latest/download/"); ok {
			http.Redirect(w, r, "/acme/ext/releases/download/v1.0.0/"+name, http.StatusFound)
			return
		}
		if name, ok := strings.CutPrefix(r.URL.Path, "/acme/ext/releases/download/v1.0.0/"); ok {
			http.Redirect(w, r, "/storage/3f1c9a7e?name="+name, http.StatusFound)
			return
		}
		b, ok := stored[r.URL.Query().Get("name")]
		if !ok || r.URL.Path != "/storage/3f1c9a7e" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	for _, src := range []Source{
		{Kind: SourceGitHub, Repo: "acme/ext"},
		{Kind: SourceGitHub, Repo: "acme/ext", Tag: "v1.0.0"},
		{Kind: SourceURL, URL: srv.URL + "/acme/ext/releases/latest/download/index.json", ID: "test/ext"},
	} {
		in, _ := installer(t, "")
		in.Client, in.GitHubURL = srv.Client(), srv.URL
		in.CoreVersion = "1.0.0"
		in.Verifier = Verifier{Keys: []PublicKey{pub}}
		s, err := in.Fetch(context.Background(), Request{Source: src})
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if s.Tier != TierVerified || s.URL != srv.URL+"/acme/ext/releases/download/v1.0.0/ext.tar.gz" {
			t.Errorf("%s: tier %q from %s", src, s.Tier, s.URL)
		}
		s.Discard()
	}
}
