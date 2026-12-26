package link

import (
	"encoding/hex"
	"log"
	"reflect"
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

	Limit *KeyLimit `json:"limit,omitempty"`
	Tools []string  `json:"tools,omitempty"`
}

type HomeKeys struct {
	Client []HomeKey `json:"client"`
	Quota  []HomeKey `json:"quota"`
}

type keysMessage struct {
	Type string `json:"type"`
	HomeKeys
}

func (k HomeKeys) equal(o HomeKeys) bool {
	same := func(a, b HomeKey) bool { return reflect.DeepEqual(a, b) }
	return slices.EqualFunc(k.Client, o.Client, same) && slices.EqualFunc(k.Quota, o.Quota, same)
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
			log.Printf("error: link: your home sent more than %d keys of one kind; the rest are not used", maxHomeKeys)
			return out
		case !wordy(k.ID, maxName) || err != nil || len(sum) != 32 || slices.ContainsFunc(out, func(o HomeKey) bool { return o.ID == k.ID }):
			log.Printf("error: link: a key your home sent names no valid ID or hash, so it is not used")
			continue
		}
		out = append(out, HomeKey{ID: k.ID, SHA256: hex.EncodeToString(sum), Masked: cleanTo(k.Masked, maxMasked), Label: clean(k.Label), Limit: k.Limit, Tools: k.Tools})
	}
	return out
}

func (h *Home) ShareKeys(k HomeKeys) {
	h.share(func() bool { return h.sharedKeys.share(k) })
}

func keysOut(k HomeKeys) any { return keysMessage{Type: msgKeys, HomeKeys: k} }

func (n *Node) HomeKeys() HomeKeys {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.keys.value
}

func (n *Node) OnKeys(f func(HomeKeys)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.keys.on = f
}

func newKeptKeys(path string) keptCopy[HomeKeys] {
	empty := HomeKeys{Client: []HomeKey{}, Quota: []HomeKey{}}
	return keptCopy[HomeKeys]{file: jsonFile[homeCopy[HomeKeys]]{path: path}, what: "keys", value: empty, empty: empty,
		equal: HomeKeys.equal, check: HomeKeys.checked}
}
