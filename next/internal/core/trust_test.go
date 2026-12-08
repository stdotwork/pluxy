package core

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

const trustPeer = "127.0.0.1:1"

var testSignedAt = time.Unix(1700000000, 0)

type trustHarness struct {
	c       *Core
	h       http.Handler
	cfgPath string
	pkgDir  string
}

type trustRegistry struct {
	Name, URL string
}

func startTrustCore(t *testing.T, opts Options, registries ...trustRegistry) trustHarness {
	t.Helper()
	setTestHome(t)
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "packages")
	pk := map[string]any{"dir": pkgDir}
	if len(registries) > 0 {
		var regs []map[string]string
		for _, r := range registries {
			regs = append(regs, map[string]string{"name": r.Name, "url": r.URL})
		}
		pk["registries"] = regs
	}
	cfg, err := json.Marshal(map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key", "packages": pk})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	writeTestFile(t, path, string(cfg))
	opts.ConfigPath, opts.SafeMode = path, true
	c, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return trustHarness{c: c, h: c.Management(), cfgPath: path, pkgDir: pkgDir}
}

func (h trustHarness) call(t *testing.T, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var b []byte
	switch v := body.(type) {
	case nil:
	case []byte:
		b = v
	default:
		b = installBody(t, v)
	}
	return manageFrom(h.h, trustPeer, method, target, b)
}

func decodeReply(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("reply %q: %v", rec.Body, err)
	}
}

func (h trustHarness) packages(t *testing.T) []management.Package {
	t.Helper()
	rec := h.call(t, http.MethodGet, "/packages", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /packages: %d %s", rec.Code, rec.Body)
	}
	var reply management.PackagesReply
	decodeReply(t, rec, &reply)
	return reply.Packages
}

func (h trustHarness) registries(t *testing.T) []management.Registry {
	t.Helper()
	rec := h.call(t, http.MethodGet, "/registries", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /registries: %d %s", rec.Code, rec.Body)
	}
	var reply management.RegistriesReply
	decodeReply(t, rec, &reply)
	for _, r := range reply.Registries {
		if r.Error != "" {
			t.Fatalf("registry %s: %s", r.Name, r.Error)
		}
	}
	return reply.Registries
}

func (h trustHarness) configKeys(t *testing.T) []map[string]string {
	t.Helper()
	b, err := os.ReadFile(h.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Packages struct {
			TrustedKeys []map[string]string `json:"trusted_keys"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatalf("config %s: %v", b, err)
	}
	return cfg.Packages.TrustedKeys
}

func sha256Of(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func themeEntry(archive []byte) map[string]any {
	return map[string]any{"title": "Acme themes", "summary": "One theme.", "kinds": []string{"theme"}, "suggest": []string{"setup"},
		"releases": []any{map[string]any{"version": "1.0.0", "artifacts": map[string]any{"any": map[string]any{
			"url": "themes.tar.gz", "sha256": sha256Of(archive), "size": len(archive)}}}}}
}

type trustIndex struct {
	t        *testing.T
	dir      string
	path     string
	keyID    string
	secret   string
	signedAt time.Time
	entry    map[string]any
	revoked  []map[string]any
}

func newTrustIndex(t *testing.T, withTheme bool, kp *packages.KeyPair) *trustIndex {
	t.Helper()
	ix := &trustIndex{t: t, dir: t.TempDir()}
	ix.path = filepath.Join(ix.dir, "index.json")
	if kp != nil {
		ix.keyID, ix.secret = kp.ID, kp.Secret
	}
	if withTheme {
		archive := themeArchive(t)
		writeTestFile(t, filepath.Join(ix.dir, "themes.tar.gz"), string(archive))
		ix.entry = themeEntry(archive)
	}
	ix.write()
	return ix
}

func (ix *trustIndex) write() []byte {
	ix.t.Helper()
	m := map[string]any{"registry_version": 1, "packages": map[string]any{}}
	if ix.entry != nil {
		m["packages"] = map[string]any{"acme/themes": ix.entry}
	}
	if len(ix.revoked) > 0 {
		m["revoked"] = ix.revoked
	}
	if ix.keyID != "" {
		m["key_id"] = ix.keyID
	}
	body, err := json.Marshal(m)
	if err != nil {
		ix.t.Fatal(err)
	}
	writeTestFile(ix.t, ix.path, string(body))
	if ix.secret != "" {
		at := ix.signedAt
		if at.IsZero() {
			at = testSignedAt
		}
		sig, err := packages.Sign([]byte(ix.secret), body, "index.json", at)
		if err != nil {
			ix.t.Fatal(err)
		}
		writeTestFile(ix.t, ix.path+packages.SignatureSuffix, string(sig))
	}
	return body
}

func (ix *trustIndex) revoke(reason string) {
	ix.revoked = append(ix.revoked, map[string]any{"id": "acme/themes", "versions": []string{"1.0.0"}, "reason": reason})
	ix.write()
}

func newKeyPair(t *testing.T) packages.KeyPair {
	t.Helper()
	kp, err := packages.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return kp
}

func TestTrustedKeysAddListAndRemove(t *testing.T) {
	h := startTrustCore(t, Options{})
	kp := newKeyPair(t)
	keyLine := strings.Split(strings.TrimSpace(kp.Public), "\n")[1]

	rec := h.call(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": kp.Public})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /trusted-keys: %d %s", rec.Code, rec.Body)
	}
	var added management.TrustedKeyReply
	decodeReply(t, rec, &added)
	if k := added.Key; k.Name != "acme" || k.KeyID != kp.ID || k.Key != keyLine || k.Official {
		t.Errorf("added key = %+v, want acme with ID %s and key %s", k, kp.ID, keyLine)
	}
	if got := h.configKeys(t); len(got) != 1 || got[0]["name"] != "acme" || got[0]["key"] != keyLine {
		t.Errorf("config packages.trusted_keys = %v, want acme with %s", got, keyLine)
	}
	var listed management.TrustedKeysReply
	decodeReply(t, h.call(t, http.MethodGet, "/trusted-keys", nil), &listed)
	if len(listed.Keys) != 1 || listed.Keys[0].Name != "acme" || listed.Keys[0].KeyID != kp.ID {
		t.Errorf("GET /trusted-keys = %+v", listed.Keys)
	}

	other := newKeyPair(t)
	for name, c := range map[string]struct {
		body map[string]string
		code int
	}{
		"same name, another key": {map[string]string{"name": "acme", "key": other.Public}, http.StatusConflict},
		"same key, another name": {map[string]string{"name": "second", "key": kp.Public}, http.StatusConflict},
		"not a key":              {map[string]string{"name": "third", "key": "not a key"}, http.StatusBadRequest},
		"no key":                 {map[string]string{"name": "third"}, http.StatusBadRequest},
		"bad name":               {map[string]string{"name": "Bad Name", "key": other.Public}, http.StatusBadRequest},
		"pluxy's own name":       {map[string]string{"name": "pluxy", "key": other.Public}, http.StatusBadRequest},
	} {
		if rec := h.call(t, http.MethodPost, "/trusted-keys", c.body); rec.Code != c.code {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, c.code)
		}
	}
	if got := h.configKeys(t); len(got) != 1 {
		t.Errorf("refused additions changed the config: %v", got)
	}

	if rec := h.call(t, http.MethodDelete, "/trusted-keys/nobody", nil); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE of an unknown key: %d %s, want 404", rec.Code, rec.Body)
	}
	if rec := h.call(t, http.MethodDelete, "/trusted-keys/acme", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /trusted-keys/acme: %d %s, want 204", rec.Code, rec.Body)
	}
	if got := h.configKeys(t); len(got) != 0 {
		t.Errorf("config still holds %v after the delete", got)
	}
	decodeReply(t, h.call(t, http.MethodGet, "/trusted-keys", nil), &listed)
	if len(listed.Keys) != 0 {
		t.Errorf("GET /trusted-keys after the delete = %+v", listed.Keys)
	}
	if rec := h.call(t, http.MethodDelete, "/trusted-keys/acme", nil); rec.Code != http.StatusNotFound {
		t.Errorf("second DELETE: %d %s, want 404", rec.Code, rec.Body)
	}
}

func TestTrustingAKeyVerifiesItsRegistryUntilTheKeyIsRemoved(t *testing.T) {
	kp := newKeyPair(t)
	ix := newTrustIndex(t, true, &kp)
	ix.entry["tier"] = "verified"
	ix.write()
	h := startTrustCore(t, Options{}, trustRegistry{"signed", ix.path})

	reg := h.registries(t)[0]
	if reg.Signer != "" || reg.KeyID != kp.ID || reg.Packages[0].Tier != "unverified" {
		t.Fatalf("before trusting: signer %q key %q tier %q, want no signer, key %s, unverified", reg.Signer, reg.KeyID, reg.Packages[0].Tier, kp.ID)
	}
	if rec := h.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes"}); rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "unverified" {
		t.Fatalf("install before trusting the key: %d %s, want the 409 gate", rec.Code, rec.Body)
	}

	if rec := h.call(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": kp.Public}); rec.Code != http.StatusOK {
		t.Fatalf("POST /trusted-keys: %d %s", rec.Code, rec.Body)
	}
	reg = h.registries(t)[0]
	if reg.Signer != "acme" || reg.Packages[0].Tier != "verified" || reg.Packages[0].Signer != "acme" {
		t.Fatalf("after trusting: signer %q tier %q, want acme and verified", reg.Signer, reg.Packages[0].Tier)
	}
	rec := h.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes"})
	if rec.Code != http.StatusOK {
		t.Fatalf("install from a trusted key's registry: %d %s", rec.Code, rec.Body)
	}
	var reply management.PackageReply
	decodeReply(t, rec, &reply)
	if reply.Package.Tier != "verified" || reply.Package.Signer != "acme" {
		t.Errorf("installed package tier %q signer %q, want verified by acme", reply.Package.Tier, reply.Package.Signer)
	}

	if rec := h.call(t, http.MethodDelete, "/trusted-keys/acme", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE: %d %s", rec.Code, rec.Body)
	}
	if reg := h.registries(t)[0]; reg.Signer != "" || reg.Packages[0].Tier != "unverified" {
		t.Errorf("after removing the key: signer %q tier %q, want unverified", reg.Signer, reg.Packages[0].Tier)
	}
}

func TestFolderInstallNeedsConsentThroughTheAPI(t *testing.T) {
	h := startTrustCore(t, Options{})
	folder := themeFolder(t)
	source := map[string]any{"source": map[string]any{"kind": "folder", "path": folder}}

	rec := h.call(t, http.MethodPost, "/packages", source)
	if rec.Code != http.StatusConflict {
		t.Fatalf("a folder with no consent: %d %s, want 409", rec.Code, rec.Body)
	}
	var gate management.GateReply
	decodeReply(t, rec, &gate)
	if gate.Error["code"] != "unverified" || gate.Gate.Tier != "unverified" ||
		!strings.Contains(gate.Gate.Notice, "pluxy's local key") || !strings.Contains(gate.Gate.Notice, "every account's sign-in") {
		t.Errorf("gate reply = %+v", gate)
	}
	if g := gate.Gate; g.ID != "acme/themes" || g.Version != "1.0.0" || g.Title != "Acme themes" || g.Summary != "One theme." ||
		!slices.Equal(g.Kinds, []string{"theme"}) || g.Permissions == nil || len(g.Permissions) != 0 || g.Source.Path != folder {
		t.Errorf("gate = %+v, want what the folder's manifest says", g)
	}
	if got := h.packages(t); len(got) != 0 {
		t.Fatalf("a refused install left %+v", got)
	}
	if _, err := os.Stat(filepath.Join(h.pkgDir, "acme")); !os.IsNotExist(err) {
		t.Errorf("a refused install left files: %v", err)
	}

	rec = h.call(t, http.MethodPost, "/packages", map[string]any{"source": source["source"], "allow_unverified": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("a folder with consent: %d %s", rec.Code, rec.Body)
	}
	var reply management.PackageReply
	decodeReply(t, rec, &reply)
	if reply.Package.ID != "acme/themes" || reply.Package.Tier != "unverified" || reply.Package.Signer != "" {
		t.Errorf("installed = %+v, want unverified", reply.Package)
	}
	if got := h.packages(t); len(got) != 1 || got[0].Tier != "unverified" {
		t.Errorf("GET /packages = %+v", got)
	}
}

func TestFolderInstallWithOtherFilesThanTheGateShowedIsRefused(t *testing.T) {
	h := startTrustCore(t, Options{})
	folder := themeFolder(t)
	source := map[string]any{"kind": "folder", "path": folder}

	rec := h.call(t, http.MethodPost, "/packages", map[string]any{"source": source})
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "unverified" {
		t.Fatalf("gate: %d %s", rec.Code, rec.Body)
	}
	var gate management.GateReply
	decodeReply(t, rec, &gate)
	if len(gate.Gate.SHA256) != 64 || gate.Gate.SHA256 == sha256Of([]byte(sourceTheme)) {
		t.Fatalf("gate sha256 = %q, want the digest of the folder's contents, not of its manifest %s", gate.Gate.SHA256, sha256Of([]byte(sourceTheme)))
	}

	writeTestFile(t, filepath.Join(folder, "themes", "dusk.json"), `{"name": "Dusk", "changed": true}`)

	rec = h.call(t, http.MethodPost, "/packages", map[string]any{"source": source, "allow_unverified": true, "expect_sha256": gate.Gate.SHA256})
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" {
		t.Fatalf("a changed file with the gate's digest: %d %s, want 409 conflict", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); strings.Contains(body, gate.Gate.SHA256) || !strings.Contains(body, "Nothing was installed") {
		t.Errorf("conflict body = %s, want plain words and no digest", body)
	}
	if got := h.packages(t); len(got) != 0 {
		t.Fatalf("a refused install left %+v", got)
	}
	if left, err := os.ReadDir(filepath.Join(h.pkgDir, ".staging")); err == nil && len(left) != 0 {
		t.Errorf("a refused install staged %v", left)
	}

	writeTestFile(t, filepath.Join(folder, "themes", "dusk.json"), `{"name": "Dusk"}`)
	rec = h.call(t, http.MethodPost, "/packages", map[string]any{"source": source, "allow_unverified": true, "expect_sha256": gate.Gate.SHA256})
	if rec.Code != http.StatusOK {
		t.Fatalf("the files the gate showed: %d %s", rec.Code, rec.Body)
	}
	var reply management.PackageReply
	decodeReply(t, rec, &reply)
	if reply.Package.SHA256 != gate.Gate.SHA256 {
		t.Errorf("installed sha256 = %q, gate showed %q", reply.Package.SHA256, gate.Gate.SHA256)
	}
}

func TestUploadNeedsConsentAndShowsWhatItHolds(t *testing.T) {
	h := startTrustCore(t, Options{})
	archive := themeArchive(t)

	rec := h.call(t, http.MethodPost, "/packages/upload", archive)
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "unverified" {
		t.Fatalf("an upload with no consent: %d %s, want the 409 gate", rec.Code, rec.Body)
	}
	var gate management.GateReply
	decodeReply(t, rec, &gate)
	g := gate.Gate
	if !strings.Contains(g.Notice, "pluxy's local key") || !strings.Contains(g.Notice, "every account's sign-in") {
		t.Errorf("gate notice = %q", g.Notice)
	}
	if g.ID != "acme/themes" || g.Version != "1.0.0" || g.Title != "Acme themes" || g.Summary != "One theme." ||
		!slices.Equal(g.Kinds, []string{"theme"}) || g.Permissions == nil || len(g.Permissions) != 0 ||
		g.SHA256 != sha256Of(archive) || g.Size != int64(len(archive)) || g.Source.Kind != "file" || g.Tier != "unverified" {
		t.Errorf("gate = %+v, want what the file's manifest says and the file's digest and size", g)
	}
	if left, err := os.ReadDir(filepath.Join(h.pkgDir, ".staging")); err == nil && len(left) != 0 {
		t.Errorf("a refused upload staged %v", left)
	}
	if rec := h.call(t, http.MethodPost, "/packages/upload?allow_unverified=false", archive); rec.Code != http.StatusConflict {
		t.Errorf("allow_unverified=false: %d %s, want 409", rec.Code, rec.Body)
	}
	if got := h.packages(t); len(got) != 0 {
		t.Fatalf("a refused upload left %+v", got)
	}

	rec = h.call(t, http.MethodPost, "/packages/upload", []byte("not a package file"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("an upload that is not a package, with no consent: %d %s, want the 409 gate", rec.Code, rec.Body)
	}
	gate = management.GateReply{}
	decodeReply(t, rec, &gate)
	if gate.Gate.ID != "" || gate.Gate.Title != "" || gate.Gate.Permissions == nil || gate.Gate.SHA256 != sha256Of([]byte("not a package file")) {
		t.Errorf("gate of an unreadable file = %+v, want only the file's digest", gate.Gate)
	}

	rec = h.call(t, http.MethodPost, "/packages/upload?allow_unverified=true", archive)
	if rec.Code != http.StatusOK {
		t.Fatalf("an upload with consent: %d %s", rec.Code, rec.Body)
	}
	var reply management.PackageReply
	decodeReply(t, rec, &reply)
	if reply.Package.ID != "acme/themes" || reply.Package.Tier != "unverified" || reply.Package.Signer != "" {
		t.Errorf("uploaded = %+v, want unverified", reply.Package)
	}
}

func TestUploadWithAnotherFilesDigestIsRefusedBeforeAnythingIsUnpacked(t *testing.T) {
	h := startTrustCore(t, Options{})
	a := themeArchive(t)
	b := themeArchiveAt(t, "2.0.0")
	if sha256Of(a) == sha256Of(b) {
		t.Fatal("the two archives are the same file")
	}
	rec := h.call(t, http.MethodPost, "/packages/upload", a)
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "unverified" {
		t.Fatalf("gate of A: %d %s", rec.Code, rec.Body)
	}
	var gate management.GateReply
	decodeReply(t, rec, &gate)
	if gate.Gate.SHA256 != sha256Of(a) {
		t.Fatalf("gate sha256 = %q, want A's %s", gate.Gate.SHA256, sha256Of(a))
	}

	rec = h.call(t, http.MethodPost, "/packages/upload?allow_unverified=true&expect_sha256="+gate.Gate.SHA256, b)
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" {
		t.Fatalf("B with A's digest: %d %s, want 409 conflict", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); strings.Contains(body, gate.Gate.SHA256) || !strings.Contains(body, "uploaded package file") || !strings.Contains(body, "Nothing was installed") {
		t.Errorf("conflict body = %s, want plain words about the uploaded file and no digest", body)
	}
	if got := h.packages(t); len(got) != 0 {
		t.Fatalf("a refused upload left %+v", got)
	}
	if _, err := os.Stat(filepath.Join(h.pkgDir, "acme")); !os.IsNotExist(err) {
		t.Errorf("a refused upload left files: %v", err)
	}
	if left, err := os.ReadDir(filepath.Join(h.pkgDir, ".staging")); err == nil && len(left) != 0 {
		t.Errorf("a refused upload staged %v", left)
	}

	rec = h.call(t, http.MethodPost, "/packages/upload?allow_unverified=true&expect_sha256="+gate.Gate.SHA256, a)
	if rec.Code != http.StatusOK {
		t.Fatalf("A with its own digest: %d %s", rec.Code, rec.Body)
	}
}

func (h trustHarness) holdUpload(t *testing.T, target string) (*io.PipeWriter, <-chan *httptest.ResponseRecorder) {
	t.Helper()
	pr, pw := io.Pipe()
	done := make(chan *httptest.ResponseRecorder, 1)
	req := httptest.NewRequest(http.MethodPost, management.Prefix+target, pr)
	req.RemoteAddr = trustPeer
	req.Header.Set("Authorization", "Bearer mgmt-key")
	go func() {
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		done <- rec
	}()
	return pw, done
}

func TestOnlyTwoUploadsWithoutConsentAreReadAtOnce(t *testing.T) {
	h := startTrustCore(t, Options{})
	archive := themeArchive(t)
	var writers []*io.PipeWriter
	var done []<-chan *httptest.ResponseRecorder
	for range 2 {
		w, d := h.holdUpload(t, "/packages/upload")
		writers, done = append(writers, w), append(done, d)
	}
	deadline := time.Now().Add(5 * time.Second)
	for h.c.gateUploads.Load() != 2 {
		if time.Now().After(deadline) {
			t.Fatalf("%d uploads in flight, want 2", h.c.gateUploads.Load())
		}
		time.Sleep(time.Millisecond)
	}

	rec := h.call(t, http.MethodPost, "/packages/upload", archive)
	if rec.Code != http.StatusTooManyRequests || errorCodeOf(t, rec) != "rate_limit" || !strings.Contains(rec.Body.String(), "2 package files are already being read") {
		t.Fatalf("a third upload with no consent: %d %s, want 429 rate_limit", rec.Code, rec.Body)
	}
	if got := h.c.gateUploads.Load(); got != 2 {
		t.Errorf("a refused upload changed the count to %d", got)
	}
	if rec := h.call(t, http.MethodPost, "/packages/upload?allow_unverified=true", archive); rec.Code != http.StatusOK {
		t.Errorf("an upload with consent while two are read: %d %s, want it unlimited", rec.Code, rec.Body)
	}

	for i, w := range writers {
		if _, err := w.Write(archive); err != nil {
			t.Fatal(err)
		}
		w.Close()
		if rec := <-done[i]; rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "unverified" {
			t.Errorf("held upload %d: %d %s, want the 409 gate", i, rec.Code, rec.Body)
		}
	}
	if got := h.c.gateUploads.Load(); got != 0 {
		t.Errorf("%d uploads counted after all ended, want 0", got)
	}
	if rec := h.call(t, http.MethodPost, "/packages/upload", archive); rec.Code != http.StatusConflict {
		t.Errorf("an upload once the others ended: %d %s, want the 409 gate", rec.Code, rec.Body)
	}
	if left, err := os.ReadDir(filepath.Join(h.pkgDir, ".staging")); err == nil && len(left) != 0 {
		t.Errorf("uploads left %v staged", left)
	}
}

func TestAnUploadWhoseRequestEndedGetsNoGateAndLeavesNothingStaged(t *testing.T) {
	h := startTrustCore(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, management.Prefix+"/packages/upload", bytes.NewReader(themeArchive(t))).WithContext(ctx)
	req.RemoteAddr = trustPeer
	req.Header.Set("Authorization", "Bearer mgmt-key")
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	if rec.Code == http.StatusConflict || strings.Contains(rec.Body.String(), "gate") {
		t.Errorf("an upload whose request ended: %d %s, want no gate", rec.Code, rec.Body)
	}
	if left, err := os.ReadDir(filepath.Join(h.pkgDir, ".staging")); err == nil && len(left) != 0 {
		t.Errorf("the upload left %v staged", left)
	}
	if got := h.c.gateUploads.Load(); got != 0 {
		t.Errorf("%d uploads counted after it ended, want 0", got)
	}
}

func TestSetupInstallsBundledPackagesWithoutConsentOnlyWhenTheDigestMatches(t *testing.T) {
	for name, c := range map[string]struct {
		digest func(body []byte) string
		bundle bool
	}{
		"digest matches": {func(b []byte) string { return sha256Of(b) }, true},
		"no digest":      {func([]byte) string { return "" }, false},
		"other digest":   {func([]byte) string { return sha256Of([]byte("other")) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			ix := newTrustIndex(t, true, nil)
			body := ix.write()
			h := startTrustCore(t, Options{Bundled: ix.path, BundledDigest: c.digest(body)})

			rec := h.call(t, http.MethodGet, "/setup", nil)
			var setup management.Setup
			decodeReply(t, rec, &setup)
			offered := false
			for _, p := range setup.Picks {
				offered = offered || p.ID == "acme/themes"
			}
			if !offered {
				t.Fatalf("GET /setup picks = %+v, want acme/themes offered", setup.Picks)
			}

			rec = h.call(t, http.MethodPost, "/setup/apply", map[string]any{"picks": []string{"acme/themes"}})
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /setup/apply: %d %s", rec.Code, rec.Body)
			}
			var applied management.SetupApplyReply
			decodeReply(t, rec, &applied)
			if len(applied.Results) != 1 {
				t.Fatalf("results = %+v", applied.Results)
			}
			res := applied.Results[0]
			if c.bundle {
				if res.Status != management.SetupApplyDone || res.Package == nil || res.Package.Tier != "bundled" || res.Gate != nil {
					t.Errorf("result = %+v, want done as bundled with no gate", res)
				}
				return
			}
			if res.Status != management.SetupApplyUnverified || res.Gate == nil || res.Gate.Title != "Acme themes" || res.Package != nil {
				t.Fatalf("result = %+v, want unverified with a gate", res)
			}
			if got := h.packages(t); len(got) != 0 {
				t.Fatalf("a gated pick installed %+v", got)
			}

			rec = h.call(t, http.MethodPost, "/setup/apply", map[string]any{"picks": []string{"acme/themes"}, "allow_unverified": true})
			decodeReply(t, rec, &applied)
			res = applied.Results[0]
			if res.Status != management.SetupApplyDone || res.Package == nil || res.Package.Tier != "unverified" {
				t.Errorf("with consent: %+v, want done as unverified", res)
			}
		})
	}
}

func TestARevokedPackageIsDisabledAndCannotBeEnabled(t *testing.T) {
	ix := newTrustIndex(t, true, nil)
	h := startTrustCore(t, Options{}, trustRegistry{"home", ix.path})
	rec := h.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes", "registry": "home", "enable": true, "allow_unverified": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}
	if p := h.packages(t)[0]; !p.Enabled || p.Revoked != "" {
		t.Fatalf("before the revocation: enabled %v revoked %q", p.Enabled, p.Revoked)
	}

	ix.revoke("steals sign-ins.")
	h.registries(t)
	p := h.packages(t)[0]
	if p.Enabled || !strings.Contains(p.Revoked, "steals sign-ins") || !strings.Contains(p.Revoked, "home") {
		t.Errorf("after the revocation: enabled %v revoked %q, want disabled with the reason and the registry", p.Enabled, p.Revoked)
	}
	if got := h.registries(t)[0].Packages[0].Releases[0].Revoked; got != "steals sign-ins." {
		t.Errorf("the registry view's release revoked = %q", got)
	}

	rec = h.call(t, http.MethodPost, "/packages/acme/themes/enable", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "steals sign-ins; install a release") {
		t.Errorf("enabling a revoked package: %d %s, want 409 with the reason, its full stop dropped before the advice", rec.Code, rec.Body)
	}
	if p := h.packages(t)[0]; p.Enabled {
		t.Errorf("the revoked package was enabled")
	}
}

func TestOnlyATrustedSignedIndexRevokesAPackageItDidNotInstall(t *testing.T) {
	ix := newTrustIndex(t, true, nil)
	plain := newTrustIndex(t, false, nil)
	trusted, stranger := newKeyPair(t), newKeyPair(t)
	signed := newTrustIndex(t, false, &trusted)
	unknownSigner := newTrustIndex(t, false, &stranger)
	h := startTrustCore(t, Options{},
		trustRegistry{"home", ix.path}, trustRegistry{"plain", plain.path}, trustRegistry{"strangers", unknownSigner.path}, trustRegistry{"signed", signed.path})
	if rec := h.call(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": trusted.Public}); rec.Code != http.StatusOK {
		t.Fatalf("POST /trusted-keys: %d %s", rec.Code, rec.Body)
	}
	rec := h.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes", "registry": "home", "enable": true, "allow_unverified": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body)
	}

	plain.revoke("plain says so")
	unknownSigner.revoke("a stranger says so")
	h.registries(t)
	if p := h.packages(t)[0]; !p.Enabled || p.Revoked != "" {
		t.Fatalf("an unsigned or untrusted index of another registry touched the package: enabled %v revoked %q", p.Enabled, p.Revoked)
	}

	signed.revoke("the signer says so")
	h.registries(t)
	p := h.packages(t)[0]
	if p.Enabled || !strings.Contains(p.Revoked, "the signer says so") || !strings.Contains(p.Revoked, "signed") {
		t.Errorf("after a trusted signed index revoked it: enabled %v revoked %q, want disabled naming the reason and the registry signed", p.Enabled, p.Revoked)
	}
}

const secondTheme = `{"manifest_version": 2, "id": "acme/second", "version": "1.0.0", "title": "Second themes",
	"summary": "One more theme.", "contributes": {"themes": ["themes/*.json"]}}`

func secondThemeArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, body string }{{"pluxy-extension.json", secondTheme}, {"themes/dawn.json", `{"name": "Dawn"}`}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRevocationsFromEveryIndexReadDuringAnInstallApply(t *testing.T) {
	for name, c := range map[string]struct {
		install map[string]any
		code    int
	}{
		"install of another package by ID succeeds": {map[string]any{"id": "acme/second", "allow_unverified": true}, http.StatusOK},
		"install of an ID no registry lists fails":  {map[string]any{"id": "acme/missing", "allow_unverified": true}, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			trusted := newKeyPair(t)
			signed := newTrustIndex(t, false, &trusted)
			home := newTrustIndex(t, true, nil)
			second := secondThemeArchive(t)
			writeTestFile(t, filepath.Join(home.dir, "second.tar.gz"), string(second))
			secondEntry := map[string]any{"title": "Second themes", "summary": "One more theme.", "kinds": []string{"theme"},
				"releases": []any{map[string]any{"version": "1.0.0", "artifacts": map[string]any{"any": map[string]any{
					"url": "second.tar.gz", "sha256": sha256Of(second), "size": len(second)}}}}}
			body, err := json.Marshal(map[string]any{"registry_version": 1, "packages": map[string]any{"acme/themes": home.entry, "acme/second": secondEntry}})
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, home.path, string(body))

			h := startTrustCore(t, Options{}, trustRegistry{"signed", signed.path}, trustRegistry{"home", home.path})
			if rec := h.call(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": trusted.Public}); rec.Code != http.StatusOK {
				t.Fatalf("POST /trusted-keys: %d %s", rec.Code, rec.Body)
			}
			rec := h.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes", "registry": "home", "enable": true, "allow_unverified": true})
			if rec.Code != http.StatusOK {
				t.Fatalf("install: %d %s", rec.Code, rec.Body)
			}
			if p := h.packages(t)[0]; !p.Enabled || p.Revoked != "" {
				t.Fatalf("before the revocation: enabled %v revoked %q", p.Enabled, p.Revoked)
			}

			signed.revoke("signer pulled it")
			rec = h.call(t, http.MethodPost, "/packages", c.install)
			if rec.Code != c.code {
				t.Fatalf("install %v: %d %s, want %d", c.install, rec.Code, rec.Body, c.code)
			}
			var themes management.Package
			for _, p := range h.packages(t) {
				if p.ID == "acme/themes" {
					themes = p
				}
			}
			if themes.Enabled || !strings.Contains(themes.Revoked, "signer pulled it") || !strings.Contains(themes.Revoked, "signed") {
				t.Errorf("after an install that read the signed index: enabled %v revoked %q, want disabled naming the reason and the registry signed", themes.Enabled, themes.Revoked)
			}
		})
	}
}

func TestReplayedOlderSignedIndexIsRefusedAcrossCoreRestart(t *testing.T) {
	kp := newKeyPair(t)
	t1 := testSignedAt
	t2 := testSignedAt.Add(time.Hour)
	ix := newTrustIndex(t, true, &kp)
	ix.entry["tier"] = "verified"
	ix.signedAt = t2
	ix.write()

	h := startTrustCore(t, Options{}, trustRegistry{"signed", ix.path})
	if rec := h.call(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": kp.Public}); rec.Code != http.StatusOK {
		t.Fatalf("POST /trusted-keys: %d %s", rec.Code, rec.Body)
	}
	if regs := h.registries(t); len(regs) != 1 || regs[0].Signer != "acme" {
		t.Fatalf("initial registries: %+v", regs)
	}
	stateBytes, err := os.ReadFile(filepath.Join(StateDir(h.cfgPath), signedTimesFileName))
	if err != nil {
		t.Fatalf("reading state/%s: %v", signedTimesFileName, err)
	}
	if !strings.Contains(string(stateBytes), sha256Of([]byte(ix.path))) || strings.Contains(string(stateBytes), ix.path) {
		t.Errorf("state/%s = %s, want hashed URL only", signedTimesFileName, stateBytes)
	}

	ix.signedAt = t1
	ix.write()
	rec := h.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes"})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "before the copy core read earlier") {
		t.Fatalf("install from replayed older index: %d %s, want 422 naming older index", rec.Code, rec.Body)
	}
	if got := h.packages(t); len(got) != 0 {
		t.Fatalf("replayed index installed %+v", got)
	}

	h.c.Stop()
	restarted, err := Start(Options{ConfigPath: h.cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Stop)
	h2 := trustHarness{c: restarted, h: restarted.Management(), cfgPath: h.cfgPath, pkgDir: h.pkgDir}

	rec = h2.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes"})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "before the copy core read earlier") {
		t.Fatalf("install from replayed older index after restart: %d %s, want 422", rec.Code, rec.Body)
	}

	if rec := h2.call(t, http.MethodDelete, "/trusted-keys/acme", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /trusted-keys/acme: %d %s", rec.Code, rec.Body)
	}
	if rec := h2.call(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": kp.Public}); rec.Code != http.StatusOK {
		t.Fatalf("POST /trusted-keys again: %d %s", rec.Code, rec.Body)
	}
	if rec := h2.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes"}); rec.Code != http.StatusOK {
		t.Fatalf("install from the older index after the key was removed and trusted again: %d %s, want 200", rec.Code, rec.Body)
	}
}

func namedThemeArchive(t *testing.T, id string) []byte {
	t.Helper()
	m := `{"manifest_version": 2, "id": "` + id + `", "version": "1.0.0", "title": "` + id + `", "summary": "A theme.", "contributes": {"themes": ["themes/*.json"]}}`
	return archiveOf(t, []struct {
		name, body string
		mode       int64
	}{{"pluxy-extension.json", m, 0o644}, {"themes/dusk.json", `{"name": "Dusk"}`, 0o644}})
}

func TestFailedRevocationWriteReachesInstallRegistriesAndUpdates(t *testing.T) {
	trusted := newKeyPair(t)
	signed := newTrustIndex(t, true, &trusted)
	home := newTrustIndex(t, true, nil)

	thirdArc := namedThemeArchive(t, "acme/third")
	writeTestFile(t, filepath.Join(home.dir, "third.tar.gz"), string(thirdArc))
	thirdEntry := map[string]any{"title": "Third", "summary": "A theme.", "kinds": []string{"theme"},
		"releases": []any{map[string]any{"version": "1.0.0", "artifacts": map[string]any{"any": map[string]any{
			"url": "third.tar.gz", "sha256": sha256Of(thirdArc), "size": len(thirdArc)}}}}}
	homeBody, err := json.Marshal(map[string]any{"registry_version": 1, "packages": map[string]any{"acme/themes": home.entry, "acme/third": thirdEntry}})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, home.path, string(homeBody))

	urlDir := t.TempDir()
	secondArc := secondThemeArchive(t)
	writeTestFile(t, filepath.Join(urlDir, "second.tar.gz"), string(secondArc))
	secondEntry := map[string]any{"title": "Second themes", "summary": "One more theme.", "kinds": []string{"theme"},
		"releases": []any{map[string]any{"version": "1.0.0", "artifacts": map[string]any{"any": map[string]any{
			"url": "second.tar.gz", "sha256": sha256Of(secondArc), "size": len(secondArc)}}}}}
	urlIndex := filepath.Join(urlDir, "index.json")
	writeURLIndex := func(revoked []map[string]any) {
		m := map[string]any{"registry_version": 1, "packages": map[string]any{"acme/second": secondEntry}}
		if len(revoked) > 0 {
			m["revoked"] = revoked
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, urlIndex, string(b))
	}
	writeURLIndex(nil)

	h := startTrustCore(t, Options{}, trustRegistry{"signed", signed.path}, trustRegistry{"home", home.path})
	if rec := h.call(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": trusted.Public}); rec.Code != http.StatusOK {
		t.Fatalf("POST /trusted-keys: %d %s", rec.Code, rec.Body)
	}
	if rec := h.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes", "registry": "home", "enable": true, "allow_unverified": true}); rec.Code != http.StatusOK {
		t.Fatalf("install acme/themes: %d %s", rec.Code, rec.Body)
	}
	if rec := h.call(t, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "url", "url": urlIndex, "id": "acme/second"}, "enable": true, "allow_unverified": true}); rec.Code != http.StatusOK {
		t.Fatalf("install acme/second: %d %s", rec.Code, rec.Body)
	}

	signed.revoke("compromised")
	secondEntry["releases"] = append([]any{map[string]any{"version": "1.1.0", "artifacts": map[string]any{"any": map[string]any{
		"url": "second.tar.gz", "sha256": sha256Of(secondArc), "size": len(secondArc)}}}}, secondEntry["releases"].([]any)...)
	writeURLIndex([]map[string]any{{"id": "acme/second", "versions": []string{"1.0.0"}, "reason": "pulled"}})

	if err := os.MkdirAll(filepath.Join(h.pkgDir, ".staging"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(h.pkgDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(h.pkgDir, 0o755) })

	rec := h.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/third", "allow_unverified": true})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "disabling revoked packages (acme/themes) failed") {
		t.Errorf("install while revocation write fails: %d %s, want 422 naming the revocation failure", rec.Code, rec.Body)
	}
	if left, err := os.ReadDir(filepath.Join(h.pkgDir, ".staging")); err == nil && len(left) != 0 {
		t.Errorf("failed revocation left staged files: %v", left)
	}
	if _, err := os.Stat(filepath.Join(h.pkgDir, "acme", "third")); !os.IsNotExist(err) {
		t.Errorf("acme/third was installed despite failed revocation write: %v", err)
	}

	regRec := h.call(t, http.MethodGet, "/registries", nil)
	if regRec.Code != http.StatusOK {
		t.Fatalf("GET /registries: %d %s", regRec.Code, regRec.Body)
	}
	var regReply management.RegistriesReply
	decodeReply(t, regRec, &regReply)
	if len(regReply.Registries) != 2 || !strings.Contains(regReply.Registries[0].Error, "disabling revoked packages (acme/themes) failed") || len(regReply.Registries[0].Packages) != 0 {
		t.Errorf("GET /registries = %+v, want the signed registry to carry the revocation error and offer nothing", regReply.Registries)
	}

	upRec := h.call(t, http.MethodPost, "/packages/updates/check", nil)
	if upRec.Code != http.StatusOK {
		t.Fatalf("POST /packages/updates/check: %d %s", upRec.Code, upRec.Body)
	}
	var upReply management.UpdatesReply
	decodeReply(t, upRec, &upReply)
	joinedErrs := strings.Join(upReply.Errors, "\n")
	if !strings.Contains(joinedErrs, "disabling revoked packages (acme/themes) failed") || !strings.Contains(joinedErrs, "disabling revoked packages (acme/second) failed") {
		t.Errorf("updates check errors = %v, want both registry and source revocation failures", upReply.Errors)
	}
	if len(upReply.Updates) != 0 {
		t.Errorf("updates check offered %+v from an index whose revocations could not be recorded", upReply.Updates)
	}

	if err := os.Chmod(h.pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if regs := h.registries(t); len(regs) != 2 || regs[0].Error != "" {
		t.Errorf("after restoring write permission: %+v", regs)
	}
	for _, p := range h.packages(t) {
		if p.ID == "acme/themes" && (p.Enabled || p.Revoked == "") {
			t.Errorf("acme/themes after restoring write permission: %+v", p)
		}
	}
}

func TestGitConsentDoesNotWaitForAPackageChange(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git program")
	}
	repo := themeFolder(t)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one"}} {
		cmd := exec.Command(git, append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	h := startTrustCore(t, Options{})
	t.Setenv("PATH", filepath.Dir(git))
	t.Setenv(testGitFileEnv, "1")
	body := installBody(t, map[string]any{"source": map[string]any{"kind": "git", "url": "file://" + filepath.ToSlash(repo)}})

	h.c.pkgOps.Lock()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- h.call(t, http.MethodPost, "/packages", body) }()
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-done:
		h.c.pkgOps.Unlock()
	case <-time.After(30 * time.Second):
		h.c.pkgOps.Unlock()
		<-done
		t.Fatal("the consent for a git source waited for another package change to finish")
	}
	var reply struct {
		Gate packages.Gate `json:"gate"`
	}
	decodeReply(t, rec, &reply)
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "unverified" || reply.Gate.SHA256 == "" || reply.Gate.Source.Commit == "" || reply.Gate.ID != "acme/themes" {
		t.Fatalf("git consent: %d %s, want 409 unverified with the digest, commit and id", rec.Code, rec.Body)
	}
	if left, err := os.ReadDir(filepath.Join(h.pkgDir, ".staging")); err == nil && len(left) != 0 {
		t.Errorf("the consent's clone was left in staging: %v", left)
	}
}
