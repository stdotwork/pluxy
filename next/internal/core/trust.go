package core

import (
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
	"gopkg.in/yaml.v3"
)

const signedTimesFileName = "signedtimes.json"

func newSignedTimes(stateDir string) *packages.SignedTimes {
	file := &stateFile{path: filepath.Join(stateDir, signedTimesFileName), version: 1, what: "registry signing times"}
	var loaded map[string]packages.SignedAt
	file.load(&loaded)
	return packages.NewSignedTimes(loaded, func(seen map[string]packages.SignedAt) { file.save(seen) })
}

func (c *Core) verifier(cfg *server.Config) packages.Verifier {
	v := packages.Verifier{BundledDigest: c.opts.BundledDigest, Times: c.signedTimes}
	if cfg != nil {
		keys, err := cfg.Packages.Keys()
		if err != nil {
			log.Printf("trusted keys: %v", err)
		}
		v.Keys = keys
	}
	return v
}

func trustedKeyView(k packages.PublicKey, text string) management.TrustedKey {
	return management.TrustedKey{Name: k.Name, Key: text, KeyID: k.ID(), Official: k.Official}
}

func (c *Core) trustedKeys() []management.TrustedKey {
	out := []management.TrustedKey{}
	cfg := c.Config()
	if cfg == nil {
		return out
	}
	keys, _ := cfg.Packages.Keys()
	for _, k := range keys {
		text := packages.OfficialKey
		if i := slices.IndexFunc(cfg.Packages.TrustedKeys, func(t packages.TrustedKey) bool { return t.Name == k.Name }); i >= 0 && !k.Official {
			text = cfg.Packages.TrustedKeys[i].Key
		}
		out = append(out, trustedKeyView(k, text))
	}
	return out
}

func trustedKeysIn(d *configdoc.Doc) ([]packages.TrustedKey, error) {
	var keys []packages.TrustedKey
	if n := d.Get("packages", "trusted_keys"); n != nil {
		if err := n.Decode(&keys); err != nil {
			return nil, fmt.Errorf("reading packages.trusted_keys: %w", err)
		}
	}
	return keys, nil
}

func setTrustedKeys(d *configdoc.Doc, keys []packages.TrustedKey) error {
	if len(keys) == 0 {
		d.Delete("packages", "trusted_keys")
		return nil
	}
	b, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil || n.Kind != yaml.DocumentNode || len(n.Content) != 1 {
		return fmt.Errorf("encoding packages.trusted_keys: %v", err)
	}
	return d.Set(n.Content[0], "packages", "trusted_keys")
}

func (c *Core) handleTrust(m *server.Management) {
	m.Handle("GET /trusted-keys", func(w http.ResponseWriter, r *http.Request) {
		c.setLoadedETag(w)
		manage.WriteJSON(w, http.StatusOK, management.TrustedKeysReply{Keys: c.trustedKeys()})
	})
	m.Handle("POST /trusted-keys", func(w http.ResponseWriter, r *http.Request) {
		var req packages.TrustedKey
		if !manage.ReadStrictJSON(w, r, &req) {
			return
		}
		if req.Name == packages.OfficialKeyName {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("the name %q is pluxy's own key's: give the key another name", req.Name))
			return
		}
		k, err := packages.ParsePublicKey(req.Name, req.Key)
		if err != nil {
			manage.WriteError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		for _, o := range c.trustedKeys() {
			if o.Name == k.Name || o.KeyID == k.ID() {
				manage.WriteError(w, http.StatusConflict, "conflict", fmt.Sprintf("core already trusts the key %s (%s)", o.Name, o.KeyID))
				return
			}
		}
		entry := packages.TrustedKey{Name: k.Name, Key: packages.FormatPublicKey(k)}
		err = c.writeConfigFor(r, "management API: trusted key "+k.Name+" added", c.edit(func(d *configdoc.Doc) error {
			keys, err := trustedKeysIn(d)
			if err != nil {
				return err
			}
			return setTrustedKeys(d, append(keys, entry))
		}))
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		log.Printf("trusted key %s (%s) added", k.Name, k.ID())
		manage.WriteJSON(w, http.StatusOK, management.TrustedKeyReply{Key: trustedKeyView(k, entry.Key)})
	})
	m.Handle("DELETE /trusted-keys/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name == packages.OfficialKeyName && packages.OfficialKey != "" {
			manage.WriteError(w, http.StatusConflict, "conflict", "pluxy's own key is built into core and cannot be removed")
			return
		}
		named := func(t packages.TrustedKey) bool { return t.Name == name }
		if !slices.ContainsFunc(c.Config().Packages.TrustedKeys, named) {
			manage.WriteError(w, http.StatusNotFound, "not_found", fmt.Sprintf("no trusted key named %q", name))
			return
		}
		removed := slices.DeleteFunc(c.trustedKeys(), func(k management.TrustedKey) bool { return k.Name != name || k.Official })
		if err := c.writeConfigFor(r, "management API: trusted key "+name+" removed", c.edit(func(d *configdoc.Doc) error {
			keys, err := trustedKeysIn(d)
			if err != nil {
				return err
			}
			return setTrustedKeys(d, slices.DeleteFunc(keys, named))
		})); err != nil {
			c.writeChangeError(w, err)
			return
		}
		for _, k := range removed {
			c.signedTimes.Forget(k.KeyID)
		}
		log.Printf("trusted key %s removed", name)
		w.WriteHeader(http.StatusNoContent)
	})
}

func revocationSource(r packages.Registry) packages.Source {
	return packages.Source{Kind: packages.SourceRegistry, Registry: r.Name}
}

func (c *Core) revocations(from packages.Source, ix *packages.Index) map[string]string {
	if ix == nil || len(ix.Revoked) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, p := range c.cur.Load().pkgs {
		if p.Revoked != "" {
			continue
		}
		reason, ok := ix.Revocation(p.ID, p.Version)
		if !ok || !(ix.Verified() || p.From().Same(from)) {
			continue
		}
		out[p.ID] = fmt.Sprintf("%s %s was revoked by %s: %s", p.ID, p.Version, from.String(), reason)
	}
	return out
}

func (c *Core) previousRevocations(from packages.Source, ix *packages.Index) map[string]string {
	if ix == nil || len(ix.Revoked) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, p := range c.cur.Load().pkgs {
		prev := p.Previous
		if prev == nil || prev.Revoked != "" {
			continue
		}
		reason, ok := ix.Revocation(p.ID, prev.Version)
		if !ok || !(ix.Verified() || prev.Source.Same(from)) {
			continue
		}
		out[p.ID] = fmt.Sprintf("%s %s was revoked by %s: %s", p.ID, prev.Version, from.String(), reason)
	}
	return out
}

func (c *Core) applyRevocations(from packages.Source, ix *packages.Index) error {
	if len(c.revocations(from, ix)) == 0 && len(c.previousRevocations(from, ix)) == 0 {
		return nil
	}
	c.pkgOps.Lock()
	defer c.pkgOps.Unlock()
	return c.revokeLocked(from, ix)
}

func (c *Core) revokeLocked(from packages.Source, ix *packages.Index) error {
	revoked, previous := c.revocations(from, ix), c.previousRevocations(from, ix)
	if len(revoked) == 0 && len(previous) == 0 {
		return nil
	}
	cur := c.cur.Load().pkgs
	c.reloading.Lock()
	err := c.transact(true, "revoking packages", func(st packages.State) {
		for id, why := range revoked {
			p := st[id]
			if p.Version != cur[id].Version {
				continue
			}
			p.Enabled, p.Revoked = false, why
			st[id] = p
		}
		for id, why := range previous {
			p := st[id]
			if p.Previous == nil || cur[id].Previous == nil || p.Previous.Version != cur[id].Previous.Version {
				continue
			}
			prev := *p.Previous
			prev.Revoked = why
			p.Previous = &prev
			st[id] = p
		}
	}, nil, nil)
	c.reloading.Unlock()
	for _, why := range previous {
		if err != nil {
			log.Printf("%s; recording it failed: %v", why, err)
			continue
		}
		log.Printf("%s; core will not roll back to it", why)
	}
	for _, why := range revoked {
		if err != nil {
			log.Printf("%s; disabling it failed: %v", why, err)
			continue
		}
		log.Printf("%s; it is disabled", why)
	}
	if err != nil {
		ids := map[string]bool{}
		for id := range revoked {
			ids[id] = true
		}
		for id := range previous {
			ids[id] = true
		}
		return fmt.Errorf("disabling revoked packages (%s) failed: %w", strings.Join(slices.Sorted(maps.Keys(ids)), ", "), err)
	}
	return nil
}
