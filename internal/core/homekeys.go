package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"

	"github.com/stdotwork/pluxy/internal/legacy"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

func (c *Core) shareKeys(cfg *server.Config) {
	if c.home == nil {
		return
	}
	shared := func(keys []string) []link.HomeKey {
		out := []link.HomeKey{}
		for _, k := range keys {
			if slices.Contains(legacy.ExampleClientKeys, k) {
				continue
			}
			sum := sha256.Sum256([]byte(k))
			id := c.keyID(k)
			out = append(out, link.HomeKey{ID: id, SHA256: hex.EncodeToString(sum[:]), Masked: maskKey(k), Label: cfg.ClientKeyLabels[id], Tools: c.toolsOfKey(id),
				Limit: sharedLimit(cfg.ClientKeyLimits[id])})
		}
		return out
	}
	c.home.ShareKeys(link.HomeKeys{Client: shared(cfg.ClientKeys), Quota: shared(cfg.QuotaKeys)})
}

func sharedLimit(l server.KeyLimit) *link.KeyLimit {
	if l.Empty() {
		return nil
	}
	return &link.KeyLimit{EndsAt: l.EndsAt, Accounts: l.Accounts}
}

func limitShared(l *link.KeyLimit) server.KeyLimit {
	if l == nil {
		return server.KeyLimit{}
	}
	return server.KeyLimit{EndsAt: l.EndsAt, Accounts: l.Accounts}
}

func (c *Core) useHomeKeys(k link.HomeKeys) {
	c.shared.Set(sharedKeys(k.Client), sharedKeys(k.Quota))
	c.publishLinkChange(management.EventLinkChanged)
}

func sharedKeys(keys []link.HomeKey) []server.SharedKey {
	out := make([]server.SharedKey, 0, len(keys))
	for _, k := range keys {
		var sum [sha256.Size]byte
		if b, err := hex.DecodeString(k.SHA256); err == nil && len(b) == len(sum) {
			copy(sum[:], b)
			out = append(out, server.SharedKey{ID: k.ID, SHA256: sum, Label: k.Label, Limit: limitShared(k.Limit), Tools: k.Tools})
		}
	}
	return out
}

func homeKeyViews(home []link.HomeKey, own []string) []clientKeyView {
	sums := make([]string, len(own))
	for i, k := range own {
		sum := sha256.Sum256([]byte(k))
		sums[i] = hex.EncodeToString(sum[:])
	}
	out := []clientKeyView{}
	for _, k := range home {
		if !slices.Contains(sums, k.SHA256) {
			out = append(out, withLimit(clientKeyView{ID: k.ID, Masked: k.Masked, Label: k.Label, Source: management.KeySourceHome}, limitShared(k.Limit), k.Tools))
		}
	}
	return out
}

func (c *Core) refuseHomeKey(w http.ResponseWriter, home []link.HomeKey, own []string, id, kind string) bool {
	if !slices.ContainsFunc(home, func(k link.HomeKey) bool { return k.ID == id }) || slices.ContainsFunc(own, func(k string) bool { return c.keyID(k) == id }) {
		return false
	}
	respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf("%s %s comes from your home %s: change or remove it there", kind, id, c.homeName()))
	return true
}

func (c *Core) homeKeys() link.HomeKeys {
	if c.node == nil {
		return link.HomeKeys{}
	}
	return c.node.HomeKeys()
}

func (c *Core) refuseSharedKeyRemoval(w http.ResponseWriter, home []link.HomeKey, own []string, id string) bool {
	i := slices.IndexFunc(own, func(k string) bool { return c.keyID(k) == id })
	if i < 0 || !slices.ContainsFunc(home, func(k link.HomeKey) bool { return k.SHA256 == keySHA256(own[i]) }) {
		return false
	}
	respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf("key %s also comes from your home %s, and while this pluxy is linked it keeps working through your home, so removing this copy changes nothing: unlink first, then remove it here", id, c.homeName()))
	return true
}

func (c *Core) linkedHome() (string, bool) {
	if c.node == nil || c.node.Status().State != management.LinkLinked {
		return "", false
	}
	return c.homeName(), true
}

func (c *Core) refuseHomeOwnedEdit(cur, next []byte) error {
	home, linked := c.linkedHome()
	if !linked {
		return nil
	}
	before, err := server.ParseConfig(cur, c.opts.ConfigPath)
	if err != nil {
		return err
	}
	after, err := server.ParseConfig(next, c.opts.ConfigPath)
	if err != nil {
		return err
	}
	if err := refuseHomeSettingsEdit(home, before, after); err != nil {
		return err
	}
	hashes := func(cfg *server.Config) []string {
		var out []string
		for _, k := range append(slices.Clone(cfg.ClientKeys), cfg.QuotaKeys...) {
			out = append(out, keySHA256(k))
		}
		return out
	}
	ownBefore, ownAfter := hashes(before), hashes(after)
	hk := c.homeKeys()
	for _, k := range append(slices.Clone(hk.Client), hk.Quota...) {
		switch {
		case slices.Contains(ownBefore, k.SHA256) && !slices.Contains(ownAfter, k.SHA256):
			return &editError{http.StatusConflict, "conflict", fmt.Sprintf("key %s also comes from your home %s, and while this pluxy is linked it keeps working through your home: unlink first, then remove it here", k.ID, home)}
		case !slices.Contains(ownBefore, k.SHA256) && before.ClientKeyLabels[k.ID] != after.ClientKeyLabels[k.ID]:
			return &editError{http.StatusConflict, "conflict", fmt.Sprintf("key %s comes from your home %s: change its label there", k.ID, home)}
		}
	}
	return nil
}

func (c *Core) homeName() string {
	if c.node != nil {
		if s := c.node.Status(); s.Home != nil && s.Home.Name != "" {
			return s.Home.Name
		}
	}
	return "(the pluxy this one is linked to)"
}
