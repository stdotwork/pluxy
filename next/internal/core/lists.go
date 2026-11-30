package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/protocol"
)

const listsFile = "models.json"

func newListsFile(dir string) *stateFile {
	return &stateFile{path: filepath.Join(dir, listsFile), version: 1, what: "model lists"}
}

type listOwner struct {
	fingerprint  string
	registration string
	credential   *protocol.Credential
}

func listKey(o listOwner, a *route.Account) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00", o.fingerprint, a.Extension)
	h.Write(canonicalJSON(a.Settings))
	h.Write([]byte{0})
	h.Write([]byte(a.ProxyURL))
	for _, k := range slices.Sorted(maps.Keys(a.Headers)) {
		fmt.Fprintf(h, "\x00%s\x00%s", k, a.Headers[k])
	}
	fmt.Fprintf(h, "\x00%s\x00", o.registration)
	if o.credential != nil {
		b, _ := json.Marshal(o.credential)
		h.Write(b)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func (c *Core) listKeys(s *snapshot) func(*route.Account) string {
	records := map[string]cred.Record{}
	if c.creds != nil {
		for _, r := range c.creds.Records() {
			records[r.ID] = r
		}
	}
	return func(a *route.Account) string {
		var o listOwner
		if g := s.exts[a.Extension]; g != nil {
			o.fingerprint = g.Fingerprint()
		}
		switch r, ok := records[a.ID]; {
		case a.Managed && ok:
			o.registration = r.Registration
			if r.Credential.Kind == protocol.CredentialAPIKey {
				o.credential = &r.Credential
			}
		case !a.Managed:
			o.credential = a.Credential
		}
		return listKey(o, a)
	}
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
		s.Router.SeedLists(saved, c.listKeys(s))
	}
}

func (c *Core) saveLists() {
	if s := c.cur.Load(); s != nil && s.Router != nil && !c.opts.SafeMode {
		c.lists.save(s.Router.SavedLists(c.listKeys(s)))
	}
}
