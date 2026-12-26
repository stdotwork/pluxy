package link

import (
	"slices"
	"time"

	"github.com/stdotwork/pluxy/management"
)

const tellsLimits = "limits"

type KeyLimit struct {
	EndsAt   *time.Time `json:"ends_at,omitempty"`
	Accounts *[]string  `json:"accounts,omitempty"`
}

func (l *KeyLimit) forDevice(limit *[]string) *KeyLimit {
	if l == nil || l.Accounts == nil || limit == nil {
		return l
	}
	left := slices.DeleteFunc(slices.Clone(*l.Accounts), func(id string) bool { return !gets(limit, id) })
	return &KeyLimit{EndsAt: l.EndsAt, Accounts: &left}
}

func (h *Home) Ruled(accounts []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if slices.Equal(h.ruled, accounts) {
		return
	}
	h.ruled = slices.Clone(accounts)
	h.lentRev++
	for _, c := range h.conns {
		c.poke()
	}
}

func (h *Home) lendable(limit *[]string, limits bool) func(id string) bool {
	ruled := h.ruled
	return func(id string) bool { return gets(limit, id) && (limits || !slices.Contains(ruled, id)) }
}

func (h *Home) heldBack(c *homeConn, limit, clientKeys *[]string) *management.DeviceHeldBack {
	if c.limits {
		return nil
	}
	out := management.DeviceHeldBack{}
	for _, id := range h.ruled {
		if gets(limit, id) {
			out.Accounts++
		}
	}
	for _, k := range h.sharedKeys.value.Client {
		if k.Limit != nil && gets(clientKeys, k.ID) {
			out.Keys++
		}
	}
	if out == (management.DeviceHeldBack{}) {
		return nil
	}
	return &out
}

func (n *Node) HomeKeepsLimits() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.homeLimits
}
