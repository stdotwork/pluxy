package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func keygenAt(t *testing.T, base string) (id, line string) {
	t.Helper()
	var stdout bytes.Buffer
	if err := run([]string{"-keygen", base}, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("keygen printed %q, want the key ID and the public key line", stdout.String())
	}
	return lines[0], lines[1]
}

func testKey(t *testing.T, base string) packages.PublicKey {
	t.Helper()
	pub, err := os.ReadFile(base + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	k, err := packages.ParsePublicKey("test", string(pub))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func readRegistry(index string, k packages.PublicKey) (*packages.Index, error) {
	return packages.ReadIndex(context.Background(), nil, packages.Registry{Name: "t", URL: index}, packages.Verifier{Keys: []packages.PublicKey{k}})
}

func themeDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("acme-themes/pluxy-extension.json", `{"manifest_version": 2, "id": "acme/themes", "version": "1.0.0",
		"title": "Acme themes", "summary": "A dark theme.", "requires": {"core": "1.2.3"},
		"permissions": ["notify", "accounts.read"], "contributes": {"themes": ["themes/*.json"]}}`)
	write("acme-themes/themes/dusk.json", `{"name": "Dusk"}`)
	return dir
}

func TestKeygenWritesAKeyPairAndRefusesToOverwrite(t *testing.T) {
	base := filepath.Join(t.TempDir(), "mine")
	id, line := keygenAt(t, base)
	secret, err := os.ReadFile(base + ".key")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := packages.SecretKeyID(secret); err != nil || got != id {
		t.Fatalf("the secret key's ID = %q, %v; keygen printed %q", got, err, id)
	}
	k := testKey(t, base)
	if k.ID() != id || packages.FormatPublicKey(k) != line {
		t.Errorf("public key %s / %s; keygen printed %s / %s", k.ID(), packages.FormatPublicKey(k), id, line)
	}
	if private, err := testenv.PrivateFile(base + ".key"); err != nil || !private {
		t.Errorf(".key is private: %v, %v", private, err)
	}
	publicInfo, err := os.Stat(base + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	if perm := publicInfo.Mode().Perm(); runtime.GOOS != "windows" && (perm&0o200 == 0 || perm&0o133 != 0) {
		t.Errorf(".pub mode %v, want 0644 less the umask", perm)
	}

	err = run([]string{"-keygen", base}, &bytes.Buffer{}, &bytes.Buffer{})
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("keygen over an existing pair: %v", err)
	}
	if again, _ := os.ReadFile(base + ".key"); !bytes.Equal(again, secret) {
		t.Error("keygen overwrote the secret key")
	}

	if err := os.Remove(base + ".key"); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-keygen", base}, &bytes.Buffer{}, &bytes.Buffer{}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("keygen beside an existing .pub: %v", err)
	}
	if _, err := os.Stat(base + ".key"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("keygen left a .key behind after refusing: %v", err)
	}
}

func TestKeygenTakesNoOtherFlag(t *testing.T) {
	base := filepath.Join(t.TempDir(), "mine")
	err := run([]string{"-keygen", base, "-out", t.TempDir()}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "-keygen cannot be used with -out") {
		t.Fatalf("keygen with -out: %v", err)
	}
	if _, err := os.Stat(base + ".key"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused keygen wrote a key: %v", err)
	}
}

func TestPackWithSignKeySignsTheIndex(t *testing.T) {
	base := filepath.Join(t.TempDir(), "mine")
	id, _ := keygenAt(t, base)
	k := testKey(t, base)
	ix, out, err := packed(t, t.TempDir(), "-dir", themeDir(t), "-sign-key", base+".key")
	if err != nil {
		t.Fatal(err)
	}
	if ix.RegistryVersion != 1 || ix.KeyID != id {
		t.Errorf("index version %d, key_id %q; want 1 and %q", ix.RegistryVersion, ix.KeyID, id)
	}
	p := ix.Packages["acme/themes"]
	if p.Tier != "verified" || !slices.Equal(p.Permissions, []string{"notify", "accounts.read"}) || p.Releases[0].Requires == nil || p.Releases[0].Requires.Core != "1.2.3" {
		t.Fatalf("index entry: %+v", p)
	}
	indexPath := filepath.Join(out, "bundled", "index.json")
	registry, err := readRegistry(indexPath, k)
	if err != nil {
		t.Fatal(err)
	}
	if registry.Trust().Signer != "test" || registry.Trust().KeyID != id {
		t.Errorf("trust: %+v", registry.Trust())
	}
	if tier, signer := registry.TierOf("acme/themes"); tier != "verified" || signer != "test" {
		t.Errorf("TierOf = %q, %q", tier, signer)
	}

	body, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPath, bytes.Replace(body, []byte("A dark theme."), []byte("A dark theme!"), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readRegistry(indexPath, k); !errors.Is(err, packages.ErrBadSignature) {
		t.Fatalf("an index changed after signing: %v", err)
	}
}

func TestPackWithoutSignKeyIsUnverifiedAndDropsAStaleSignature(t *testing.T) {
	base := filepath.Join(t.TempDir(), "mine")
	keygenAt(t, base)
	k := testKey(t, base)
	dir, out := themeDir(t), t.TempDir()
	t.Chdir(t.TempDir())
	args := func(extra ...string) []string { return append([]string{"-out", out, "-dir", dir}, extra...) }
	if err := run(args("-sign-key", base+".key"), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	sig := filepath.Join(out, "bundled", "index.json.sig")
	if _, err := os.Stat(sig); err != nil {
		t.Fatal(err)
	}
	if err := run(args(), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sig); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the signature of the earlier index is still beside the new one: %v", err)
	}
	registry, err := readRegistry(filepath.Join(out, "bundled", "index.json"), k)
	if err != nil {
		t.Fatal(err)
	}
	if tier, signer := registry.TierOf("acme/themes"); tier != "unverified" || signer != "" || registry.Verified() {
		t.Errorf("TierOf = %q, %q", tier, signer)
	}
}

func TestSignResignsAnEditedIndex(t *testing.T) {
	base := filepath.Join(t.TempDir(), "mine")
	id, _ := keygenAt(t, base)
	k := testKey(t, base)
	_, out, err := packed(t, t.TempDir(), "-dir", themeDir(t), "-sign-key", base+".key")
	if err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(out, "bundled", "index.json")
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	fields["revoked"] = json.RawMessage(`[{"id":"acme/themes","versions":["1.0.0"],"reason":"stolen build"}]`)
	fields["key_id"] = json.RawMessage(`"0000000000000000"`)
	edited, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPath, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readRegistry(indexPath, k); err == nil {
		t.Fatal("the edited index still verifies against its old signature")
	}

	var stdout bytes.Buffer
	if err := run([]string{"-sign", indexPath, "-sign-key", base + ".key"}, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	registry, err := readRegistry(indexPath, k)
	if err != nil {
		t.Fatal(err)
	}
	if registry.KeyID != id || registry.Trust().Signer != "test" {
		t.Errorf("key_id %q, trust %+v; want %q signed by test", registry.KeyID, registry.Trust(), id)
	}
	if reason, ok := registry.Revocation("acme/themes", "1.0.0"); !ok || reason != "stolen build" {
		t.Errorf("revocation = %q, %v", reason, ok)
	}
	body, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(body, []byte("{\n  \"")) || !bytes.HasSuffix(body, []byte("}\n")) {
		t.Errorf("the re-signed index is not two-space indented with a final newline: %.40q", body)
	}
	entries, err := os.ReadDir(filepath.Dir(indexPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("-sign left %s behind", e.Name())
		}
	}

	if err := os.WriteFile(indexPath, bytes.Replace(body, []byte("stolen build"), []byte("a fine build"), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readRegistry(indexPath, k); !errors.Is(err, packages.ErrBadSignature) {
		t.Fatalf("an index changed after -sign: %v", err)
	}
}

func TestSignFileSignsTheExactBytesAndChangesNothingElse(t *testing.T) {
	base := filepath.Join(t.TempDir(), "mine")
	id, line := keygenAt(t, base)
	sums := filepath.Join(t.TempDir(), "SHA256SUMS")
	body := []byte("0123  pluxy-1.0.0-linux-amd64.tar.gz\n")
	if err := os.WriteFile(sums, body, 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if err := run([]string{"-sign-file", sums, "-sign-key", base + ".key"}, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(sums); !bytes.Equal(got, body) {
		t.Fatalf("-sign-file changed the file: %q", got)
	}
	sig, err := os.ReadFile(sums + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(sig), "\n"), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "untrusted comment:") || !strings.HasPrefix(lines[2], "trusted comment: ") || !strings.HasSuffix(lines[2], "\tfile:SHA256SUMS") {
		t.Fatalf("the signature file is not minisign's four lines naming the file: %q", sig)
	}
	pub, err := base64.StdEncoding.DecodeString(line)
	if err != nil || len(pub) != 2+8+ed25519.PublicKeySize || string(pub[:2]) != "Ed" {
		t.Fatalf("public key line %q: %v", line, err)
	}
	raw, err := base64.StdEncoding.DecodeString(lines[1])
	if err != nil || len(raw) != 2+8+ed25519.SignatureSize || string(raw[:2]) != "Ed" {
		t.Fatalf("signature line %q: %v", lines[1], err)
	}
	key := ed25519.PublicKey(pub[10:])
	if !ed25519.Verify(key, body, raw[10:]) {
		t.Error("the signature does not verify against the file's bytes with the public key")
	}
	if ed25519.Verify(key, append(body, '\n'), raw[10:]) {
		t.Error("the signature verifies against other bytes")
	}
	if !bytes.Equal(pub[2:10], raw[2:10]) {
		t.Errorf("the key number in the signature is not the key's (%s)", id)
	}
	if !strings.Contains(stdout.String(), "signed "+sums+" with key "+id) {
		t.Errorf("stdout: %q", stdout.String())
	}
}

func TestSignFileTakesNoOtherFlagAndNeedsAKey(t *testing.T) {
	base := filepath.Join(t.TempDir(), "mine")
	keygenAt(t, base)
	file := filepath.Join(t.TempDir(), "SHA256SUMS")
	if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-sign-file", file},
		{"-sign-file", file, "-sign-key", base + ".key", "-out", t.TempDir()},
		{"-sign-file", file + ".missing", "-sign-key", base + ".key"},
	} {
		if err := run(args, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Errorf("%q signed", args)
		}
	}
	if _, err := os.Stat(file + ".sig"); err == nil {
		t.Error("a refused -sign-file left a signature")
	}
}

func TestSignRefusesWhatItCannotSign(t *testing.T) {
	base := filepath.Join(t.TempDir(), "mine")
	keygenAt(t, base)
	indexPath := filepath.Join(t.TempDir(), "index.json")
	old := []byte(`{"registry_version": 0, "packages": {}}`)
	if err := os.WriteFile(indexPath, old, 0o644); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"version 0":     {[]string{"-sign", indexPath, "-sign-key", base + ".key"}, "registry_version is not 1"},
		"no key":        {[]string{"-sign", indexPath}, "-sign needs -sign-key"},
		"with -out":     {[]string{"-sign", indexPath, "-sign-key", base + ".key", "-out", t.TempDir()}, "-sign cannot be used with -out"},
		"with -dir":     {[]string{"-sign", indexPath, "-sign-key", base + ".key", "-dir", t.TempDir()}, "-sign cannot be used with -dir"},
		"with app-tool": {[]string{"-sign", indexPath, "-sign-key", base + ".key", "-app-tools", t.TempDir()}, "-sign cannot be used with -app-tools"},
		"missing key":   {[]string{"-sign", indexPath, "-sign-key", base + ".nope"}, "-sign-key"},
		"public key":    {[]string{"-sign", indexPath, "-sign-key", base + ".pub"}, "not a pluxy-pack secret key"},
	} {
		err := run(c.args, &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", name, err, c.want)
		}
	}
	if now, _ := os.ReadFile(indexPath); !bytes.Equal(now, old) {
		t.Errorf("a refused -sign changed the index: %s", now)
	}
	if _, err := os.Stat(indexPath + ".sig"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused -sign wrote a signature: %v", err)
	}
}

func TestSignKeyCannotSignTheAppToolsIndex(t *testing.T) {
	base := filepath.Join(t.TempDir(), "mine")
	keygenAt(t, base)
	err := run([]string{"-out", t.TempDir(), "-app-tools", t.TempDir(), "-sign-key", base + ".key"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "-sign-key cannot be used with -app-tools") {
		t.Fatalf("-sign-key with -app-tools: %v", err)
	}
}

func TestPackListsManifestAndUIPermissionsOnce(t *testing.T) {
	dir := t.TempDir()
	pkg := filepath.Join(dir, "acme-panel")
	if err := os.MkdirAll(filepath.Join(pkg, "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "ui", "index.html"), []byte("<p>hi</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"manifest_version": 2, "id": "acme/panel", "version": "1.0.0", "title": "Panel", "summary": "A panel.",
		"protocol": [0], "programs": {"linux/amd64": "panel"}, "permissions": ["usage.read", "accounts.read"],
		"ui": {"version": 0, "dir": "ui", "permissions": ["config.read", "config.write"],
			"pages": [{"id": "main", "title": "Main", "short": "Main", "path": "index.html"}]}}`
	if err := os.WriteFile(filepath.Join(pkg, manifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	extensions, err := readExtensions(dir, true)
	if err != nil || len(extensions) != 1 {
		t.Fatalf("readExtensions: %v, %v", extensions, err)
	}
	entry := extensions[0].registryPackage(registryRelease{Version: "1.0.0"}, false)
	if want := []string{"usage.read", "accounts.read", "config.read", "config.write"}; !slices.Equal(entry.Permissions, want) {
		t.Errorf("permissions = %v, want %v", entry.Permissions, want)
	}
	if entry.Tier != "unverified" {
		t.Errorf("tier = %q", entry.Tier)
	}
}
