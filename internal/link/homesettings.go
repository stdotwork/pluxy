package link

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/packages"
)

const (
	HomeSettingsFile = "home-settings.json"
	SettingsFormat   = 1
	msgSettings      = "settings"
	maxHomePackages  = 256
	maxHomeConfig    = 1 << 20
)

type HomePackage struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	Version string `json:"version,omitempty"`

	Source packages.Source `json:"source,omitzero"`
}

type HomeSettings struct {
	Config   json.RawMessage `json:"config,omitempty"`
	Packages []HomePackage   `json:"packages"`
}

type settingsMessage struct {
	Type   string `json:"type"`
	Format int    `json:"format"`
	HomeSettings
}

func (s HomeSettings) Empty() bool { return len(s.Config) == 0 && len(s.Packages) == 0 }

func (s HomeSettings) equal(o HomeSettings) bool {
	return bytes.Equal(s.Config, o.Config) && slices.Equal(s.Packages, o.Packages)
}

func (s HomeSettings) invalid() error {
	if len(s.Config) == 0 {
		return errors.New("it carries no config")
	}
	if len(s.Config) > maxHomeConfig {
		return fmt.Errorf("its config is larger than %d bytes", maxHomeConfig)
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(s.Config, &probe) != nil || probe == nil {
		return errors.New("its config is not a JSON object")
	}
	if len(s.Packages) > maxHomePackages {
		return fmt.Errorf("it names more than %d extensions", maxHomePackages)
	}
	return nil
}

func (s HomeSettings) checked() HomeSettings {
	out := HomeSettings{Packages: []HomePackage{}}
	var compact bytes.Buffer
	if json.Compact(&compact, s.Config) == nil {
		out.Config = compact.Bytes()
	}
	for _, p := range s.Packages {
		publisher, name, ok := strings.Cut(p.ID, "/")
		if !ok || !wordy(publisher, maxName) || !wordy(name, maxName) || slices.ContainsFunc(out.Packages, func(o HomePackage) bool { return o.ID == p.ID }) {
			continue
		}
		if !host.ValidVersion(p.Version) {
			p.Version = ""
		}
		if p.Source.Check() != nil || p.Source.ID != "" && p.Source.ID != p.ID {
			p.Source = packages.Source{}
		}
		out.Packages = append(out.Packages, p)
	}
	return out
}

func (h *Home) ShareSettings(s HomeSettings) {
	h.share(func() bool { return h.sharedSettings.share(s) })
}

func settingsOut(s HomeSettings) any {
	return settingsMessage{Type: msgSettings, Format: SettingsFormat, HomeSettings: s}
}

func (n *Node) HomeSettings() HomeSettings {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.settings.value
}

func (n *Node) OnSettings(f func(HomeSettings)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.settings.on = f
}

func newKeptSettings(path string, validConfig func(json.RawMessage) error) keptCopy[HomeSettings] {
	empty := HomeSettings{Packages: []HomePackage{}}
	return keptCopy[HomeSettings]{file: jsonFile[homeCopy[HomeSettings]]{path: path}, what: "settings", value: empty, empty: empty,
		equal: HomeSettings.equal, check: HomeSettings.checked,
		reject: func(s HomeSettings) error {
			if err := s.invalid(); err != nil {
				return err
			}
			return validConfig(s.Config)
		}}
}
