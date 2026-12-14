package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"

	"github.com/stdotwork/pluxy/next/internal/legacy"
	"github.com/stdotwork/pluxy/next/internal/link"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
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
			out = append(out, link.HomeKey{ID: id, SHA256: hex.EncodeToString(sum[:]), Masked: maskKey(k), Label: cfg.ClientKeyLabels[id]})
		}
		return out
	}
	c.home.ShareKeys(link.HomeKeys{Client: shared(cfg.ClientKeys), Quota: shared(cfg.QuotaKeys)})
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
			out = append(out, server.SharedKey{ID: k.ID, SHA256: sum, Label: k.Label})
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
			out = append(out, clientKeyView{ID: k.ID, Masked: k.Masked, Label: k.Label, Source: management.KeySourceHome})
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

func (c *Core) homeName() string {
	if s := c.node.Status(); s.Home != nil && s.Home.Name != "" {
		return s.Home.Name
	}
	return "(the pluxy this one is linked to)"
}
