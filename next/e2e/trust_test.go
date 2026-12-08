package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

const revocationReason = "test revocation"

func trustPackageParent(t *testing.T, ids ...string) string {
	t.Helper()
	parent := t.TempDir()
	for _, id := range ids {
		themePackageFolder(t, parent, id)
	}
	return parent
}

func trustCoreConfig(t *testing.T, registries ...any) map[string]any {
	t.Helper()
	dir := t.TempDir()
	cfg := map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
		"packages":        map[string]any{"dir": filepath.Join(dir, "packages")},
	}
	if len(registries) > 0 {
		cfg["packages"].(map[string]any)["registries"] = registries
	}
	return cfg
}

func trustCLIEnv(base string) []string {
	return []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
}

func runTool(t *testing.T, bin string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = ".."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v: %s", filepath.Base(bin), args, err, out)
	}
	return string(out)
}

func lineWith(out, needle string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return ""
}

func editIndexFields(t *testing.T, index string, edit func(fields map[string]json.RawMessage)) {
	t.Helper()
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	edit(fields)
	body, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(index, append(body, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func changeOneByte(t *testing.T, path, from, to string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(from) != len(to) || bytes.Count(raw, []byte(from)) == 0 {
		t.Fatalf("%s has no %q to change to %q", path, from, to)
	}
	if err := os.WriteFile(path, bytes.Replace(raw, []byte(from), []byte(to), 1), 0o644); err != nil {
		t.Fatal(err)
	}
}

func registriesOf(t *testing.T, base string) []mgmt.Registry {
	t.Helper()
	var regs mgmt.RegistriesReply
	if code := manage(t, base, "GET", "/registries", nil, &regs); code != http.StatusOK {
		t.Fatalf("GET /registries: %d", code)
	}
	return regs.Registries
}

func installedPackages(t *testing.T, base string) []mgmt.Package {
	t.Helper()
	var pkgs mgmt.PackagesReply
	if code := manage(t, base, "GET", "/packages", nil, &pkgs); code != http.StatusOK {
		t.Fatalf("GET /packages: %d", code)
	}
	return pkgs.Packages
}

func TestSignedRegistryShowsVerifiedAndRevokesAnInstalledPackage(t *testing.T) {
	t.Parallel()
	pack := buildPackTool(t)
	work := t.TempDir()
	keyBase := filepath.Join(work, "test")
	keyOut := runTool(t, pack, "-keygen", keyBase)
	keyID, _, _ := strings.Cut(strings.TrimSpace(keyOut), "\n")
	if !regexp.MustCompile("^[0-9A-F]{16}$").MatchString(keyID) {
		t.Fatalf("pluxy-pack -keygen printed %q, want a 16-digit key ID first", keyOut)
	}

	registry := t.TempDir()
	runPack(t, pack, registry, "-dir", trustPackageParent(t, "acme/themes"), "-sign-key", keyBase+".key")
	index := filepath.Join(registry, "bundled", "index.json")
	if _, err := os.Stat(index + ".sig"); err != nil {
		t.Fatalf("pluxy-pack -sign-key wrote no signature: %v", err)
	}
	base, _, _ := runCoreArgs(t, trustCoreConfig(t, map[string]any{"name": "test", "url": index}))
	env := trustCLIEnv(base)

	r := runCLI(t, env, "ext", "available")
	if row := lineWith(r.stdout, "acme/themes"); r.code != 0 || !strings.Contains(row, "Unverified") || strings.Contains(row, "Verified by") {
		t.Fatalf("ext available before the key is trusted: %s", r)
	}
	if regs := registriesOf(t, base); len(regs) != 1 || len(regs[0].Packages) != 1 || regs[0].Packages[0].Tier != "unverified" || regs[0].Packages[0].Signer != "" {
		t.Fatalf("registries before the key is trusted: %+v", regs)
	}

	if r := runCLI(t, env, "ext", "install", "acme/themes"); r.code != 6 || !strings.Contains(r.stderr, "is unverified") {
		t.Fatalf("ext install from a registry no trusted key signed: %s", r)
	}
	if r := runCLI(t, env, "ext", "keys"); r.code != 0 || strings.Contains(r.stdout, keyID) {
		t.Fatalf("ext keys before adding: %s", r)
	}
	if r := runCLI(t, env, "ext", "keys", "add", "test", keyBase+".pub"); r.code != 0 || !strings.Contains(r.stdout, keyID) {
		t.Fatalf("ext keys add: %s", r)
	}
	if r := runCLI(t, env, "ext", "keys"); r.code != 0 || !strings.Contains(lineWith(r.stdout, "test"), keyID) {
		t.Fatalf("ext keys after adding: %s", r)
	}

	r = runCLI(t, env, "ext", "available")
	if row := lineWith(r.stdout, "acme/themes"); r.code != 0 || !strings.Contains(row, "Verified by test") {
		t.Fatalf("ext available after the key is trusted: %s", r)
	}
	r = runCLI(t, env, "ext", "install", "acme/themes")
	if want := "acme/themes 1.0.0 installed from registry test: active, Verified by test\n"; r.code != 0 || !strings.HasSuffix(r.stdout, want) {
		t.Fatalf("ext install with no --unverified: %s", r)
	}
	pkgs := installedPackages(t, base)
	if len(pkgs) != 1 || pkgs[0].Tier != "verified" || pkgs[0].Signer != "test" || !pkgs[0].Enabled || pkgs[0].Revoked != "" {
		t.Fatalf("installed package: %+v", pkgs)
	}

	editIndexFields(t, index, func(fields map[string]json.RawMessage) {
		fields["revoked"] = json.RawMessage(`[{"id": "acme/themes", "versions": ["*"], "reason": "` + revocationReason + `"}]`)
	})
	runTool(t, pack, "-sign", index, "-sign-key", keyBase+".key")

	r = runCLI(t, env, "ext", "available")
	if row := lineWith(r.stdout, "acme/themes"); r.code != 0 || !strings.Contains(row, "1.0.0 (revoked: "+revocationReason+")") {
		t.Fatalf("ext available after the revocation: %s", r)
	}
	r = runCLI(t, env, "ext", "list")
	if row := lineWith(r.stdout, "acme/themes"); r.code != 0 || !strings.Contains(row, "Revoked") || !strings.Contains(row, revocationReason) || !regexp.MustCompile(`\sno\s`).MatchString(row) {
		t.Fatalf("ext list after the revocation: %s", r)
	}
	pkgs = installedPackages(t, base)
	if len(pkgs) != 1 || pkgs[0].Enabled || !strings.Contains(pkgs[0].Revoked, revocationReason) {
		t.Fatalf("installed package after the revocation: %+v", pkgs)
	}
	if r := runCLI(t, env, "ext", "enable", "acme/themes"); r.code != 6 || !strings.Contains(r.stderr, revocationReason) {
		t.Fatalf("ext enable of a revoked package: %s", r)
	}
	if pkgs = installedPackages(t, base); len(pkgs) != 1 || pkgs[0].Enabled {
		t.Fatalf("revoked package after the refused enable: %+v", pkgs)
	}

	changeOneByte(t, index, "One theme.", "One theme!")
	r = runCLI(t, env, "ext", "available")
	if row := lineWith(r.stdout, "error:"); r.code != 0 || !strings.Contains(row, "test") || !strings.Contains(row, "does not match its signature") {
		t.Fatalf("ext available with a tampered index: %s", r)
	}
	if regs := registriesOf(t, base); len(regs) != 1 || !strings.Contains(regs[0].Error, "does not match its signature") || len(regs[0].Packages) != 0 {
		t.Fatalf("registries with a tampered index: %+v", regs)
	}
	if r := runCLIAgreeing(t, env, "ext", "install", "acme/themes"); r.code == 0 || !strings.Contains(r.stderr, "signature") {
		t.Fatalf("ext install from a tampered index: %s", r)
	}
}

func buildPluxyWithBundledDigest(t *testing.T, digest string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), testenv.Exe("pluxy"))
	cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath",
		"-ldflags", "-X github.com/stdotwork/pluxy/next/internal/buildinfo.BundledIndex="+digest,
		"-o", bin, "./cmd/pluxy")
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building pluxy: %v: %s", err, out)
	}
	return bin
}

func TestBundledRegistryComesWithPluxyAndInstallsWithoutConsent(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-dir", trustPackageParent(t, "acme/one", "acme/two"))
	index := filepath.Join(out, "bundled", "index.json")
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	bin := buildPluxyWithBundledDigest(t, hex.EncodeToString(sum[:]))

	start := func(t *testing.T, bundled string) (string, []string) {
		path := filepath.Join(t.TempDir(), "config.json")
		b, _ := json.Marshal(trustCoreConfig(t))
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		base, _ := runCoreBin(t, bin, path, "-bundled", bundled)
		return base, trustCLIEnv(base)
	}

	t.Run("unchanged index", func(t *testing.T) {
		base, env := start(t, index)
		regs := registriesOf(t, base)
		if len(regs) != 1 || regs[0].Name != "bundled" || !regs[0].Bundled || len(regs[0].Packages) != 2 {
			t.Fatalf("registries: %+v", regs)
		}
		for _, p := range regs[0].Packages {
			if p.Tier != "bundled" {
				t.Errorf("registry entry %s: tier %q, want bundled", p.ID, p.Tier)
			}
		}
		r := runCLI(t, env, "ext", "available")
		for _, id := range []string{"acme/one", "acme/two"} {
			if row := lineWith(r.stdout, id); r.code != 0 || !strings.Contains(row, "Comes with pluxy") {
				t.Fatalf("ext available %s: %s", id, r)
			}
		}
		r = runCLI(t, env, "ext", "install", "acme/one")
		if want := "acme/one 1.0.0 installed from registry bundled: active, Comes with pluxy\n"; r.code != 0 || !strings.HasSuffix(r.stdout, want) {
			t.Fatalf("ext install with no --unverified: %s", r)
		}
		if pkgs := installedPackages(t, base); len(pkgs) != 1 || pkgs[0].ID != "acme/one" || pkgs[0].Tier != "bundled" || !pkgs[0].Enabled {
			t.Fatalf("installed packages: %+v", pkgs)
		}
	})

	t.Run("changed index", func(t *testing.T) {
		copied := filepath.Join(t.TempDir(), "bundled")
		if err := os.CopyFS(copied, os.DirFS(filepath.Dir(index))); err != nil {
			t.Fatal(err)
		}
		changed := filepath.Join(copied, "index.json")
		changeOneByte(t, changed, "One theme.", "One theme!")
		base, env := start(t, changed)
		regs := registriesOf(t, base)
		if len(regs) != 1 || len(regs[0].Packages) != 2 {
			t.Fatalf("registries: %+v", regs)
		}
		for _, p := range regs[0].Packages {
			if p.Tier != "unverified" {
				t.Errorf("registry entry %s: tier %q, want unverified", p.ID, p.Tier)
			}
		}
		if r := runCLI(t, env, "ext", "available"); r.code != 0 || strings.Contains(r.stdout, "Comes with pluxy") {
			t.Fatalf("ext available with a changed index: %s", r)
		}
		if r := runCLI(t, env, "ext", "install", "acme/one"); r.code != 6 || !strings.Contains(r.stderr, "is unverified") {
			t.Fatalf("ext install from a changed bundled index: %s", r)
		}
		if pkgs := installedPackages(t, base); len(pkgs) != 0 {
			t.Fatalf("installed packages after the refusal: %+v", pkgs)
		}
	})
}
