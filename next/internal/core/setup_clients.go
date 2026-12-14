package core

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/toolenv"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	stateNotConfigured = management.ClientStateNotConfigured
	stateConfigured    = management.ClientStateConfigured
	stateNeedsUpdate   = management.ClientStateNeedsUpdate
	stateRefused       = management.ClientStateRefused
	stateUnchecked     = management.ClientStateUnchecked
)

var errNoFile = errors.New("no file")

func readClientFile(path string) ([]byte, error) {
	f, err := openClientFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNoFile
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}
	b, err := bounded.ReadAll(f, maxClientConfig)
	if errors.Is(err, bounded.ErrTooLarge) {
		err = fmt.Errorf("%s is larger than %d bytes", path, maxClientConfig)
	}
	return b, err
}

func blank(b []byte) bool { return len(bytes.TrimLeft(b, " \t\r\n")) == 0 }

const utf8BOM = "\xEF\xBB\xBF"

func jsonObject(b []byte) (map[string]any, bool) {
	var m map[string]any
	if bytes.HasPrefix(b, []byte(utf8BOM)) || json.Unmarshal(b, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

func objectOrAbsent(m map[string]any, k string) (map[string]any, bool) {
	v, ok := m[k]
	if !ok {
		return nil, true
	}
	o, ok := v.(map[string]any)
	return o, ok
}

func stringOrAbsent(m map[string]any, k string) bool {
	v, ok := m[k]
	if !ok {
		return true
	}
	_, ok = v.(string)
	return ok
}

func inspectOpenCode(env toolenv.Env, home, coreURL string) (string, string) {
	dir, err := toolenv.Folder("opencode", env, home, runtime.GOOS)
	if err != nil {
		return displayPath("~/.config/opencode/opencode.jsonc"), stateRefused
	}
	name := "opencode.jsonc"
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		if _, err := os.Stat(filepath.Join(dir, "opencode.json")); err == nil {
			name = "opencode.json"
		}
	}
	display := homePath(home, filepath.Join(dir, name))
	b, err := readClientFile(filepath.Join(dir, name))
	switch {
	case errors.Is(err, errNoFile):
		return display, stateNotConfigured
	case err != nil || bytes.HasPrefix(b, []byte(utf8BOM)) || !utf8.Valid(b):
		return display, stateRefused
	case blank(b):
		return display, stateNotConfigured
	}
	clean, ok := cleanJSONC(b)
	if !ok {
		return display, stateRefused
	}
	root, ok := jsonObject(clean)
	if !ok || hasDuplicateKey(clean) {
		return display, stateRefused
	}
	if v, ok := root["$schema"]; ok && v != openCodeSchema {
		return display, stateRefused
	}
	provider, ok := objectOrAbsent(root, "provider")
	if !ok {
		return display, stateRefused
	}
	p, ok := objectOrAbsent(provider, "pluxy")
	if !ok {
		return display, stateRefused
	}
	options, ok := objectOrAbsent(p, "options")
	if !ok {
		return display, stateRefused
	}
	models, ok := objectOrAbsent(p, "models")
	if !ok {
		return display, stateRefused
	}
	for _, m := range models {
		if _, ok := m.(map[string]any); !ok {
			return display, stateRefused
		}
	}
	var ours string
	switch m := root["model"].(type) {
	case nil:
		if _, set := root["model"]; set {
			return display, stateRefused
		}
	case string:
		if rest, ok := strings.CutPrefix(m, "pluxy/"); ok {
			ours = rest
		}
	case map[string]any:
		pid, okP := m["providerID"].(string)
		model, okM := m["model"].(string)
		if !okP || !okM {
			return display, stateRefused
		}
		if pid == "pluxy" {
			ours = model
		}
	default:
		return display, stateRefused
	}
	if v2, _ := root["providers"].(map[string]any); v2 != nil {
		if _, ok := v2["pluxy"]; ok {
			return display, stateRefused
		}
	}
	if p == nil {
		return display, stateNotConfigured
	}
	apiKey, _ := options["apiKey"].(string)
	baseURL, hasURL := options["baseURL"].(string)
	_, listed := models[ours]
	if apiKey != "" && p["npm"] == "@ai-sdk/openai-compatible" && ours != "" && listed && hasURL &&
		atCoreV1(baseURL, coreURL) {
		return display, stateConfigured
	}
	return display, stateNeedsUpdate
}

func hasDuplicateKey(b []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(b))
	var walk func() bool
	walk = func() bool {
		t, err := dec.Token()
		if err != nil {
			return false
		}
		switch t {
		case json.Delim('{'):
			seen := map[string]bool{}
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return false
				}
				name, _ := k.(string)
				if seen[name] || walk() {
					return true
				}
				seen[name] = true
			}
			_, _ = dec.Token()
		case json.Delim('['):
			for dec.More() {
				if walk() {
					return true
				}
			}
			_, _ = dec.Token()
		}
		return false
	}
	return walk()
}

func cleanJSONC(in []byte) ([]byte, bool) {
	var noComments bytes.Buffer
	noComments.Grow(len(in))
	inString := false
	escaped := false
	for i := 0; i < len(in); i++ {
		c := in[i]
		if inString {
			noComments.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			noComments.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(in) {
			if in[i+1] == '/' {
				i += 2
				for i < len(in) && in[i] != '\n' {
					i++
				}
				if i < len(in) {
					noComments.WriteByte('\n')
				}
				continue
			}
			if in[i+1] == '*' {
				end := bytes.Index(in[i+2:], []byte("*/"))
				if end < 0 {
					return nil, false
				}
				i += end + 3
				continue
			}
		}
		noComments.WriteByte(c)
	}

	b := noComments.Bytes()
	var out bytes.Buffer
	out.Grow(len(b))
	inString = false
	escaped = false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inString {
			out.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			out.WriteByte(c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\n' || b[j] == '\r') {
				j++
			}
			if j < len(b) && (b[j] == '}' || b[j] == ']') {
				continue
			}
		}
		out.WriteByte(c)
	}
	return out.Bytes(), true
}

func piObject(path string) (map[string]any, bool) {
	b, err := readClientFile(path)
	if errors.Is(err, errNoFile) {
		return map[string]any{}, true
	}
	if err != nil {
		return nil, false
	}
	return jsonObject(b)
}

func piSource(entry any) (string, bool) {
	switch e := entry.(type) {
	case string:
		return e, true
	case map[string]any:
		s, ok := e["source"].(string)
		return s, ok
	}
	return "", false
}

func inspectPi(env toolenv.Env, home, coreURL string) (string, string) {
	agent, err := toolenv.Folder("pi", env, home, runtime.GOOS)
	if err != nil {
		return displayPath("~/.pi/agent/settings.json"), stateRefused
	}
	display := homePath(home, filepath.Join(agent, "settings.json"))
	cfg, ok := piObject(filepath.Join(agent, piConfigFile))
	if !ok || !stringOrAbsent(cfg, "baseUrl") || !stringOrAbsent(cfg, "apiKey") || !stringOrAbsent(cfg, "providerId") {
		return display, stateRefused
	}
	st, ok := piObject(filepath.Join(agent, "settings.json"))
	if !ok || !stringOrAbsent(st, "defaultProvider") || !stringOrAbsent(st, "defaultModel") {
		return display, stateRefused
	}
	registered, oldNames := false, false
	if v, set := st["packages"]; set {
		list, ok := v.([]any)
		if !ok {
			return display, stateRefused
		}
		for _, e := range list {
			src, ok := piSource(e)
			if !ok {
				return display, stateRefused
			}
			src = strings.TrimRight(strings.TrimSpace(src), "/")
			switch strings.TrimPrefix(src, "./") {
			case piAdapterFolder:
				registered = true
			case piOldAdapterFolder:
				oldNames = true
			}
		}
	}
	if !registered && oldNames {
		return display, stateNeedsUpdate
	}
	if !registered {
		return display, stateNotConfigured
	}
	fileURL, hasURL := cfg["baseUrl"].(string)
	apiKey, _ := cfg["apiKey"].(string)
	providerID, _ := cfg["providerId"].(string)
	providerID = cmp.Or(strings.TrimSpace(providerID), piProvider)
	defProvider, _ := st["defaultProvider"].(string)
	defModel, _ := st["defaultModel"].(string)
	if piAdapterReady(agent) && hasURL && atCore(piBaseURL(fileURL), coreURL) &&
		apiKey != "" && defProvider == providerID && defModel != "" {
		return display, stateConfigured
	}
	return display, stateNeedsUpdate
}

func piAdapterReady(agent string) bool {
	dir := filepath.Join(agent, piAdapterFolder)
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return false
	}
	b, err := readClientFile(filepath.Join(dir, piAdapterMarker))
	if err != nil {
		return false
	}
	var marker struct {
		Package any `json:"package"`
	}
	return json.Unmarshal(b, &marker) == nil && marker.Package == piAdapterPackage
}

func ompFile(dir string, legacy string, names ...string) (name string, unmigrated bool) {
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return n, false
		}
	}
	_, err := os.Stat(filepath.Join(dir, legacy))
	return names[0], err == nil
}

func ompYAML(path string) (map[string]any, bool) {
	b, err := readClientFile(path)
	if errors.Is(err, errNoFile) {
		return map[string]any{}, true
	}
	if err != nil || !utf8.Valid(b) {
		return nil, false
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var doc any
	if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
		return map[string]any{}, true
	} else if err != nil {
		return nil, false
	}
	var more any
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, false
	}
	switch d := doc.(type) {
	case nil:
		return map[string]any{}, true
	case map[string]any:
		return d, true
	}
	return nil, false
}

func ompMapping(m map[string]any, k string) (map[string]any, bool) {
	if m[k] == nil {
		return nil, true
	}
	o, ok := m[k].(map[string]any)
	return o, ok
}

func inspectOMP(env toolenv.Env, home, coreURL string) (string, string) {
	agent, err := toolenv.Folder("omp", env, home, runtime.GOOS)
	if err != nil {
		return displayPath("~/.omp/agent/models.yml"), stateRefused
	}
	modelsName, modelsOld := ompFile(agent, "models.json", "models.yml", "models.yaml")
	configName, configOld := ompFile(agent, "settings.json", "config.yml", "config.yaml")
	display := homePath(home, filepath.Join(agent, modelsName))
	if modelsOld || configOld {
		return display, stateRefused
	}
	models, ok := ompYAML(filepath.Join(agent, modelsName))
	if !ok {
		return display, stateRefused
	}
	config, ok := ompYAML(filepath.Join(agent, configName))
	if !ok {
		return display, stateRefused
	}
	providers, ok := ompMapping(models, "providers")
	if !ok {
		return display, stateRefused
	}
	p, ok := ompMapping(providers, "pluxy")
	if !ok {
		return display, stateRefused
	}
	discovery, ok := ompMapping(p, "discovery")
	if !ok {
		return display, stateRefused
	}
	roles, ok := ompMapping(config, "modelRoles")
	if !ok {
		return display, stateRefused
	}
	var model string
	switch d := roles["default"].(type) {
	case nil:
	case string:
		if m, ok := strings.CutPrefix(d, "pluxy/"); ok {
			model = m
		}
	case []any:
		for _, v := range d {
			if _, ok := v.(string); !ok {
				return display, stateRefused
			}
		}
	default:
		return display, stateRefused
	}
	if p == nil && model == "" {
		return display, stateNotConfigured
	}
	base, hasBase := p["baseUrl"].(string)
	apiKey, _ := p["apiKey"].(string)
	api, _ := p["api"].(string)
	discType, _ := discovery["type"].(string)
	baseOK := hasBase && atCoreV1(base, coreURL)
	if baseOK && apiKey != "" && (api == "openai-responses" || api == "openai-completions") &&
		discType == "openai-models-list" && model != "" {
		return display, stateConfigured
	}
	return display, stateNeedsUpdate
}
