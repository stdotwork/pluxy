package link

import (
	"encoding/json"
	"log"
	"slices"

	"github.com/stdotwork/pluxy/management"
)

func gets(limit *[]string, account string) bool {
	return limit == nil || slices.Contains(*limit, account)
}

func (h *Home) OnLimited(f func(s HomeSettings, accounts []string) HomeSettings) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onLimited = f
}

func (h *Home) Limit(device string, accounts *[]string) (management.DeviceLimited, error) {
	if h.devices.broken != nil {
		return management.DeviceLimited{}, h.devices.broken
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	i := h.devices.index(device)
	if i < 0 {
		return management.DeviceLimited{}, ErrNotFound
	}
	if err := h.setLimits(func(d *storedDevice) {
		if d.ID == device {
			d.LimitedTo = accounts
		}
	}); err != nil {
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

func (h *Home) setLimits(change func(*storedDevice)) error {
	devices := slices.Clone(h.devices.list)
	for i := range devices {
		change(&devices[i])
	}
	if err := h.putDevices(devices); err != nil {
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
	if !slices.ContainsFunc(h.devices.list, func(d storedDevice) bool { return d.LimitedTo != nil && gets(d.LimitedTo, id) }) {
		return
	}
	if err := h.setLimits(func(d *storedDevice) {
		if d.LimitedTo != nil && gets(d.LimitedTo, id) {
			left := slices.DeleteFunc(slices.Clone(*d.LimitedTo), func(o string) bool { return o == id })
			d.LimitedTo = &left
		}
	}); err != nil {
		log.Printf("error: link: account %s was removed, but devices limited to chosen accounts still name it: %v", id, err)
	}
}

func (h *Home) LimitOf(device string) (accounts *[]string, linked bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	i := h.devices.index(device)
	if i < 0 {
		return nil, false
	}
	return h.devices.list[i].LimitedTo, true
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

func keysFor(limit *[]string) func(HomeKeys) any {
	return func(k HomeKeys) any {
		if limit != nil {
			k = HomeKeys{Client: unlabelled(k.Client), Quota: unlabelled(k.Quota)}
		}
		return keysOut(k)
	}
}

func unlabelled(keys []HomeKey) []HomeKey {
	out := slices.Clone(keys)
	for i := range out {
		out[i].Label = ""
	}
	return out
}

func (h *Home) lending(limit *[]string) ([]json.RawMessage, []string, []LentKey, uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if limit == nil || h.lent == nil {
		return h.lent, h.keep, h.keys, h.lentRev
	}
	lent := []json.RawMessage{}
	for _, raw := range h.lent {
		var a struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &a) == nil && gets(limit, a.ID) {
			lent = append(lent, raw)
		}
	}
	keep := slices.DeleteFunc(slices.Clone(h.keep), func(id string) bool { return !gets(limit, id) })
	keys := slices.DeleteFunc(slices.Clone(h.keys), func(k LentKey) bool { return !gets(limit, k.ID) })
	return lent, keep, keys, h.lentRev
}
