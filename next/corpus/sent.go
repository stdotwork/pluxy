package corpus

import "reflect"

func (s Scope) sentMatches(anchor []segment, got Observation, gotV any) bool {
	if s.Sent == nil {
		return false
	}
	candidates, ok := s.Sent(anchor, got)
	if !ok {
		return false
	}
	for _, c := range candidates {
		if reflect.DeepEqual(c, gotV) {
			return true
		}
	}
	return false
}

func (c *Case) ScopeOf() Scope {
	return Scope{Provider: c.Provider, Sent: c.sentValues}
}

func (c *Case) sentValues(anchor []segment, got Observation) ([]any, bool) {
	if len(anchor) < 3 || anchor[0].key != "upstream" || anchor[0].index != -1 || anchor[1].index < 0 {
		return nil, false
	}
	var rest []segment
	var bodies []any
	switch {
	case anchor[2].index == -1 && anchor[2].key == "body":
		rest = anchor[3:]
		if bodies = c.requestBodies(); len(bodies) == 0 {
			bodies = c.requestFrames()
		}
		if ups, _ := got["upstream"].([]any); len(ups) == len(bodies) {
			bodies = bodies[anchor[1].index : anchor[1].index+1]
		}
	case len(anchor) >= 5 && anchor[2].key == "websocket" && anchor[3].key == "messages" && anchor[4].index >= 0:
		rest = anchor[5:]
		if bodies = c.requestFrames(); len(bodies) == 0 {
			bodies = c.requestBodies()
		}
	default:
		return nil, false
	}
	if len(bodies) == 0 {
		return nil, false
	}
	out := make([]any, len(bodies))
	for i, b := range bodies {
		out[i] = lookupIn(b, rest)
	}
	return out, true
}

func lookupIn(v any, segs []segment) any {
	if len(segs) == 0 {
		return v
	}
	m, ok := v.(map[string]any)
	if !ok {
		return missing
	}
	return lookupSegs(Observation(m), segs)
}

func (c *Case) requestBodies() []any {
	var out []any
	for _, r := range append([]ClientRequest{c.Client}, c.Then...) {
		if len(r.Body) == 0 {
			return nil
		}
		v, err := decodeValue(r.Body)
		if err != nil {
			return nil
		}
		out = append(out, v)
	}
	return out
}

func (c *Case) requestFrames() []any {
	var out []any
	for _, s := range c.Client.WebSocket {
		if len(s.Send) == 0 {
			continue
		}
		v, err := decodeValue(s.Send)
		if err != nil {
			return nil
		}
		out = append(out, v)
	}
	return out
}
