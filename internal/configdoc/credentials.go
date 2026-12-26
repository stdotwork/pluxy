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
	d.Delete(clientKeyLimits...)
	d.Delete(management...)
	d.Delete(agentKeys...)
	d.Delete("agent_pause")
	d.Delete(quotaKeys...)
}

func (d *Doc) CopyCredentials(from *Doc) error {
	keys, err := from.ClientKeys()
	if err != nil {
		return err
	}
	agents, err := from.AgentKeys()
	if err != nil {
		return err
	}
	quotas, err := from.QuotaKeys()
	if err != nil {
		return err
	}
	labels, err := from.labelsInEffect()
	if err != nil {
		return err
	}
	limits, err := from.limitsInEffect()
	if err != nil {
		return err
	}
	var management *yaml.Node
	if n := from.Get(from.managementKeyPath()...); n != nil && n.Kind == yaml.ScalarNode {
		management = String(n.Value)
	}
	keyPath, managementPath := d.clientKeys(), d.managementKeyPath()
	d.DropCredentials()
	if pauses := from.Get("agent_pause"); pauses != nil {
		if err := d.Set(pauses, "agent_pause"); err != nil {
			return err
		}
	}
	for _, list := range []struct {
		path []string
		keys []string
	}{{keyPath, keys}, {agentKeys, agents}, {quotaKeys, quotas}} {
		if len(list.keys) == 0 {
			continue
		}
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, k := range list.keys {
			n.Content = append(n.Content, String(k))
		}
		if err := d.Set(n, list.path...); err != nil {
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
	if err := d.copyClientKeyLimits(limits); err != nil {
		return err
	}
	if management != nil {
		return d.Set(management, managementPath...)
	}
	return nil
}
