package link

import (
	"bytes"
	"encoding/json"
	"log"
	"slices"
	"strings"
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

func (s HomeSettings) checked() HomeSettings {
	out := HomeSettings{Packages: []HomePackage{}}
	var probe map[string]json.RawMessage
	switch {
	case len(s.Config) == 0:
	case len(s.Config) > maxHomeConfig || json.Unmarshal(s.Config, &probe) != nil || probe == nil:
		log.Printf("error: link: the settings the home sent are not a JSON object of at most %d bytes, so they are not applied", maxHomeConfig)
	default:
		var compact bytes.Buffer
		if json.Compact(&compact, s.Config) == nil {
			out.Config = compact.Bytes()
		}
	}
	for _, p := range s.Packages {
		publisher, name, ok := strings.Cut(p.ID, "/")
		switch {
		case len(out.Packages) >= maxHomePackages:
			log.Printf("error: link: the home sent more than %d extensions; the rest are not installed here", maxHomePackages)
			return out
		case !ok || !wordy(publisher, maxName) || !wordy(name, maxName) || slices.ContainsFunc(out.Packages, func(o HomePackage) bool { return o.ID == p.ID }):
			continue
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

func newKeptSettings(path string) keptCopy[HomeSettings] {
	empty := HomeSettings{Packages: []HomePackage{}}
	return keptCopy[HomeSettings]{file: jsonFile[homeCopy[HomeSettings]]{path: path}, what: "settings", value: empty, empty: empty,
		equal: HomeSettings.equal, check: HomeSettings.checked}
}
