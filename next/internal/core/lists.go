package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"

	"github.com/stdotwork/pluxy/next/internal/route"
)

const listsFile = "models.json"

func newListsFile(dir string) *stateFile {
	return &stateFile{path: filepath.Join(dir, listsFile), version: 1, what: "model lists"}
}

func listKey(a *route.Account) string {
	h := sha256.New()
	h.Write([]byte(a.Extension))
	h.Write([]byte{0})
	h.Write(canonicalJSON(a.Settings))
	h.Write([]byte{0})
	if a.Credential != nil {
		b, _ := json.Marshal(a.Credential)
		h.Write(b)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func canonicalJSON(raw json.RawMessage) []byte {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return b
}

func (c *Core) seedLists(s *snapshot) {
	var saved map[string]route.SavedList
	if c.lists.load(&saved) {
		s.Router.SeedLists(saved, listKey)
	}
}

func (c *Core) saveLists() {
	if s := c.cur.Load(); s != nil && s.Router != nil && !c.opts.SafeMode {
		c.lists.save(s.Router.SavedLists(listKey))
	}
}
