package link

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

var (
	ErrNoName    = errors.New("a computer needs a name with at least one visible character")
	ErrNameTaken = errors.New("another computer already has that name")
)

const msgName = "name"

func freeName(name string, taken func(string) bool) string {
	if !taken(name) {
		return name
	}
	for n := 2; ; n++ {
		suffix := fmt.Sprintf("-%d", n)
		r := []rune(name)
		next := string(r[:min(len(r), maxName-len(suffix))]) + suffix
		if !taken(next) {
			return next
		}
	}
}

func (h *Home) nameTaken(list []storedDevice, except string) func(string) bool {
	return func(name string) bool {
		return strings.EqualFold(name, h.self.Name) ||
			slices.ContainsFunc(list, func(d storedDevice) bool { return d.ID != except && strings.EqualFold(d.Name, name) })
	}
}

func (h *Home) nameFor(id, asked string) (name string, renamed bool) {
	if i := h.devices.index(id); i >= 0 && h.devices.list[i].Renamed {
		return h.devices.list[i].Name, true
	}
	return freeName(asked, h.nameTaken(h.devices.list, id)), false
}

func (h *Home) separateNames() {
	if h.devices.broken != nil {
		return
	}
	devices := slices.Clone(h.devices.list)
	changed := false
	for i, d := range devices {
		name := freeName(d.Name, h.nameTaken(devices[:i], d.ID))
		if name != d.Name {
			log.Printf("link: two computers are named %s, so %s is now %s", d.Name, d.ID, name)
			devices[i].Name, changed = name, true
		}
	}
	if !changed {
		return
	}
	if err := h.putDevices(devices); err != nil {
		log.Printf("error: %v", err)
	}
}

func (h *Home) Rename(id, name string) (management.Device, error) {
	if h.devices.broken != nil {
		return management.Device{}, h.devices.broken
	}
	if name = clean(name); name == "" {
		return management.Device{}, ErrNoName
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	i := h.devices.index(id)
	if i < 0 {
		return management.Device{}, ErrNotFound
	}
	if h.nameTaken(h.devices.list, id)(name) {
		return management.Device{}, ErrNameTaken
	}
	devices := slices.Clone(h.devices.list)
	was := devices[i].Name
	devices[i].Name, devices[i].Renamed = name, true
	if err := h.putDevices(devices); err != nil {
		return management.Device{}, err
	}
	if c := h.conns[id]; c != nil {
		c.poke()
	}
	h.changed()
	log.Printf("link: %s (%s) is now named %s", was, id, name)
	return h.view(devices[i]), nil
}

func (h *Home) nameOf(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i := h.devices.index(id); i >= 0 {
		return h.devices.list[i].Name
	}
	return ""
}

func (h *Home) Names() map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]string, len(h.devices.list))
	for _, d := range h.devices.list {
		out[d.ID] = d.Name
	}
	return out
}

func (n *Node) named(l *homeLink, name string) {
	if name = clean(name); name == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != l || l.Name == name {
		return
	}
	l.Name = name
	n.saveLink(l)
	n.changed()
}
