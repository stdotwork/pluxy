package core

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"
)

const inspectTimeout = 30 * time.Second

type toolSettings struct {
	State        string `json:"state"`
	BaseURL      string `json:"base_url"`
	KeySHA256    string `json:"key_sha256"`
	Model        string `json:"model"`
	StartupModel string `json:"startup_model"`
	Opus         string `json:"opus"`
	Sonnet       string `json:"sonnet"`
	Haiku        string `json:"haiku"`
	Fable        string `json:"fable"`

	Models []json.RawMessage `json:"models"`

	settingsLeft bool
}

func (c *Core) readTool(ctx context.Context, id, name, home string) (string, toolSettings, error) {
	prog, err := c.clientTool(ctx, id, name, home, false)
	if err != nil {
		return "", toolSettings{}, err
	}
	p, err := previewTool(ctx, prog, map[string]any{})
	if foldersMissing(prog, err) {
		return "", toolSettings{State: stateNotConfigured}, nil
	}
	if err != nil {
		return "", toolSettings{}, err
	}
	var s toolSettings
	if err := json.Unmarshal(p.readBack(), &s); err != nil {
		return "", toolSettings{}, err
	}
	s.settingsLeft = p.SettingsLeft
	return homePath(home, p.Targets[0].Target), s, nil
}

func (c *Core) inspectAddon(ctx context.Context, spec clientProbeSpec, home, coreURL string) (string, string, bool) {
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	cfg, s, err := c.readTool(ctx, spec.id, spec.name, home)
	shown := spec.shown(c.toolEnv(), home)
	cfg = cmp.Or(cfg, shown)
	switch {
	case errors.Is(err, errAddonNotInstalled):
		return shown, stateNotConfigured, false
	case refusesTheFile(err):
		return shown, stateRefused, false
	case err != nil:
		log.Printf("setup: reading %s through its add-on: %v", spec.name, err)
		return shown, stateUnchecked, false
	}
	state := s.State
	switch {
	case state == stateConfigured && !pointsAtCore(spec.id, s.BaseURL, coreURL):
		state = stateNeedsUpdate
	case state != stateConfigured && state != stateNotConfigured && state != stateNeedsUpdate:
		return cfg, stateRefused, false
	}
	if s.settingsLeft && state == stateNeedsUpdate {
		state = stateNotConfigured
	}
	return cfg, state, s.settingsLeft
}

func pointsAtCore(tool, address, coreURL string) bool {
	switch tool {
	case "codex", "hermes", "grok-build", "aider", "crush", "kilo", "opencode", "omp":
		return atCoreV1(address, coreURL)
	case "pi":
		return atCore(piBaseURL(address), coreURL)
	}
	return atCore(address, coreURL)
}

func (s toolSettings) fileModel(tool string) string {
	switch tool {
	case "claude-desktop":
		return s.desktopModel()
	case "claude-code":
		return s.claudeCodeModel()
	}
	return strings.TrimSpace(s.Model)
}

func (s toolSettings) desktopModel() string {
	for _, raw := range s.Models {
		var row struct {
			Model string `json:"model"`
			Alias string `json:"alias"`
		}
		if json.Unmarshal(raw, &row) == nil {
			if name := strings.TrimSpace(cmp.Or(row.Alias, row.Model)); name != "" {
				return name
			}
		}
	}
	return ""
}

func (s toolSettings) claudeCodeModel() string {
	roles := map[string]string{"best": s.Opus, "opus": s.Opus, "sonnet": s.Sonnet, "haiku": s.Haiku, "fable": s.Fable, "opusplan": s.Sonnet}
	m := bareModel(s.StartupModel)
	if mapped, ok := roles[strings.ToLower(m)]; ok {
		return strings.TrimSpace(mapped)
	}
	return m
}

func keySHA256(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}
