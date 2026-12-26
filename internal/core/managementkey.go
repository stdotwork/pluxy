package core

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
)

const (
	LocalKeyFile  = "local-management-key"
	localKeyRetry = time.Second
)

var hashKey = server.HashKey

func LocalKeyPath(configPath string) string {
	return filepath.Join(StateDir(configPath), LocalKeyFile)
}

const (
	localNonceHeader = "X-Pluxy-Nonce"
	localProofHeader = "X-Pluxy-Proof"
)

func (c *Core) ProvesLocalKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if nonce := r.Header.Get(localNonceHeader); nonce != "" && len(nonce) <= 64 && r.URL.Path == "/healthz" {
			w.Header().Set(localProofHeader, localProof(c.localKey, nonce))
		}
		next.ServeHTTP(w, r)
	})
}

func AskForLocalProof(r *http.Request) (proven func(resp *http.Response, localKey string) bool) {
	nonce := rand.Text()
	r.Header.Set(localNonceHeader, nonce)
	return func(resp *http.Response, localKey string) bool {
		return localKey != "" && hmac.Equal([]byte(resp.Header.Get(localProofHeader)), []byte(localProof(localKey, nonce)))
	}
}

func localProof(localKey, nonce string) string {
	h := hmac.New(sha256.New, []byte(localKey))
	h.Write([]byte("pluxy healthz " + nonce))
	return hex.EncodeToString(h.Sum(nil))
}

func (c *Core) writeLocalKey() {
	path := LocalKeyPath(c.opts.ConfigPath)
	write := func() error { return private.WritePath(path, []byte(c.localKey+"\n"), private.WriteOptions{}) }
	err := write()
	if err == nil {
		return
	}
	log.Printf("warning: core's local key could not be written to %s, so until it is, pluxy commands on this computer need --key or PLUXY_MANAGEMENT_KEY: %v", path, err)
	c.bgWG.Go(func() {
		retry := time.NewTicker(localKeyRetry)
		defer retry.Stop()
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-retry.C:
			}
			if write() == nil {
				log.Printf("core's local key is now written to %s", path)
				return
			}
		}
	})
}

func (c *Core) removeLocalKey() {
	if c.localKey == "" {
		return
	}
	path := LocalKeyPath(c.opts.ConfigPath)
	if b, err := private.ReadFile(path); err == nil && strings.TrimSpace(string(b)) == c.localKey {
		_ = os.Remove(path)
	}
}

type hashedKey struct{ key, hash string }

func (c *Core) withKeyHashed(b []byte) ([]byte, *hashedKey) {
	path := c.opts.ConfigPath
	cfg, err := server.ParseConfig(b, path)
	if err != nil || server.IsKeyHash(cfg.ManagementKey) {
		return b, nil
	}
	key := cfg.ManagementKey
	if !server.CanHashKey(key) {
		c.keepClear(key, fmt.Sprintf("it is longer than %d bytes, the most bcrypt can hash; replace it with a shorter key (pluxy key rotate-management --show-key makes one)", server.MaxHashedKey))
		return b, nil
	}
	hash, err := c.hashFor(key)
	if err != nil {
		c.keepClear(key, fmt.Sprintf("hashing it failed: %v", err))
		return b, nil
	}
	next, err := c.edit(func(d *configdoc.Doc) error { return d.SetManagementKey(hash) })(b)
	if err == nil {
		var written *server.Config
		if written, err = server.ParseConfig(next, path); err == nil && written.ManagementKey != hash {
			err = fmt.Errorf("the edit did not reach the key core reads")
		}
	}
	if err != nil {
		c.keepClear(key, fmt.Sprintf("its hash could not be put in its place: %s", c.scrub(err.Error(), b)))
		return b, nil
	}
	return next, &hashedKey{key: key, hash: hash}
}

func (c *Core) hashKeyInFile() {
	if c.stopped {
		return
	}
	path := c.opts.ConfigPath
	b, err := private.ReadFile(path)
	if err != nil {
		return
	}
	next, h := c.withKeyHashed(b)
	if h == nil {
		return
	}
	unchanged := func() bool {
		now, err := private.ReadFile(path)
		return err == nil && bytes.Equal(now, b)
	}
	if !unchanged() {
		return
	}
	switch err := writeFileAtomicIf(path, next, unchanged); {
	case errors.Is(err, errFileChanged):
		return
	case err != nil:
		c.keepClear(h.key, fmt.Sprintf("writing its hash there failed: %v", err))
		return
	}
	c.keys.Remember(h.hash, h.key)
	log.Printf("config: %s now holds a bcrypt hash of the management key in place of the key itself", path)
}

func (c *Core) hashFor(key string) (string, error) {
	if cur := c.cur.Load(); cur != nil && server.IsKeyHash(cur.Config.ManagementKey) && c.keys.Matches(cur.Config.ManagementKey, key) {
		return cur.Config.ManagementKey, nil
	}
	return hashKey(key)
}

func (c *Core) keepClear(key, why string) {
	d := sha256.Sum256([]byte(key))
	if c.clearWarned == d {
		return
	}
	c.clearWarned = d
	log.Printf("warning: the management key in %s stays in clear: %s; core runs on it as it is", c.opts.ConfigPath, why)
}
