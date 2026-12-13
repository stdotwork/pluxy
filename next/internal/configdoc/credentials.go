package configdoc

import (
	"slices"

	"gopkg.in/yaml.v3"
)

func (d *Doc) managementKeyPath() []string {
	return d.place("management_key", "management.secret-key", "remote-management.secret-key")
}

func (d *Doc) DropCredentials() {
	keys, management := d.clientKeys(), d.managementKeyPath()
	d.Delete(keys...)
	d.Delete(clientKeyLabels...)
	d.Delete(management...)
}

func (d *Doc) CopyCredentials(from *Doc) error {
	keys, err := from.ClientKeys()
	if err != nil {
		return err
	}
	labels, err := from.labelsInEffect()
	if err != nil {
		return err
	}
	var management *yaml.Node
	if n := from.Get(from.managementKeyPath()...); n != nil && n.Kind == yaml.ScalarNode {
		management = String(n.Value)
	}
	keyPath, managementPath := d.clientKeys(), d.managementKeyPath()
	d.DropCredentials()
	if len(keys) > 0 {
		list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, k := range keys {
			list.Content = append(list.Content, String(k))
		}
		if err := d.Set(list, keyPath...); err != nil {
			return err
		}
	}
	ids := make([]string, 0, len(labels))
	for id := range labels {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if err := d.Set(String(labels[id]), append(slices.Clone(clientKeyLabels), id)...); err != nil {
			return err
		}
	}
	if management != nil {
		return d.Set(management, managementPath...)
	}
	return nil
}
