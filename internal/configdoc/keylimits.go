package configdoc

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"
)

var clientKeyLimits = []string{"client_key_limits"}

var ErrLimitIndirect = errors.New("this key's limits are set through an alias or merge in config.yaml, so they cannot be changed here: edit config.yaml")

func (d *Doc) limitsInEffect() (map[string]any, error) {
	var v struct {
		Limits map[string]any `yaml:"client_key_limits"`
	}
	if err := d.root.Decode(&v); err != nil {
		return nil, errors.Join(ErrInvalid, err)
	}
	return v.Limits, nil
}

func (d *Doc) RemoveClientKeyLimit(id string) {
	d.Delete(append(slices.Clone(clientKeyLimits), id)...)
	if m := d.Get(clientKeyLimits...); m != nil && m.Kind == yaml.MappingNode && len(m.Content) == 0 {
		d.Delete(clientKeyLimits...)
	}
}

func (d *Doc) RemoveClientKeyLimitsOf(hashedKey string) error {
	limits, err := d.limitsInEffect()
	if err != nil {
		return err
	}
	for id, l := range limits {
		if m, ok := l.(map[string]any); ok && m["hashed_key"] == hashedKey {
			d.RemoveClientKeyLimit(id)
		}
	}
	return nil
}

func (d *Doc) SetClientKeyLimit(id string, limit json.RawMessage) error {
	want, err := jsonNode(limit)
	if err != nil {
		return err
	}
	if m := d.Get(clientKeyLimits...); m != nil && m.Kind == yaml.AliasNode {
		return ErrLimitIndirect
	}
	d.RemoveClientKeyLimit(id)
	left, err := d.limitsInEffect()
	if err != nil {
		return err
	}
	if _, inherited := left[id]; inherited {
		return ErrLimitIndirect
	}
	if want.Kind != yaml.MappingNode || len(want.Content) == 0 {
		return nil
	}
	return d.Set(want, append(slices.Clone(clientKeyLimits), id)...)
}

func (d *Doc) copyClientKeyLimits(limits map[string]any) error {
	ids := make([]string, 0, len(limits))
	for id := range limits {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		raw, err := json.Marshal(limits[id])
		if err != nil {
			return err
		}
		if err := d.SetClientKeyLimit(id, raw); err != nil {
			return err
		}
	}
	after, err := d.limitsInEffect()
	if err != nil {
		return err
	}
	if len(limits) > 0 && !reflect.DeepEqual(after, limits) {
		return ErrLimitIndirect
	}
	return nil
}
