package corpus

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

type Case struct {
	Description   string                     `json:"description"`
	Source        []string                   `json:"source,omitempty"`
	Client        ClientRequest              `json:"client"`
	Then          []ClientRequest            `json:"then,omitempty"`
	OldClient     *ClientRequest             `json:"old_client,omitempty"`
	OldClientMore []ClientRequest            `json:"old_client_more,omitempty"`
	AccountModels []string                   `json:"account_models,omitempty"`
	Accounts      int                        `json:"accounts,omitempty"`
	LabelAccounts bool                       `json:"label_accounts,omitempty"`
	NewCoreConfig map[string]json.RawMessage `json:"new_core_config,omitempty"`
	Upstream      []Reply                    `json:"upstream,omitempty"`
	Volatile      []string                   `json:"volatile,omitempty"`
	Unordered     []string                   `json:"unordered,omitempty"`
	OldCore       *CoreOverride              `json:"old_core,omitempty"`
	NewCore       *CoreOverride              `json:"new_core,omitempty"`
	Exceptions    []Exception                `json:"exceptions,omitempty"`
	Recorded      json.RawMessage            `json:"recorded_old_core,omitempty"`

	Name     string `json:"-"`
	Format   string `json:"-"`
	Provider string `json:"-"`
	Path     string `json:"-"`
}

type ClientRequest struct {
	Method    string            `json:"method,omitempty"`
	Path      string            `json:"path"`
	Headers   map[string]string `json:"headers,omitempty"`
	Auth      string            `json:"auth,omitempty"`
	Body      json.RawMessage   `json:"body,omitempty"`
	BodyText  *string           `json:"body_text,omitempty"`
	WebSocket []ClientStep      `json:"websocket,omitempty"`
}

type ClientStep struct {
	Send      json.RawMessage `json:"send,omitempty"`
	SendText  *string         `json:"send_text,omitempty"`
	Read      string          `json:"read,omitempty"`
	AwaitDrop *int            `json:"await_drop,omitempty"`
	Close     int             `json:"close,omitempty"`
	Drop      bool            `json:"drop,omitempty"`
}

type CoreOverride struct {
	Config   map[string]any   `json:"config,omitempty"`
	Account  map[string]any   `json:"account,omitempty"`
	Accounts []map[string]any `json:"accounts,omitempty"`
}

func Merge(base, over map[string]any) map[string]any {
	if base == nil {
		base = map[string]any{}
	}
	for k, v := range over {
		switch v := v.(type) {
		case nil:
			delete(base, k)
		case map[string]any:
			cur, _ := base[k].(map[string]any)
			base[k] = Merge(cur, v)
		default:
			base[k] = v
		}
	}
	return base
}

type Reply struct {
	Status    int               `json:"status,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Body      json.RawMessage   `json:"body,omitempty"`
	BodyText  *string           `json:"body_text,omitempty"`
	SSE       []SSEEvent        `json:"sse,omitempty"`
	Connect   []ConnectFrame    `json:"connect,omitempty"`
	Abort     bool              `json:"abort,omitempty"`
	Hold      bool              `json:"hold,omitempty"`
	WebSocket []UpstreamStep    `json:"websocket,omitempty"`
}

type UpstreamStep struct {
	Receive bool            `json:"receive,omitempty"`
	Send    json.RawMessage `json:"send,omitempty"`
	Close   *CloseFrame     `json:"close,omitempty"`
	Drop    bool            `json:"drop,omitempty"`
}

type CloseFrame struct {
	Code   int    `json:"code"`
	Reason string `json:"reason,omitempty"`
}

type SSEEvent struct {
	Event   string          `json:"event,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	Comment *string         `json:"comment,omitempty"`
	Raw     *string         `json:"raw,omitempty"`
}

type Exception struct {
	Path   string          `json:"path"`
	Kind   string          `json:"kind"`
	Reason string          `json:"reason"`
	Want   json.RawMessage `json:"want,omitempty"`
	Absent bool            `json:"absent,omitempty"`
	Sent   bool            `json:"sent,omitempty"`

	Provider string `json:"-"`
}

const (
	KindIntended = "intended"
	KindGap      = "gap"
)

type Global struct {
	Description string                  `json:"description,omitempty"`
	Volatile    []string                `json:"volatile,omitempty"`
	Exceptions  []Exception             `json:"exceptions,omitempty"`
	Providers   map[string]ProviderOnly `json:"providers,omitempty"`
}

type ProviderOnly struct {
	Description string      `json:"description,omitempty"`
	Exceptions  []Exception `json:"exceptions"`
}

func LoadGlobal(dir string) (*Global, error) {
	b, err := os.ReadFile(filepath.Join(dir, "corpus.json"))
	if err != nil {
		return nil, err
	}
	var g Global
	if err := strictUnmarshal(b, &g); err != nil {
		return nil, fmt.Errorf("corpus.json: %w", err)
	}
	for i, e := range g.Exceptions {
		if err := e.validate(); err != nil {
			return nil, fmt.Errorf("corpus.json: exceptions[%d]: %w", i, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(g.Providers)) {
		if len(g.Providers[name].Exceptions) == 0 {
			return nil, fmt.Errorf("corpus.json: providers.%s lists no exceptions", name)
		}
		for i, e := range g.Providers[name].Exceptions {
			if err := e.validate(); err != nil {
				return nil, fmt.Errorf("corpus.json: providers.%s.exceptions[%d]: %w", name, i, err)
			}
			e.Provider = name
			g.Exceptions = append(g.Exceptions, e)
		}
	}
	return &g, nil
}

func LoadCases(dir string) ([]*Case, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*", "*", "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []*Case
	for _, p := range paths {
		c, err := LoadCase(p)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func LoadCase(path string) (*Case, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Case
	if err := strictUnmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.Path = path
	c.Name = strings.TrimSuffix(filepath.Base(path), ".json")
	c.Provider = filepath.Base(filepath.Dir(path))
	c.Format = filepath.Base(filepath.Dir(filepath.Dir(path)))
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func (c *Case) validate() error {
	if c.Description == "" {
		return fmt.Errorf("description is required")
	}
	if c.Client.Path == "" {
		return fmt.Errorf("client.path is required")
	}
	if c.Accounts < 0 {
		return fmt.Errorf("accounts must not be negative")
	}
	if len(c.Client.Body) > 0 && c.Client.BodyText != nil {
		return fmt.Errorf("client: set body or body_text, not both")
	}
	if len(c.Client.WebSocket) > 0 && (len(c.Client.Body) > 0 || c.Client.BodyText != nil) {
		return fmt.Errorf("client: a websocket script has no body")
	}
	for i, t := range c.Then {
		switch {
		case t.Path == "":
			return fmt.Errorf("then[%d].path is required", i)
		case len(t.WebSocket) > 0:
			return fmt.Errorf("then[%d]: only the first request may be a websocket", i)
		case len(t.Body) > 0 && t.BodyText != nil:
			return fmt.Errorf("then[%d]: set body or body_text, not both", i)
		}
	}
	for i, s := range c.Client.WebSocket {
		if n := count(len(s.Send) > 0, s.SendText != nil, s.Read != "", s.AwaitDrop != nil, s.Close != 0, s.Drop); n != 1 {
			return fmt.Errorf("client.websocket[%d]: set exactly one of send, send_text, read, await_drop, close or drop", i)
		}
	}
	for i, r := range c.Upstream {
		for j, s := range r.WebSocket {
			if n := count(s.Receive, len(s.Send) > 0, s.Close != nil, s.Drop); n != 1 {
				return fmt.Errorf("upstream[%d].websocket[%d]: set exactly one of receive, send, close or drop", i, j)
			}
		}
		if len(r.WebSocket) > 0 && (r.Status != 0 || len(r.Body) > 0 || r.BodyText != nil || len(r.SSE) > 0 || len(r.Connect) > 0 || r.Abort || r.Hold) {
			return fmt.Errorf("upstream[%d]: a websocket reply has no status, body or sse", i)
		}
		n := 0
		if len(r.Body) > 0 {
			n++
		}
		if r.BodyText != nil {
			n++
		}
		if len(r.SSE) > 0 {
			n++
		}
		if len(r.Connect) > 0 {
			n++
			if _, err := encodeConnect(r.Connect); err != nil {
				return fmt.Errorf("upstream[%d]: %w", i, err)
			}
		}
		if n > 1 {
			return fmt.Errorf("upstream[%d]: set one of body, body_text, sse or connect", i)
		}
	}
	for i, e := range c.Exceptions {
		if err := e.validate(); err != nil {
			return fmt.Errorf("exceptions[%d]: %w", i, err)
		}
	}
	for _, p := range c.Volatile {
		if _, err := parsePath(p); err != nil {
			return fmt.Errorf("volatile %q: %w", p, err)
		}
	}
	return nil
}

func (c *Case) UsesManagement() bool {
	for _, r := range append([]ClientRequest{c.Client}, c.Then...) {
		if r.Auth == AuthManagementKey {
			return true
		}
	}
	return false
}

const AuthManagementKey = "management-key"

func count(conds ...bool) int {
	n := 0
	for _, c := range conds {
		if c {
			n++
		}
	}
	return n
}

func (e Exception) validate() error {
	if _, err := parsePath(e.Path); err != nil {
		return fmt.Errorf("path %q: %w", e.Path, err)
	}
	if e.Kind != KindIntended && e.Kind != KindGap {
		return fmt.Errorf("kind must be %q or %q, got %q", KindIntended, KindGap, e.Kind)
	}
	if strings.TrimSpace(e.Reason) == "" {
		return fmt.Errorf("reason is required")
	}
	if n := count(len(e.Want) > 0, e.Absent, e.Sent); n > 1 {
		return fmt.Errorf("set one of want, absent or sent")
	}
	if len(e.Want) > 0 {
		if _, err := decodeValue(e.Want); err != nil {
			return fmt.Errorf("want: %w", err)
		}
	}
	return nil
}

func strictUnmarshal(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func FormatJSON(b []byte) ([]byte, error) {
	n, err := parseOrdered(b)
	if err != nil {
		return nil, err
	}
	return n.format(), nil
}

const lineWidth = 100

type node struct {
	keys      []string
	fields    map[string]*node
	items     []*node
	array     bool
	scalar    json.RawMessage
	eventList bool
}

func parseOrdered(b []byte) (*node, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	n, err := parseNode(dec)
	if err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("trailing data after JSON value")
	}
	return n, nil
}

func parseNode(dec *json.Decoder) (*node, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t {
	case json.Delim('{'):
		n := &node{keys: []string{}, fields: map[string]*node{}}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k := kt.(string)
			v, err := parseNode(dec)
			if err != nil {
				return nil, err
			}
			n.set(k, v)
		}
		_, err := dec.Token()
		return n, err
	case json.Delim('['):
		n := &node{array: true}
		for dec.More() {
			v, err := parseNode(dec)
			if err != nil {
				return nil, err
			}
			n.items = append(n.items, v)
		}
		_, err := dec.Token()
		return n, err
	}
	return &node{scalar: marshalPlain(t)}, nil
}

func (n *node) set(k string, v *node) {
	if _, ok := n.fields[k]; !ok {
		n.keys = append(n.keys, k)
	}
	n.fields[k] = v
}

func (n *node) compact(buf *bytes.Buffer) {
	switch {
	case n.keys != nil:
		buf.WriteByte('{')
		for i, k := range n.keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb := marshalPlain(k)
			buf.Write(kb)
			buf.WriteByte(':')
			n.fields[k].compact(buf)
		}
		buf.WriteByte('}')
	case n.array:
		buf.WriteByte('[')
		for i, v := range n.items {
			if i > 0 {
				buf.WriteByte(',')
			}
			v.compact(buf)
		}
		buf.WriteByte(']')
	default:
		buf.Write(n.scalar)
	}
}

func (n *node) format() []byte {
	var buf bytes.Buffer
	n.write(&buf, "", 0, false)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func (n *node) write(buf *bytes.Buffer, indent string, used int, oneLine bool) {
	var c bytes.Buffer
	n.compact(&c)
	if oneLine || (n.keys == nil && !n.array) || used+c.Len() <= lineWidth || (len(n.keys) == 0 && len(n.items) == 0) {
		buf.Write(c.Bytes())
		return
	}
	inner := indent + "  "
	if n.array {
		buf.WriteString("[\n")
		for i, v := range n.items {
			buf.WriteString(inner)
			v.write(buf, inner, len(inner), n.eventList)
			if i < len(n.items)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "]")
		return
	}
	buf.WriteString("{\n")
	for i, k := range n.keys {
		kb := marshalPlain(k)
		buf.WriteString(inner)
		buf.Write(kb)
		buf.WriteString(": ")
		v := n.fields[k]
		v.eventList = v.array && (k == "sse" || k == "events")
		v.write(buf, inner, len(inner)+len(kb)+2, false)
		if i < len(n.keys)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	buf.WriteString(indent + "}")
}

func marshalPlain(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}
