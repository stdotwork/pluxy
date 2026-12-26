package configdoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/stdotwork/pluxy/internal/toolenv"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/payload"
)

func (d *Doc) place(jsonPath, v8, old string) []string {
	switch {
	case !d.YAML:
		return strings.Split(jsonPath, ".")
	case old != "" && d.Get(strings.Split(v8, ".")...) == nil && d.Get(strings.Split(old, ".")...) != nil:
		return strings.Split(old, ".")
	default:
		return strings.Split(v8, ".")
	}
}

func (d *Doc) clientKeys() []string {
	if d.YAML && d.Get("access", "api-keys") == nil {
		if n := d.Get("api-keys"); n != nil && n.Kind == yaml.SequenceNode {
			return []string{"api-keys"}
		}
	}
	return d.place("client_keys", "access.api-keys", "")
}

func (d *Doc) ClientKeys() ([]string, error) { return d.keysAt(d.clientKeys()) }

func (d *Doc) AddClientKey(key string) error { return d.addKeyAt(d.clientKeys(), key) }

func (d *Doc) RemoveClientKeys(drop func(key string) bool) (int, error) {
	return d.removeKeysAt(d.clientKeys(), drop)
}

var quotaKeys = []string{"quota_keys"}

func (d *Doc) QuotaKeys() ([]string, error) { return d.keysAt(quotaKeys) }

func (d *Doc) AddQuotaKey(key string) error { return d.addKeyAt(quotaKeys, key) }

func (d *Doc) RemoveQuotaKeys(drop func(key string) bool) (int, error) {
	return d.removeListedKeys(quotaKeys, drop)
}

var agentKeys = []string{"agent_keys"}

func (d *Doc) AgentKeys() ([]string, error) { return d.keysAt(agentKeys) }

func (d *Doc) AddAgentKey(key string) error { return d.addKeyAt(agentKeys, key) }

func (d *Doc) RemoveAgentKeys(drop func(key string) bool) (int, error) {
	return d.removeListedKeys(agentKeys, drop)
}

func (d *Doc) removeListedKeys(path []string, drop func(key string) bool) (int, error) {
	left, err := d.removeKeysAt(path, drop)
	if err == nil && left == 0 && d.Get(path...) != nil {
		d.Delete(path...)
	}
	return left, err
}

func (d *Doc) keysAt(path []string) ([]string, error) {
	n := d.Get(path...)
	if isNull(n) {
		return nil, nil
	}
	if n.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%w: %s is not a list", ErrInvalid, strings.Join(path, "."))
	}
	var keys []string
	for _, c := range n.Content {
		if c.Kind == yaml.AliasNode && c.Alias != nil {
			c = c.Alias
		}
		if c.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("%w: %s holds something other than keys", ErrInvalid, strings.Join(path, "."))
		}
		keys = append(keys, c.Value)
	}
	return keys, nil
}

func (d *Doc) addKeyAt(path []string, key string) error {
	n := d.Get(path...)
	if isNull(n) {
		return d.Set(&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{String(key)}}, path...)
	}
	if _, err := d.keysAt(path); err != nil {
		return err
	}
	k := String(key)
	if len(n.Content) > 0 {
		k.Style = n.Content[len(n.Content)-1].Style &^ yaml.TaggedStyle
	}
	n.Content = append(n.Content, k)
	d.edited = true
	return nil
}

func (d *Doc) removeKeysAt(path []string, drop func(key string) bool) (int, error) {
	if _, err := d.keysAt(path); err != nil {
		return 0, err
	}
	n := d.Get(path...)
	if isNull(n) {
		return 0, nil
	}
	kept := slices.DeleteFunc(slices.Clone(n.Content), func(c *yaml.Node) bool {
		if c.Kind == yaml.AliasNode && c.Alias != nil {
			return drop(c.Alias.Value)
		}
		return drop(c.Value)
	})
	if len(kept) != len(n.Content) {
		n.Content = kept
		d.edited = true
	}
	return len(kept), nil
}

var clientKeyLabels = []string{"client_key_labels"}

var ErrLabelIndirect = errors.New("this key's label is set through an alias or merge in config.yaml, so it cannot be changed here: edit config.yaml")

func (d *Doc) labelsInEffect() (map[string]string, error) {
	var v struct {
		Labels map[string]string `yaml:"client_key_labels"`
	}
	if err := d.root.Decode(&v); err != nil {
		return nil, fmt.Errorf("%w: client_key_labels: %v", ErrInvalid, err)
	}
	return v.Labels, nil
}

func (d *Doc) ForgetClientKey(id string) {
	d.RemoveClientKeyLabel(id)
	d.RemoveClientKeyLimit(id)
}

func (d *Doc) RemoveClientKeyLabel(id string) {
	d.Delete(append(slices.Clone(clientKeyLabels), id)...)
	if m := d.Get(clientKeyLabels...); m != nil && m.Kind == yaml.MappingNode && len(m.Content) == 0 {
		d.Delete(clientKeyLabels...)
	}
}

func (d *Doc) SetClientKeyLabel(id, label string) error {
	labels := d.Get(clientKeyLabels...)
	if labels != nil && labels.Kind == yaml.AliasNode {
		return ErrLabelIndirect
	}
	before, err := d.labelsInEffect()
	if err != nil {
		return err
	}
	if own := child(labels, id); (own != nil && own.Kind == yaml.AliasNode) || (own == nil && before[id] != "") {
		return ErrLabelIndirect
	}
	if label != "" {
		if err := d.Set(String(label), append(slices.Clone(clientKeyLabels), id)...); err != nil {
			return err
		}
	} else {
		d.RemoveClientKeyLabel(id)
	}
	want := maps.Clone(before)
	if label == "" {
		delete(want, id)
	} else {
		if want == nil {
			want = map[string]string{}
		}
		want[id] = label
	}
	b, err := d.encode()
	if err != nil {
		return err
	}
	written, err := Parse(b, d.YAML)
	if err != nil {
		return ErrLabelIndirect
	}
	after, err := written.labelsInEffect()
	if err != nil {
		return err
	}
	if !maps.Equal(after, want) {
		return ErrLabelIndirect
	}
	return nil
}

func (d *Doc) SetManagementKey(key string) error {
	path := d.place("management_key", "management.secret-key", "remote-management.secret-key")
	if b, ok := d.replaceString(d.Get(path...), key); ok {
		if written, err := Parse(b, d.YAML); err == nil {
			if n := written.Get(path...); n != nil && n.Kind == yaml.ScalarNode && n.Value == key {
				*d = *written
				return nil
			}
		}
	}
	return d.Set(String(key), path...)
}

func (d *Doc) replaceString(n *yaml.Node, value string) ([]byte, bool) {
	if d.edited || n == nil || n.Kind != yaml.ScalarNode {
		return nil, false
	}
	text := jsonString(value)
	switch {
	case !d.YAML || n.Style == yaml.DoubleQuotedStyle:
	case n.Style == yaml.SingleQuotedStyle && !strings.Contains(value, "'"):
		text = "'" + value + "'"
	case n.Style == 0 && plain(value):
		text = value
	case n.Style != 0 && n.Style != yaml.SingleQuotedStyle:
		return nil, false
	}
	return d.replace(map[*yaml.Node]string{n: text})
}

func (d *Doc) applyPrices(raw json.RawMessage) error {
	if d.YAML {
		return fmt.Errorf("%w: a config.yaml has no key for models.prices; only pluxy's JSON config can hold it", ErrYAMLConflict)
	}
	if err := usage.CheckPriceEntries(raw); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var prices map[string]usage.Rates
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&prices); err != nil {
		return fmt.Errorf("%w: models.prices: %v", ErrInvalid, err)
	}
	if err := usage.CheckPrices(prices); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if len(prices) == 0 {
		d.Delete("models", "prices")
		return nil
	}
	b, err := json.Marshal(prices)
	if err != nil {
		return fmt.Errorf("%w: models.prices: %v", ErrInvalid, err)
	}
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil || n.Kind != yaml.DocumentNode || len(n.Content) != 1 {
		return fmt.Errorf("%w: models.prices: %v", ErrInvalid, err)
	}
	blockStyle(n.Content[0])
	return d.Set(n.Content[0], "models", "prices")
}

func (d *Doc) applyToolsEnv(raw json.RawMessage) error {
	if d.YAML {
		return fmt.Errorf("%w: a config.yaml has no key for tools.env; only pluxy's JSON config can hold it", ErrYAMLConflict)
	}
	var env map[string]string
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		return fmt.Errorf("%w: tools.env takes an object of variable names and values: %v", ErrInvalid, err)
	}
	for name, value := range env {
		if err := toolenv.Check(name, value); err != nil {
			return fmt.Errorf("%w: tools.env: %v", ErrInvalid, err)
		}
		env[name] = strings.TrimSpace(value)
	}
	if len(env) == 0 {
		d.Delete("tools", "env")
		if t := d.Get("tools"); t != nil && t.Kind == yaml.MappingNode && len(t.Content) == 0 {
			d.Delete("tools")
		}
		return nil
	}
	b, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("%w: tools.env: %v", ErrInvalid, err)
	}
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil || n.Kind != yaml.DocumentNode || len(n.Content) != 1 {
		return fmt.Errorf("%w: tools.env: %v", ErrInvalid, err)
	}
	blockStyle(n.Content[0])
	return d.Set(n.Content[0], "tools", "env")
}

func (d *Doc) pruneEmptyExtension(id string) {
	if ext := d.Get("extensions", id); ext != nil && ext.Kind == yaml.MappingNode && len(ext.Content) == 0 {
		d.Delete("extensions", id)
	}
	if exts := d.Get("extensions"); exts != nil && exts.Kind == yaml.MappingNode && len(exts.Content) == 0 {
		d.Delete("extensions")
	}
}

func CheckListen(s string) (host string, port uint16, err error) {
	s = strings.TrimSpace(s)
	host, portText, err := net.SplitHostPort(s)
	if err != nil {
		return "", 0, fmt.Errorf("%w: listen %q must be an address and a port, such as 127.0.0.1:7589 or 0.0.0.0:7589", ErrInvalid, s)
	}
	n, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return "", 0, fmt.Errorf("%w: listen %q: the port must be a number from 0 to 65535", ErrInvalid, s)
	}
	return host, uint16(n), nil
}

func (d *Doc) applyListen(s string) error {
	host, port, err := CheckListen(s)
	if err != nil {
		return err
	}
	s = strings.TrimSpace(s)
	if !d.YAML {
		return d.Set(String(s), "listen")
	}
	if err := d.Set(String(host), d.place("", "server.host", "host")...); err != nil {
		return err
	}
	return d.Set(Int(int64(port)), d.place("", "server.port", "port")...)
}

func (d *Doc) applyPayload(raw json.RawMessage) error {
	var r *payload.Rules
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&r); err != nil {
		return fmt.Errorf("%w: payload: %v", ErrInvalid, err)
	}
	if err := payload.Validate(r); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if r == nil || (len(r.Default) == 0 && len(r.DefaultRaw) == 0 && len(r.Override) == 0 && len(r.OverrideRaw) == 0 && len(r.Filter) == 0) {
		if d.YAML {
			d.Delete("requests", "payload")
			d.Delete("payload")
		} else {
			d.Delete("payload")
		}
		return nil
	}
	b, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("%w: payload: %v", ErrInvalid, err)
	}
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil || n.Kind != yaml.DocumentNode || len(n.Content) != 1 {
		return fmt.Errorf("%w: payload: %v", ErrInvalid, err)
	}
	blockStyle(n.Content[0])
	return d.Set(n.Content[0], d.place("payload", "requests.payload", "payload")...)
}

func blockStyle(n *yaml.Node) {
	n.Style = 0
	for _, c := range n.Content {
		blockStyle(c)
	}
}
