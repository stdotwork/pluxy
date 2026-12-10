package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	checkTimeout  = 30 * time.Second
	checkParallel = 4
)

type checks struct {
	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}
	wg     sync.WaitGroup
	file   stateFile

	mu      sync.Mutex
	stopped bool
	entries map[string]*checkEntry
}

type checkEntry struct {
	key    [32]byte
	result server.AccountCheck
}

const checksFile = "checks.json"

type savedCheck struct {
	Key    string              `json:"key"`
	Result server.AccountCheck `json:"result"`
}

func newChecks(dir string) *checks {
	ctx, cancel := context.WithCancel(context.Background())
	k := &checks{ctx: ctx, cancel: cancel, sem: make(chan struct{}, checkParallel), entries: map[string]*checkEntry{},
		file: stateFile{path: filepath.Join(dir, checksFile), version: 1, what: "account checks"}}
	var saved map[string]savedCheck
	k.file.load(&saved)
	for id, sc := range saved {
		var key [32]byte
		if b, err := hex.DecodeString(sc.Key); err == nil && len(b) == len(key) && sc.Result.At != nil && sc.Result.State != server.CheckRunning {
			copy(key[:], b)
			k.entries[id] = &checkEntry{key: key, result: sc.Result}
		}
	}
	return k
}

func (k *checks) saveLocked() {
	saved := map[string]savedCheck{}
	for id, e := range k.entries {
		if e.result.At != nil && e.result.State != server.CheckRunning {
			saved[id] = savedCheck{Key: hex.EncodeToString(e.key[:]), Result: e.result}
		}
	}
	k.file.save(saved)
}

func (k *checks) result(id string) *server.AccountCheck {
	k.mu.Lock()
	defer k.mu.Unlock()
	if e := k.entries[id]; e != nil {
		r := e.result
		return &r
	}
	return nil
}

func (k *checks) stop() {
	k.mu.Lock()
	k.stopped = true
	k.mu.Unlock()
	k.cancel()
	k.wg.Wait()
}

func (c *Core) checkAccounts(s *snapshot, accounts []route.Account) {
	k := c.checks
	records := map[string]protocol.Credential{}
	registrations := map[string]string{}
	ranOut := map[string]bool{}
	now := time.Now()
	for _, r := range c.creds.Records() {
		records[r.ID], registrations[r.ID], ranOut[r.ID] = r.Credential, r.Registration, r.LeaseRanOut(now)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.stopped {
		return
	}
	defer k.saveLocked()
	for id := range k.entries {
		if !slices.ContainsFunc(accounts, func(a route.Account) bool { return a.ID == id }) {
			delete(k.entries, id)
		}
	}
	for _, a := range accounts {
		if c.state.IsBanned(a.ID) {
			continue
		}
		g := s.exts[a.Extension]
		if g == nil {
			continue
		}
		call := protocol.Account{ID: a.ID, Settings: a.Settings, Credential: a.Credential, ProxyURL: a.ProxyURL, Headers: a.Headers}
		h := sha256.New()
		fmt.Fprintf(h, "%s\x00%s\x00", g.Fingerprint(), a.Extension)
		h.Write(a.Settings)
		fmt.Fprintf(h, "\x00%s", a.ProxyURL)
		for _, k := range slices.Sorted(maps.Keys(a.Headers)) {
			fmt.Fprintf(h, "\x00%s\x00%s", k, a.Headers[k])
		}
		if a.Managed {
			cred := records[a.ID]
			call.Credential = &cred
			fmt.Fprintf(h, "\x00%s", registrations[a.ID])
			if cred.Kind == protocol.CredentialAPIKey {
				b, _ := json.Marshal(cred)
				h.Write(b)
			}
		} else {
			b, _ := json.Marshal(a.Credential)
			h.Write(b)
		}
		var key [32]byte
		h.Sum(key[:0])
		if e := k.entries[a.ID]; e != nil && e.key == key {
			continue
		}
		e := &checkEntry{key: key, result: server.AccountCheck{State: server.CheckRunning}}
		k.entries[a.ID] = e
		if !host.ChecksAccounts(g.Info()) {
			c.finishCheck(e, a.ID, nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("extension %s does not check accounts", a.Extension)}, false)
			continue
		}
		if a.Managed && ranOut[a.ID] {
			c.finishCheck(e, a.ID, nil, &llm.Error{Code: llm.CodeUnsupported, Message: "the token its home lent has run out; checked again once the home sends a new one"}, false)
			continue
		}
		if exp := call.Credential; exp != nil && exp.ExpiresAt != 0 && exp.ExpiresAt <= time.Now().Unix() {
			c.finishCheck(e, a.ID, nil, &llm.Error{Code: llm.CodeUnsupported, Message: "the credential has expired; core renews it for the next request"}, false)
			continue
		}
		k.wg.Add(1)
		go func() {
			defer k.wg.Done()
			select {
			case k.sem <- struct{}{}:
			case <-k.ctx.Done():
				return
			}
			defer func() { <-k.sem }()
			cur, release := c.lease(a.Extension)
			if cur == nil || cur.Fingerprint() != g.Fingerprint() {
				if release != nil {
					release()
				}
				k.mu.Lock()
				if k.entries[a.ID] == e {
					delete(k.entries, a.ID)
				}
				k.mu.Unlock()
				return
			}
			ctx, cancel := context.WithTimeout(k.ctx, checkTimeout)
			res, err := cur.Check(ctx, call)
			cancel()
			release()
			if k.ctx.Err() != nil {
				return
			}
			k.mu.Lock()
			defer k.mu.Unlock()
			if k.entries[a.ID] == e {
				c.finishCheck(e, a.ID, res, err, true)
				k.saveLocked()
			}
		}()
	}
}

func (c *Core) finishCheck(e *checkEntry, id string, res *protocol.CheckResult, err *llm.Error, called bool) {
	now := time.Now()
	r := server.AccountCheck{At: &now}
	switch {
	case err == nil:
		r.State = server.CheckOK
		if res != nil {
			r.Detail = res.Detail
		}
		log.Printf("account %s: check passed: %s", c.logName(id), r.Detail)
	case err.Code == llm.CodeUnsupported:
		r.State, r.Detail = server.CheckNotChecked, err.Message
		if called {
			log.Printf("account %s: not checked: %s", c.logName(id), err.Message)
		}
	default:
		shown := *err
		shown.Raw = nil
		r.State, r.Error = server.CheckFailed, &shown
		log.Printf("account %s: check failed: %s: %s", c.logName(id), err.Code, err.Message)
	}
	e.result = r
}
