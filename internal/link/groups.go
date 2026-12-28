package link

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

var ErrGroupKeys = errors.New("choose existing client key IDs or allow all client keys for the group")

var ErrGroup = errors.New("choose a group name of up to 64 characters and computers that are not in another group")

var ErrGroupChanged = errors.New("the computer group changed or no longer exists. Review the choices and select a group again")

func (h *Home) approvalGroups() []management.ApprovalGroup {
	byName := make(map[string]*management.DeviceGroup)
	for _, d := range h.devices.list {
		if d.Group == "" {
			continue
		}
		g := byName[d.Group]
		if g == nil {
			g = &management.DeviceGroup{Name: d.Group, LimitedTo: d.LimitedTo, ClientKeyIDs: d.ClientKeyIDs}
			byName[d.Group] = g
		}
		g.Devices = append(g.Devices, d.ID)
	}
	var groups []management.ApprovalGroup
	for _, g := range byName {
		slices.Sort(g.Devices)
		data, _ := json.Marshal(g)
		groups = append(groups, management.ApprovalGroup{
			Name: g.Name, Revision: hashOf(string(data)), LimitedTo: g.LimitedTo, ClientKeyIDs: g.ClientKeyIDs,
		})
	}
	slices.SortFunc(groups, func(a, b management.ApprovalGroup) int { return strings.Compare(a.Name, b.Name) })
	return groups
}

func (h *Home) ApproveGroup(id, revision string) (management.Device, error) {
	return h.approve(id, func(d *storedDevice) error {
		for _, g := range h.approvalGroups() {
			if g.Revision == revision {
				d.Group, d.LimitedTo, d.ClientKeyIDs = g.Name, g.LimitedTo, g.ClientKeyIDs
				return nil
			}
		}
		return ErrGroupChanged
	})
}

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
	if group.GroupRevision != nil {
		var current string
		for _, g := range h.approvalGroups() {
			if g.Name == group.Name {
				current = g.Revision
				break
			}
		}
		if current != *group.GroupRevision {
			return result, ErrGroupChanged
		}
	}
	keyIDs := group.ClientKeyIDs
	if keyIDs != nil {
		if group.AllClientKeys {
			return result, ErrGroupKeys
		}
		available := map[string]bool{}
		for _, key := range h.sharedKeys.value.Client {
			available[key.ID] = true
		}
		for _, id := range *keyIDs {
			if !available[id] {
				return result, ErrGroupKeys
			}
			delete(available, id)
		}
	} else if !group.AllClientKeys {
		for _, d := range h.devices.list {
			if d.Group == group.Name {
				keyIDs = d.ClientKeyIDs
				break
			}
		}
	}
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
			if group.AccessRevisions != nil && group.AccessRevisions[d.ID] != d.accessRevision() {
				return result, ErrAccessChanged
			}
			if d.Group != "" && d.Group != group.Name {
				return result, ErrGroup
			}
			if d.Group == "" && d.ClientKeyIDs != nil && group.ClientKeyIDs == nil && !group.AllClientKeys {
				return result, ErrGroupKeys
			}
			list[i].ClientKeyIDs = keyIDs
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
	if len(chosen) > 0 && group.AccessRevisions != nil {
		return result, ErrAccessChanged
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
