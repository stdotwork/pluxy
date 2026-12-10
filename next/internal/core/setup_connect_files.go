package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

type errNotOurs struct{ why string }

func (e *errNotOurs) Error() string { return e.why }

func refuseFile(format string, a ...any) error { return &errNotOurs{fmt.Sprintf(format, a...)} }

type jsonField struct {
	key string
	val json.RawMessage
}

type jsonObj []jsonField

func parseJSONObj(b []byte) (jsonObj, error) {
	if bytes.HasPrefix(b, []byte(utf8BOM)) {
		return nil, errors.New("it starts with a byte-order mark")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	t, err := dec.Token()
	if err != nil || t != json.Delim('{') {
		return nil, errors.New("it is not a JSON object")
	}
	var o jsonObj
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, errors.New("it is not valid JSON")
		}
		k, _ := t.(string)
		if _, dup := o.get(k); dup {
			return nil, fmt.Errorf("it names %q twice", k)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, errors.New("it is not valid JSON")
		}
		o = append(o, jsonField{k, v})
	}
	if _, err := dec.Token(); err != nil {
		return nil, errors.New("it is not valid JSON")
	}
	if _, err := dec.Token(); err == nil || dec.More() {
		return nil, errors.New("it has text after the JSON object")
	}
	if !json.Valid(b) {
		return nil, errors.New("it is not valid JSON")
	}
	return o, nil
}

func (o jsonObj) get(k string) (json.RawMessage, bool) {
	for _, f := range o {
		if f.key == k {
			return f.val, true
		}
	}
	return nil, false
}

func (o jsonObj) sub(k string) (jsonObj, bool, error) {
	v, ok := o.get(k)
	if !ok {
		return nil, false, nil
	}
	if !isJSONObject(v) {
		return nil, true, errNotObject
	}
	s, err := parseJSONObj(v)
	return s, true, err
}

var errNotObject = errors.New("not an object")

func isJSONObject(v json.RawMessage) bool {
	t := bytes.TrimLeft(v, " \t\r\n")
	return len(t) > 0 && t[0] == '{'
}

func claudeSettings(b []byte) (jsonObj, error) {
	if blank(b) {
		return jsonObj{}, nil
	}
	root, err := parseJSONObj(b)
	if err != nil {
		return nil, refuseFile("pluxy does not change ~/.claude/settings.json: %v", err)
	}
	if v, ok := root.get("$schema"); ok {
		var s string
		if json.Unmarshal(v, &s) != nil || s != claudeCodeSchema {
			return nil, refuseFile("pluxy does not change ~/.claude/settings.json: it names another schema than Claude Code's")
		}
	}
	env, _, err := root.sub("env")
	if err != nil {
		return nil, refuseFile("pluxy does not change ~/.claude/settings.json: its env is not an object of strings")
	}
	for _, f := range env {
		var s string
		if json.Unmarshal(f.val, &s) != nil {
			return nil, refuseFile("pluxy does not change ~/.claude/settings.json: its env is not an object of strings")
		}
	}
	return root, nil
}

func claudeToken(b []byte) string {
	root, err := claudeSettings(b)
	if err != nil {
		return ""
	}
	env, _, _ := root.sub("env")
	v, ok := env.get("ANTHROPIC_AUTH_TOKEN")
	if !ok {
		return ""
	}
	var s string
	_ = json.Unmarshal(v, &s)
	return s
}

func codexToken(b []byte) string { return parseCodexConfigTOML(b).bearerToken }
