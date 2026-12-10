package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func selfSigned(t *testing.T, cn string) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     []string{"localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})
}

func served(t *testing.T, c *CertFiles) string {
	t.Helper()
	c.mu.Lock()
	c.checked = time.Time{}
	c.mu.Unlock()
	pair, err := c.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf.Subject.CommonName
}

func TestCertFilesReadAgainWhenChanged(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	stamp := time.Now().Add(-time.Hour)
	writeFile := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		stamp = stamp.Add(time.Second)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	write := func(certPEM, keyPEM []byte) {
		t.Helper()
		writeFile(certPath, certPEM)
		writeFile(keyPath, keyPEM)
	}
	certA, keyA := selfSigned(t, "first")
	write(certA, keyA)
	c, err := LoadCertFiles(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := served(t, c); got != "first" {
		t.Fatalf("served %q, want first", got)
	}

	certB, keyB := selfSigned(t, "renewed")
	write(certB, keyB)
	if got := served(t, c); got != "renewed" {
		t.Errorf("after renewal served %q, want renewed", got)
	}

	certC, keyC := selfSigned(t, "third")
	writeFile(certPath, certC)
	if got := served(t, c); got != "renewed" {
		t.Errorf("with a certificate that does not match its key, served %q, want renewed", got)
	}
	writeFile(keyPath, keyC)
	if got := served(t, c); got != "third" {
		t.Errorf("once the key matches, served %q, want third", got)
	}
}

func TestLoadCertFilesNeedsAPair(t *testing.T) {
	dir := t.TempDir()
	certPEM, _ := selfSigned(t, "x")
	_, otherKey := selfSigned(t, "y")
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if _, err := LoadCertFiles(certPath, keyPath); err == nil {
		t.Error("missing files loaded")
	}
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, otherKey, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCertFiles(certPath, keyPath); err == nil {
		t.Error("a certificate with another certificate's key loaded")
	}
}

func TestConfigTLS(t *testing.T) {
	if _, err := ParseConfig([]byte(`{"listen":"127.0.0.1:0","client_keys":["k"],"management_key":"m","tls":{"enable":true,"cert":"c.pem"}}`), "/srv/pluxy/config.json"); err == nil || !strings.Contains(err.Error(), "tls.key") {
		t.Errorf("tls without a key: ParseConfig = %v", err)
	}
	dir := filepath.Join(t.TempDir(), "pluxy")
	keyFile := filepath.Join(t.TempDir(), "k.pem")
	keyJSON, err := json.Marshal(" " + keyFile + " ")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseConfig([]byte(`{"listen":"127.0.0.1:0","client_keys":["k"],"management_key":"m","tls":{"enable":true,"cert":" certs/c.pem","key":`+string(keyJSON)+`}}`), filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if c.TLS.Cert != filepath.Join(dir, "certs", "c.pem") || c.TLS.Key != keyFile {
		t.Errorf("tls = %+v, want the paths trimmed and the cert relative to the config file", c.TLS)
	}
	c, err = ParseConfig([]byte(`{"listen":"127.0.0.1:0","client_keys":["k"],"management_key":"m","tls":{"cert":"c.pem"}}`), "/srv/pluxy/config.json")
	if err != nil {
		t.Fatal(err)
	}
	if tc, err := c.TLSConfig(); tc != nil || err != nil {
		t.Errorf("tls off: TLSConfig = %v, %v; want none", tc, err)
	}
}

func TestTLSFilesCheck(t *testing.T) {
	if err := (TLSFiles{Enable: false}).Check(); err != nil {
		t.Errorf("disabled: %v", err)
	}
	if err := (TLSFiles{Enable: false, Cert: "missing.pem", Key: "missing.key"}).Check(); err != nil {
		t.Errorf("disabled with missing paths: %v", err)
	}
	for name, f := range map[string]TLSFiles{
		"empty":        {Enable: true},
		"missing key":  {Enable: true, Cert: "c.pem"},
		"missing cert": {Enable: true, Key: "k.pem"},
	} {
		if err := f.Check(); err == nil || !strings.Contains(err.Error(), "tls.cert") || !strings.Contains(err.Error(), "tls.key") {
			t.Errorf("%s: Check = %v", name, err)
		}
	}
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	otherKeyPath := filepath.Join(dir, "other-key.pem")
	certPEM, keyPEM := selfSigned(t, "ok")
	_, otherKeyPEM := selfSigned(t, "other")
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherKeyPath, otherKeyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (TLSFiles{Enable: true, Cert: certPath, Key: keyPath}).Check(); err != nil {
		t.Errorf("valid pair: %v", err)
	}
	if err := (TLSFiles{Enable: true, Cert: certPath, Key: otherKeyPath}).Check(); err == nil || !strings.Contains(err.Error(), certPath) || !strings.Contains(err.Error(), otherKeyPath) {
		t.Errorf("mismatched pair: Check = %v", err)
	}
	written := TLSFiles{Enable: true, Cert: `certs\c.pem`, Key: `certs\k.pem`}
	if err := written.Check(); err == nil || !strings.Contains(err.Error(), `"certs\c.pem"`) || !strings.Contains(err.Error(), `"certs\k.pem"`) {
		t.Errorf("paths with backslashes: Check = %v, want them as written", err)
	}
	missingCert, missingKey := filepath.Join(dir, "missing.pem"), filepath.Join(dir, "missing.key")
	if err := (TLSFiles{Enable: true, Cert: missingCert, Key: missingKey}).Check(); err == nil || !strings.Contains(err.Error(), missingCert) || !strings.Contains(err.Error(), missingKey) {
		t.Errorf("missing files: Check = %v", err)
	}
}
