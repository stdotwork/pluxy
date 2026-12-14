package core

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

func (c *Core) handleQuotaKeys(m *server.Management) {
	m.Handle("GET /quota-keys", func(w http.ResponseWriter, r *http.Request) {
		keys := []clientKeyView{}
		own := c.Config().QuotaKeys
		for _, k := range own {
			keys = append(keys, c.keyView(k))
		}
		keys = append(keys, homeKeyViews(c.homeKeys().Quota, own)...)
		c.setLoadedETag(w)
		respond.JSON(w, http.StatusOK, management.ClientKeysReply{Keys: keys})
	})

	m.Handle("POST /quota-keys", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Label string `json:"label"`
		}
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		label, ok := c.checkKeyLabel(w, req.Label)
		if !ok {
			return
		}
		key, err := c.addQuotaKey(r, label)
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		respond.JSON(w, http.StatusCreated, management.NewClientKeyReply{Key: c.keyView(key), Value: key})
	})

	m.Handle("POST /quota-keys/{id}/reveal", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		key, ok := c.quotaKey(id)
		if !ok && c.refuseHomeKey(w, c.homeKeys().Quota, c.Config().QuotaKeys, id, "quota key") {
			return
		}
		if !ok {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no quota key %q", id))
			return
		}
		log.Printf("management: quota key %s shown to %s", id, server.ClientIP(r))
		respond.JSON(w, http.StatusOK, management.NewClientKeyReply{Key: c.keyView(key), Value: key})
	})

	m.Handle("PATCH /quota-keys/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if c.refuseHomeKey(w, c.homeKeys().Quota, c.Config().QuotaKeys, id, "quota key") {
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
		err := c.writeConfigFor(r, "renamed a quota key", c.edit(func(d *configdoc.Doc) error {
			keys, err := d.QuotaKeys()
			if err != nil {
				return err
			}
			i := slices.IndexFunc(keys, func(k string) bool { return c.keyID(k) == id })
			if i < 0 {
				return &editError{http.StatusNotFound, "not_found", fmt.Sprintf("no quota key %q", id)}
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

	m.Handle("DELETE /quota-keys/{id}", func(w http.ResponseWriter, r *http.Request) {
		if c.refuseHomeKey(w, c.homeKeys().Quota, c.Config().QuotaKeys, r.PathValue("id"), "quota key") {
			return
		}
		if c.refuseSharedKeyRemoval(w, c.homeKeys().Quota, c.Config().QuotaKeys, r.PathValue("id")) {
			return
		}
		if err := c.removeQuotaKey(r, r.PathValue("id")); err != nil {
			c.writeChangeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (c *Core) quotaKey(id string) (string, bool) {
	keys := c.Config().QuotaKeys
	i := slices.IndexFunc(keys, func(k string) bool { return c.keyID(k) == id })
	if i < 0 {
		return "", false
	}
	return keys[i], true
}

func (c *Core) addQuotaKey(r *http.Request, label string) (string, error) {
	key := "pq-" + newKey()
	return key, c.writeConfigFor(r, "added a quota key", c.edit(func(d *configdoc.Doc) error {
		if err := d.AddQuotaKey(key); err != nil {
			return err
		}
		if label == "" {
			return nil
		}
		return d.SetClientKeyLabel(c.keyID(key), label)
	}))
}

func (c *Core) removeQuotaKey(r *http.Request, id string) error {
	return c.writeConfigFor(r, "removed a quota key", c.edit(func(d *configdoc.Doc) error {
		found := false
		_, err := d.RemoveQuotaKeys(func(k string) bool {
			drop := c.keyID(k) == id
			found = found || drop
			return drop
		})
		switch {
		case err != nil:
			return err
		case !found:
			return &editError{http.StatusNotFound, "not_found", fmt.Sprintf("no quota key %q", id)}
		}
		d.RemoveClientKeyLabel(id)
		return nil
	}))
}
