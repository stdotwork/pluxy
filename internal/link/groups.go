package link

import (
	"errors"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

var ErrGroup = errors.New("choose a group name of up to 64 characters and computers that are not in another group")

func (h *Home) SetGroup(group management.DeviceGroup) (management.GroupResult, error) {
	var result management.GroupResult
	if h.devices.broken != nil {
		return result, h.devices.broken
	}
	if group.Name == "" || clean(group.Name) != group.Name || group.Devices == nil {
		return result, ErrGroup
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	chosen := map[string]bool{}
	for _, id := range group.Devices {
		chosen[id] = true
	}
	changed := []int{}
	list := slices.Clone(h.devices.list)
	for i, d := range list {
		if d.Group != group.Name && strings.EqualFold(d.Group, group.Name) {
			return result, ErrGroup
		}
		if chosen[d.ID] {
			if d.Group != "" && d.Group != group.Name {
				return result, ErrGroup
			}
			list[i].Group = group.Name
			list[i].LimitedTo = group.LimitedTo
			delete(chosen, d.ID)
		} else if d.Group == group.Name {
			list[i].Group = ""
		} else {
			continue
		}
		changed = append(changed, i)
	}
	if len(chosen) > 0 || len(changed) == 0 {
		return result, ErrNotFound
	}
	if err := h.saveLimits(list, h.devices.codes); err != nil {
		return result, err
	}
	for _, i := range changed {
		d := list[i]
		taken := slices.DeleteFunc(slices.Clone(d.Keys), func(k LentKey) bool { return gets(d.LimitedTo, k.ID) })
		result.Changed = append(result.Changed, management.DeviceLimited{Device: h.view(d), Keys: stillWorking(taken, h.keys, h.now())})
	}
	return result, nil
}
