package server

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const KeyEndedCode = "key_ended"

type KeyLimit struct {
	EndsAt   *time.Time `json:"ends_at,omitempty"`
	EndedAt  *time.Time `json:"ended_at,omitempty"`
	Accounts *[]string  `json:"accounts,omitempty"`

	HashedKey string `json:"hashed_key,omitempty"`
}

func (l KeyLimit) Empty() bool { return l.EndsAt == nil && l.Accounts == nil }

type KeyFacts struct {
	ID    func(key string) string
	Tools func(id string) []string
}

func (c *Config) UseKeyFacts(f KeyFacts) {
	c.facts = f
	c.followKeys()
}

func KeyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (c *Config) followKeys() {
	if c.facts.ID == nil || len(c.ClientKeyLimits) == 0 {
		return
	}
	limits, found := maps.Clone(c.ClientKeyLimits), map[string]bool{}
	for _, key := range c.ClientKeys {
		id, digest := c.facts.ID(key), KeyDigest(key)
		found[id] = true
		if _, ok := limits[id]; ok {
			continue
		}
		for was, l := range c.ClientKeyLimits {
			if l.HashedKey == digest {
				delete(limits, was)
				limits[id] = l
			}
		}
	}
	c.ClientKeyLimits = limits
	for _, id := range slices.Sorted(maps.Keys(limits)) {
		if !found[id] {
			log.Printf("error: config: client_key_limits.%s limits no key of this pluxy: if it was meant for one, set that key's end and accounts again (pluxy key list, pluxy key set)", id)
		}
	}
}

type heldKey struct {
	ids        []string
	tools      []string
	own, homes KeyLimit
	shared     usage.Key
}

func (k heldKey) endsAt() *time.Time {
	a, b := k.own.EndsAt, k.homes.EndsAt
	if a == nil || b != nil && b.Before(*a) {
		return b
	}
	return a
}

func (k heldKey) caller() route.Caller {
	return route.Caller{Keys: k.ids, Tools: k.tools, Accounts: k.own.Accounts, HomeAccounts: k.homes.Accounts}
}

func (k *heldKey) addOwn(c *Config, id string) {
	k.ids, k.own = append(k.ids, id), c.ClientKeyLimits[id]
	if c.facts.Tools != nil {
		k.tools = append(k.tools, c.facts.Tools(id)...)
	}
}

func (k *heldKey) addShared(s SharedKey) {
	k.shared = usage.Key{ID: s.ID, Label: s.Label}
	k.ids, k.homes, k.tools = append(k.ids, s.ID), s.Limit, append(k.tools, s.Tools...)
}

func (c *Config) keyOf(token string) heldKey {
	var k heldKey
	if token == "" {
		return k
	}
	if c.facts.ID != nil && c.matches(token, c.clientKeyDigests()) {
		k.addOwn(c, c.facts.ID(token))
	}
	if s, ok := c.sharedClientKey(token); ok {
		k.addShared(s)
	}
	return k
}

func (c *Config) keyEnded(token string, now time.Time) *llm.Error {
	ends := c.keyOf(token).endsAt()
	if ends == nil || now.Before(*ends) {
		return nil
	}
	message := "this pluxy key ended"
	if !ends.Equal(time.Unix(0, 0)) {
		message += " on " + ends.Local().Format("2 January 2006, 15:04 MST")
	}
	return &llm.Error{Code: llm.CodeAuth, Status: http.StatusUnauthorized, ProviderCode: KeyEndedCode,
		Message: message + ": whoever runs this pluxy can extend it or make a new one"}
}

func (c *Config) CallerOf(token string) route.Caller { return c.keyOf(token).caller() }

func (c *Config) CallerWithKey(id string) (caller route.Caller, endsAt *time.Time, known bool) {
	var k heldKey
	if c.facts.ID != nil && slices.ContainsFunc(c.ClientKeys, func(key string) bool { return c.facts.ID(key) == id }) {
		k.addOwn(c, id)
	}
	for _, s := range c.shared.Client() {
		if s.ID == id {
			k.addShared(s)
		}
	}
	return k.caller(), k.endsAt(), len(k.ids) > 0
}

func (g *Generation) callerOf(r *http.Request) route.Caller {
	if g.Config == nil {
		return route.Caller{}
	}
	return g.Config.CallerOf(clientToken(r, true))
}

func (g *Generation) routedCaller(r *http.Request, m *meter, req *llm.Request) route.Caller {
	if g.Config == nil {
		return route.Caller{}
	}
	token := clientToken(r, true)
	k := g.Config.keyOf(token)
	both := len(k.ids) > 1
	if k.shared.ID != "" && g.Config.facts.ID == nil && g.KeyID != nil {
		both = g.Config.matches(token, g.Config.clientKeyDigests())
	}
	var home *usage.Key
	if both && k.shared.ID != "" {
		if m != nil && m.ev.HomeKey != nil && *m.ev.HomeKey == k.shared {
			home = m.ev.HomeKey
		} else {
			home = new(k.shared)
		}
	}
	if m != nil {
		m.ev.HomeKey = home
	}
	if t := traceOf(r); t != nil {
		t.running.describe(req, home)
	}
	return k.caller()
}
