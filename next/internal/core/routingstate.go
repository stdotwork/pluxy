package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/scrub"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const routingFile = "routing.json"

type routingDoc struct {
	V      int                `json:"v"`
	Blocks []route.SavedBlock `json:"blocks"`
	Bans   []route.SavedBan   `json:"bans,omitempty"`
}

const (
	routingVersion     = 1
	routingUnversioned = 0
)

const checkIntervalEnv = "PLUXY_TEST_CHECK_INTERVAL_MS"

const defaultCheckEvery = 15 * time.Minute

type routing struct {
	every     time.Duration
	stop      context.CancelFunc
	done      chan struct{}
	refreshed chan struct{}
	path      string
	saved     []byte
	bad       bool
}

func (c *Core) initRouting() {
	r := &routing{every: defaultCheckEvery, done: make(chan struct{}), refreshed: make(chan struct{}), path: filepath.Join(StateDir(c.opts.ConfigPath), routingFile)}
	if v := os.Getenv(checkIntervalEnv); v != "" {
		if ms, err := strconv.ParseInt(v, 10, 64); err == nil && ms > 0 {
			r.every = time.Duration(ms) * time.Millisecond
			c.state.SetCheckInterval(r.every)
		}
	}
	c.routing = r
}

func (c *Core) startRouting() {
	if c.routing == nil {
		c.initRouting()
		c.loadRouting(c.routing)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.routing.stop = cancel
	go c.runRouting(ctx, c.routing)
	go c.runQuotaRefresh(ctx, c.routing)
}

func (c *Core) runQuotaRefresh(ctx context.Context, r *routing) {
	defer close(r.refreshed)
	if c.opts.SafeMode {
		return
	}
	tick := time.NewTicker(min(max(r.every/15, 10*time.Millisecond), 30*time.Second))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if s := c.cur.Load(); s != nil && s.Router != nil {
				s.Router.Refresh(ctx)
			}
		}
	}
}

func (c *Core) loadRouting(r *routing) {
	b, err := private.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var doc routingDoc
	if err == nil {
		err = json.Unmarshal(b, &doc)
	}
	if err == nil && doc.V != routingVersion && doc.V != routingUnversioned {
		err = fmt.Errorf("it is version %d of the file, and this core reads version %d", doc.V, routingVersion)
	}
	if err != nil {
		r.bad = true
		log.Printf("routing: %s cannot be read, so accounts start with no blocks; it is left as it is until a block must be saved, and then moved to %s: %v",
			r.path, filepath.Base(r.path)+".bad", err)
		return
	}
	r.saved = b
	s := c.cur.Load()
	known := func(id string) bool {
		_, ok := c.account(s, id)
		return ok
	}
	clean := c.accountSecretsRemover(s)
	for _, b := range doc.Blocks {
		if b.Error != nil {
			b.Error.Message = clean(scrub.Text(b.Error.Message))
		}
	}
	for i := range doc.Bans {
		doc.Bans[i].Why = clean(scrub.Text(doc.Bans[i].Why))
		if e := doc.Bans[i].Error; e != nil {
			e.Message = clean(scrub.Text(e.Message))
		}
	}
	c.state.Load(doc.Blocks, time.Now(), known)
	c.state.LoadBans(doc.Bans, time.Now(), known)
	if doc.V == routingUnversioned {
		log.Printf("migrate: %s was written before routing.json carried a version; it is saved again as version %d", r.path, routingVersion)
		c.saveRouting(r)
	}
}

func (c *Core) accountSecretsRemover(s *snapshot) func(string) string {
	byExtension := map[string][]string{}
	add := func(extension string, a route.Account, cr *protocol.Credential) {
		byExtension[extension] = append(byExtension[extension], protocol.AccountSecrets(protocol.Account{Settings: a.Settings, Credential: cr, ProxyURL: a.ProxyURL, Headers: a.Headers})...)
	}
	if s != nil && s.Config != nil {
		for _, a := range s.Config.Accounts() {
			add(a.Extension, a, a.Credential)
		}
	}
	for _, r := range c.creds.Records() {
		add(r.Extension, r.Account, &r.Credential)
	}
	return func(text string) string {
		for extension, secrets := range byExtension {
			text = credentialShapeOf(s, extension).RemovePieces(text, secrets...)
		}
		return text
	}
}

func credentialShapeOf(s *snapshot, extension string) *protocol.CredentialShape {
	if s == nil {
		return nil
	}
	if g := s.exts[extension]; g != nil {
		return g.Info().Credential
	}
	return nil
}

func (c *Core) runRouting(ctx context.Context, r *routing) {
	defer close(r.done)
	tick := time.NewTicker(max(r.every/15, 10*time.Millisecond))
	defer tick.Stop()
	c.checkRouting(ctx)
	var saveBindings <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			c.saveRouting(r)
			c.saveLists()
			c.bindings.save()
			return
		case <-c.state.Changes():
			c.saveRouting(r)
			c.saveLists()
		case <-c.bindings.store.Changes():
			if saveBindings == nil {
				saveBindings = time.After(bindingsSaveDelay)
			}
		case <-saveBindings:
			saveBindings = nil
			c.bindings.save()
		case <-c.state.Wakes():
			c.checkRouting(ctx)
		case <-tick.C:
			c.checkRouting(ctx)
		}
	}
}

func (c *Core) stopRouting() {
	if c.routing == nil {
		return
	}
	c.routing.stop()
	<-c.routing.done
	<-c.routing.refreshed
}

func (c *Core) checkRouting(ctx context.Context) {
	if s := c.cur.Load(); s != nil && s.Router != nil {
		s.Router.Check(ctx)
	}
}

func (c *Core) saveRouting(r *routing) {
	blocks := c.state.Saved(time.Now())
	bans := c.state.SavedBans()
	b, err := json.MarshalIndent(routingDoc{V: routingVersion, Blocks: blocks, Bans: bans}, "", "  ")
	if err != nil || bytes.Equal(b, r.saved) || len(blocks) == 0 && len(bans) == 0 && r.saved == nil {
		return
	}
	if r.bad {
		aside := r.path + ".bad"
		if err := moveAside(r.path, aside); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("error: routing: the blocks are not saved: moving %s, which cannot be read, aside: %v", r.path, err)
			return
		}
		log.Printf("routing: moved %s, which cannot be read, to %s", r.path, aside)
		r.bad = false
	}
	if err := private.WritePath(r.path, b, private.WriteOptions{}); err != nil {
		log.Printf("error: routing: saving the blocks: %v", err)
		return
	}
	r.saved = b
}

func moveAside(path, aside string) error {
	root, err := private.Dir{Path: filepath.Dir(path)}.OpenRoot(false)
	if err != nil {
		return err
	}
	defer root.Close()
	return private.Rename(root, filepath.Base(path), filepath.Base(aside))
}

const readingTimeout = 30 * time.Second

type readings struct{ c *Core }

func (rd readings) Reading(ctx context.Context, a route.Account) (*protocol.Quota, *llm.Error) {
	s, release := rd.c.acquire()
	defer release()
	reply, e := rd.c.readQuota(ctx, s, a)
	if e != nil {
		return nil, e
	}
	return reply.Quota, nil
}

func (c *Core) readQuota(ctx context.Context, s *snapshot, a route.Account) (*management.QuotaReply, *llm.Error) {
	g := s.exts[a.Extension]
	if g == nil {
		return nil, &llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s does not run", a.Extension)}
	}
	if !slices.Contains(g.Info().Operations, protocol.OpQuota) {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("extension %s has no usage reading", a.Extension)}
	}
	ctx, cancel := context.WithTimeout(ctx, readingTimeout)
	defer cancel()
	reply, err := c.accountQuota(ctx, s, a.ID, 0)
	if err == nil {
		return reply, nil
	}
	var le *llm.Error
	if errors.As(err, &le) {
		return nil, le
	}
	return nil, &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
}
