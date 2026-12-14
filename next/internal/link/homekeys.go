package link

import (
	"encoding/hex"
	"log"
	"slices"
)

const (
	HomeKeysFile = "home-keys.json"
	msgKeys      = "keys"
	maxHomeKeys  = 1000
	maxMasked    = 16
)

type HomeKey struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Masked string `json:"masked"`
	Label  string `json:"label,omitempty"`
}

type HomeKeys struct {
	Client []HomeKey `json:"client"`
	Quota  []HomeKey `json:"quota"`
}

type keysMessage struct {
	Type string `json:"type"`
	HomeKeys
}

type keysFile struct {
	HomeID string `json:"home_id"`
	HomeKeys
}

func (k HomeKeys) equal(o HomeKeys) bool {
	return slices.Equal(k.Client, o.Client) && slices.Equal(k.Quota, o.Quota)
}

func (k HomeKeys) checked() HomeKeys {
	return HomeKeys{Client: checkedKeys(k.Client), Quota: checkedKeys(k.Quota)}
}

func checkedKeys(in []HomeKey) []HomeKey {
	out := []HomeKey{}
	for _, k := range in {
		sum, err := hex.DecodeString(k.SHA256)
		switch {
		case len(out) >= maxHomeKeys:
			log.Printf("error: link: the home sent more than %d keys of one kind; the rest are not used", maxHomeKeys)
			return out
		case !wordy(k.ID, maxName) || err != nil || len(sum) != 32 || slices.ContainsFunc(out, func(o HomeKey) bool { return o.ID == k.ID }):
			log.Printf("error: link: a key the home sent names no valid ID or hash, so it is not used")
			continue
		}
		out = append(out, HomeKey{ID: k.ID, SHA256: hex.EncodeToString(sum), Masked: cleanTo(k.Masked, maxMasked), Label: clean(k.Label)})
	}
	return out
}

func (h *Home) ShareKeys(k HomeKeys) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.keysSet && h.shared.equal(k) {
		return
	}
	h.shared, h.keysSet = k, true
	h.keysRev++
	for _, c := range h.conns {
		c.poke()
	}
}

func (h *Home) sharing() (HomeKeys, bool, uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.shared, h.keysSet, h.keysRev
}

func (n *Node) HomeKeys() HomeKeys {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.keys
}

func (n *Node) OnKeys(f func(HomeKeys)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onKeys = f
}

func (n *Node) loadKeys() {
	f, found, err := n.keysFile.load()
	switch {
	case err != nil:
		log.Printf("error: link: %s cannot be read, so the home's keys work here only once it connects again: %v", n.keysFile.path, err)
	case !found:
		return
	case n.link != nil && f.HomeID == n.link.HomeID:
		n.keys = f.HomeKeys.checked()
		return
	}
	if err := n.keysFile.remove(); err != nil {
		log.Printf("error: %v", err)
	}
}

func (n *Node) setKeys(l *homeLink, k HomeKeys) {
	k = k.checked()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != l || n.keys.equal(k) {
		return
	}
	if err := n.keysFile.save(keysFile{HomeID: l.HomeID, HomeKeys: k}); err != nil {
		log.Printf("error: link: the home's keys work until this pluxy stops, but not after a restart while the home is away: %v", err)
	}
	n.keys = k
	if n.onKeys != nil {
		n.onKeys(k)
	}
}

func (n *Node) dropKeys() {
	if err := n.keysFile.remove(); err != nil {
		log.Printf("error: %v", err)
	}
	n.keys = HomeKeys{}
	if n.onKeys != nil {
		n.onKeys(n.keys)
	}
}
