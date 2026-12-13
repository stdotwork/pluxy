package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/private"
)

func onlyFlags(given map[string]bool, allowed ...string) error {
	for name := range given {
		if !slices.Contains(allowed, name) {
			return fmt.Errorf("-%s cannot be used with -%s", allowed[0], name)
		}
	}
	return nil
}

func keygen(base string, stdout io.Writer) error {
	pair, err := packages.GenerateKey()
	if err != nil {
		return err
	}
	secretPath, publicPath := base+".key", base+".pub"
	for _, p := range []string{secretPath, publicPath} {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("%s: %w: pluxy-pack never overwrites a key file", p, os.ErrExist)
		}
	}
	if err := private.WritePath(secretPath, []byte(pair.Secret), private.WriteOptions{Mode: 0o600, NoReplace: true}); err != nil {
		return err
	}
	if err := createNew(publicPath, pair.Public, 0o644); err != nil {
		os.Remove(secretPath)
		return err
	}
	_, line, _ := strings.Cut(strings.TrimSpace(pair.Public), "\n")
	fmt.Fprintf(stdout, "%s\n%s\n", pair.ID, line)
	return nil
}

func createNew(path, content string, mode fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

func readSecretKey(path string) ([]byte, string, error) {
	secret, err := os.ReadFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("-sign-key: %w", err)
	}
	id, err := packages.SecretKeyID(secret)
	if err != nil {
		return nil, "", fmt.Errorf("-sign-key %s: %w", path, err)
	}
	return secret, id, nil
}

func writeSignature(indexPath string, secret, index []byte) error {
	sig, err := packages.Sign(secret, index, filepath.Base(indexPath), time.Now())
	if err != nil {
		return err
	}
	return writeAtomic(indexPath+packages.SignatureSuffix, sig, 0o644, indexPath)
}

func signIndexFile(indexPath, keyPath string, stdout io.Writer) error {
	secret, id, err := readSecretKey(keyPath)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("%s: %w", indexPath, err)
	}
	var version int
	if err := json.Unmarshal(fields["registry_version"], &version); err != nil || version != packages.IndexVersion {
		return fmt.Errorf("%s: registry_version is not %d: only an index of that version is signed", indexPath, packages.IndexVersion)
	}
	if fields["key_id"], err = json.Marshal(id); err != nil {
		return err
	}
	body, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(indexPath); err == nil {
		mode = info.Mode().Perm()
	}
	if err := writeAtomic(indexPath, body, mode, indexPath); err != nil {
		return err
	}
	if err := writeSignature(indexPath, secret, body); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "signed %s with key %s and wrote %s\n", indexPath, id, indexPath+packages.SignatureSuffix)
	return nil
}

func signFile(path, keyPath string, stdout io.Writer) error {
	secret, id, err := readSecretKey(keyPath)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := writeSignature(path, secret, body); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "signed %s with key %s and wrote %s\n", path, id, path+packages.SignatureSuffix)
	return nil
}

func writeAtomic(path string, body []byte, mode fs.FileMode, accessFrom string) error {
	dir, name := filepath.Split(path)
	dir = filepath.Clean(dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return private.Write(root, dir, "."+name+".tmp-", name, body, private.WriteOptions{Mode: mode, AccessFrom: accessFrom})
}
