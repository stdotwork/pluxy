package core

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

type keyKind struct {
	noun, aNoun  string
	path, prefix string
	own          func(cfg *server.Config) []string
	home         func(link.HomeKeys) []link.HomeKey
	list         func(d *configdoc.Doc) ([]string, error)
	add          func(d *configdoc.Doc, key string) error
	remove       func(d *configdoc.Doc, drop func(key string) bool) (int, error)
}

var quotaKeys = keyKind{
	noun: "quota key", aNoun: "a quota key", path: "/quota-keys", prefix: "pq-",
	own:  func(cfg *server.Config) []string { return cfg.QuotaKeys },
	home: func(h link.HomeKeys) []link.HomeKey { return h.Quota },
	list: (*configdoc.Doc).QuotaKeys, add: (*configdoc.Doc).AddQuotaKey, remove: (*configdoc.Doc).RemoveQuotaKeys,
}

var agentKeys = keyKind{
	noun: "agent key", aNoun: "an agent key", path: "/agent-keys", prefix: "pa-",
	own:  func(cfg *server.Config) []string { return cfg.AgentKeys },
	home: func(link.HomeKeys) []link.HomeKey { return nil },
	list: (*configdoc.Doc).AgentKeys, add: (*configdoc.Doc).AddAgentKey, remove: (*configdoc.Doc).RemoveAgentKeys,
}

func (c *Core) handleQuotaKeys(m *server.Management) { c.handleKeys(m, quotaKeys) }

func (c *Core) handleAgentKeys(m *server.Management) { c.handleKeys(m, agentKeys) }

func (c *Core) handleKeys(m *server.Management, kind keyKind) {
	m.Handle("GET "+kind.path, func(w http.ResponseWriter, r *http.Request) {
		keys := []clientKeyView{}
		own := kind.own(c.Config())
		for _, k := range own {
			keys = append(keys, c.keyView(k))
		}
		keys = append(keys, homeKeyViews(kind.home(c.homeKeys()), own)...)
		c.setLoadedETag(w)
		respond.JSON(w, http.StatusOK, management.ClientKeysReply{Keys: keys})
	})

	m.Handle("POST "+kind.path, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AllowPause bool   `json:"allow_pause"`
			Label      string `json:"label"`
		}
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		label, ok := c.checkKeyLabel(w, req.Label)
		if !ok {
			return
		}
		if req.AllowPause && kind.path != agentKeys.path {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "only agent keys can pause accounts")
			return
		}
		key, err := c.addListedKey(r, kind, label, req.AllowPause)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusCreated, management.NewClientKeyReply{Key: c.keyView(key), Value: key})
	})

	m.Handle("POST "+kind.path+"/{id}/reveal", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		key, ok := c.listedKey(kind, id)
		if !ok && c.refuseHomeKey(w, kind.home(c.homeKeys()), kind.own(c.Config()), id, kind.noun) {
			return
		}
		if !ok {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no %s %q", kind.noun, id))
			return
		}
		log.Printf("management: %s %s shown to %s", kind.noun, id, server.ClientIP(r))
		respond.JSON(w, http.StatusOK, management.NewClientKeyReply{Key: c.keyView(key), Value: key})
	})

	m.Handle("PATCH "+kind.path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if c.refuseHomeKey(w, kind.home(c.homeKeys()), kind.own(c.Config()), id, kind.noun) {
			return
		}
		var req struct {
			Label json.RawMessage `json:"label"`
		}
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		var sent *string
		if req.Label == nil || json.Unmarshal(req.Label, &sent) != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "send label as a string, or null for none")
			return
		}
		label := ""
		if sent != nil {
			var ok bool
			if label, ok = c.checkKeyLabel(w, *sent); !ok {
				return
			}
		}
		var masked string
		err := c.writeConfigFor(r, "renamed "+kind.aNoun, c.edit(func(d *configdoc.Doc) error {
			keys, err := kind.list(d)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(keys, func(k string) bool { return c.keyID(k) == id })
			if i < 0 {
				return &editError{http.StatusNotFound, "not_found", fmt.Sprintf("no %s %q", kind.noun, id)}
			}
			masked = maskKey(keys[i])
			return d.SetClientKeyLabel(id, label)
		}))
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusOK, clientKeyView{ID: id, Masked: masked, Label: c.Config().ClientKeyLabels[id]})
	})

	m.Handle("DELETE "+kind.path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		if c.refuseHomeKey(w, kind.home(c.homeKeys()), kind.own(c.Config()), r.PathValue("id"), kind.noun) {
			return
		}
		if c.refuseSharedKeyRemoval(w, kind.home(c.homeKeys()), kind.own(c.Config()), r.PathValue("id")) {
			return
		}
		if err := c.removeListedKey(r, kind, r.PathValue("id")); err != nil {
			c.writeChangeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (c *Core) quotaKey(id string) (string, bool) { return c.listedKey(quotaKeys, id) }

func (c *Core) listedKey(kind keyKind, id string) (string, bool) {
	keys := kind.own(c.Config())
	i := slices.IndexFunc(keys, func(k string) bool { return c.keyID(k) == id })
	if i < 0 {
		return "", false
	}
	return keys[i], true
}

func (c *Core) addListedKey(r *http.Request, kind keyKind, label string, allowPause bool) (string, error) {
	key := kind.prefix + newKey()
	return key, c.writeConfigFor(r, "added "+kind.aNoun, c.edit(func(d *configdoc.Doc) error {
		if err := kind.add(d, key); err != nil {
			return err
		}
		if allowPause {
			if err := d.Set(configdoc.Bool(true), "agent_pause", c.keyID(key)); err != nil {
				return err
			}
		}
		if label == "" {
			return nil
		}
		return d.SetClientKeyLabel(c.keyID(key), label)
	}))
}

func (c *Core) removeListedKey(r *http.Request, kind keyKind, id string) error {
	return c.writeConfigFor(r, "removed "+kind.aNoun, c.edit(func(d *configdoc.Doc) error {
		found := false
		_, err := kind.remove(d, func(k string) bool {
			drop := c.keyID(k) == id
			found = found || drop
			return drop
		})
		switch {
		case err != nil:
			return err
		case !found:
			return &editError{http.StatusNotFound, "not_found", fmt.Sprintf("no %s %q", kind.noun, id)}
		}
		if kind.path == agentKeys.path {
			d.Delete("agent_pause", id)
		}
		d.RemoveClientKeyLabel(id)
		return nil
	}))
}
