package link

import (
	"encoding/json"
	"errors"
	"log"
	"slices"

	"github.com/stdotwork/pluxy/management"
)

var ErrAccessChanged = errors.New("this computer or its access changed. Review the computer and its accounts again before saving")

func (d storedDevice) accessRevision() string {
	data, _ := json.Marshal([]any{d.ID, d.Name, d.TokenSHA256, d.Group, d.LimitedTo, d.ClientKeyIDs})
	return hashOf(string(data))
}

func gets(limit *[]string, account string) bool {
	return limit == nil || slices.Contains(*limit, account)
}

func inBoth(limit *[]string, accounts []string) *[]string {
	both := slices.DeleteFunc(slices.Clone(accounts), func(id string) bool { return !gets(limit, id) })
	return &both
}

func (h *Home) OnLimited(f func(s HomeSettings, accounts []string) HomeSettings) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onLimited = f
}

func (h *Home) Limit(device string, accounts *[]string) (management.DeviceLimited, error) {
	return h.LimitAt(device, accounts, "")
}

func (h *Home) LimitAt(device string, accounts *[]string, revision string) (management.DeviceLimited, error) {
	if h.devices.broken != nil {
		return management.DeviceLimited{}, h.devices.broken
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	i := h.devices.index(device)
	if i < 0 {
		return management.DeviceLimited{}, ErrNotFound
	}
	if revision != "" && revision != h.devices.list[i].accessRevision() {
		return management.DeviceLimited{}, ErrAccessChanged
	}
	devices := slices.Clone(h.devices.list)
	devices[i].Group = ""
	devices[i].LimitedTo = accounts
	if err := h.saveLimits(devices, h.devices.codes); err != nil {
		return management.DeviceLimited{}, err
	}
	d := h.devices.list[i]
	if accounts == nil {
		log.Printf("link: %s (%s) gets every account this home lends", d.Name, d.ID)
	} else {
		log.Printf("link: %s (%s) gets only the %d accounts chosen for it", d.Name, d.ID, len(*accounts))
	}
	taken := slices.DeleteFunc(slices.Clone(d.Keys), func(k LentKey) bool { return gets(accounts, k.ID) })
	return management.DeviceLimited{Device: h.view(d), Keys: stillWorking(taken, h.keys, h.now())}, nil
}

func (h *Home) saveLimits(devices []storedDevice, codes []storedCode) error {
	if err := h.saveDevices(devicesFile{Devices: devices, OpenUntil: h.devices.openUntil, Codes: codes}); err != nil {
		return err
	}
	for _, c := range h.conns {
		c.poke()
	}
	h.changed()
	return nil
}

func (h *Home) ForgetAccount(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	devices, codes, named := slices.Clone(h.devices.list), slices.Clone(h.devices.codes), false
	forget := func(limit **[]string) {
		if *limit != nil && gets(*limit, id) {
			left := slices.DeleteFunc(slices.Clone(**limit), func(o string) bool { return o == id })
			*limit, named = &left, true
		}
	}
	for i := range devices {
		forget(&devices[i].LimitedTo)
	}
	for i := range codes {
		forget(&codes[i].LimitedTo)
	}
	if !named {
		return
	}
	if err := h.saveLimits(devices, codes); err != nil {
		log.Printf("error: link: account %s was removed, but devices or join codes limited to chosen accounts still name it: %v", id, err)
	}
}

func (h *Home) LimitOf(device string) (accounts *[]string, linked bool) {
	accounts, _, linked = h.limitsOf(device)
	return accounts, linked
}

func (h *Home) limitsOf(device string) (accounts, clientKeys *[]string, linked bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	i := h.devices.index(device)
	if i < 0 {
		return nil, nil, false
	}
	return h.devices.list[i].LimitedTo, h.devices.list[i].ClientKeyIDs, true
}

func (h *Home) settingsFor(limit *[]string) func(HomeSettings) any {
	h.mu.Lock()
	f := h.onLimited
	h.mu.Unlock()
	return func(s HomeSettings) any {
		if limit != nil && f != nil {
			s = f(s, *limit)
		}
		return settingsOut(s)
	}
}

func keysFor(limit, clientKeys *[]string, limits bool) func(HomeKeys) any {
	return func(k HomeKeys) any {
		if !limits || clientKeys != nil {
			k.Client = slices.DeleteFunc(slices.Clone(k.Client), func(k HomeKey) bool { return !limits && k.Limit != nil || !gets(clientKeys, k.ID) })
		}
		if limit != nil {
			k = HomeKeys{Client: forDevice(k.Client, limit), Quota: forDevice(k.Quota, limit)}
		}
		return keysOut(k)
	}
}

func forDevice(keys []HomeKey, limit *[]string) []HomeKey {
	out := slices.Clone(keys)
	for i := range out {
		out[i].Label, out[i].Limit = "", out[i].Limit.forDevice(limit)
	}
	return out
}

func (h *Home) lending(limit *[]string, limits bool) ([]json.RawMessage, []string, []LentKey, uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lent == nil || limit == nil && (limits || len(h.ruled) == 0) {
		return h.lent, h.keep, h.keys, h.lentRev
	}
	may := h.lendable(limit, limits)
	lent := []json.RawMessage{}
	for _, raw := range h.lent {
		var a struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &a) == nil && may(a.ID) {
			lent = append(lent, raw)
		}
	}
	keep := slices.DeleteFunc(slices.Clone(h.keep), func(id string) bool { return !may(id) })
	keys := slices.DeleteFunc(slices.Clone(h.keys), func(k LentKey) bool { return !may(k.ID) })
	return lent, keep, keys, h.lentRev
}
