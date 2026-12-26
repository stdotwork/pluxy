package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const (
	renewalPlan  = "plan"
	renewalRenew = "renew"
	renewalUndo  = "undo"

	toolQuiet         = 10 * time.Second
	toolPause         = time.Second
	toolPauseWithin   = 10 * time.Second
	toolUpdateFirst   = 3 * time.Second
	toolUpdateLongest = 10 * time.Minute

	shownToolChanges = 40
)

var errPlanChanged = &editError{http.StatusConflict, "conflict", "the tool's settings changed since these changes were shown: look at them again"}

type toolUpdateRecord struct {
	At      time.Time                       `json:"at"`
	Summary []management.ClientUpdateLine   `json:"summary,omitempty"`
	Changes []management.ClientUpdateChange `json:"changes"`
	More    int                             `json:"more,omitempty"`
	Undone  bool                            `json:"undone,omitempty"`
	Seen    bool                            `json:"seen,omitempty"`
}

type approvedUpdate struct {
	plan    string
	summary []management.ClientUpdateLine
	changes []management.ClientUpdateChange
	more    int
	asked   bool
}

type updatePlan struct {
	Known bool `json:"known"`
	Safe  bool `json:"safe"`
	Due   bool `json:"due"`
	More  int  `json:"more"`
	Files []struct {
		Target  string `json:"target"`
		Changes []struct {
			Path []string `json:"path"`
			Kind string   `json:"kind"`
			Ours bool     `json:"ours"`
			From any      `json:"from"`
			To   any      `json:"to"`
		} `json:"changes"`
	} `json:"files"`
}

func (p updatePlan) id() string {
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func (p updatePlan) settingChanges(home string) []settingChange {
	kinds := map[string]string{"adds": management.ClientSettingAdded, "changes": management.ClientSettingChanged, "removes": management.ClientSettingRemoved}
	var out []settingChange
	for _, f := range p.Files {
		for _, ch := range f.Changes {
			out = append(out, settingChange{file: homePath(home, f.Target), path: ch.Path, kind: kinds[ch.Kind],
				from: plainValue(ch.From), to: plainValue(ch.To), edited: !ch.Ours})
		}
	}
	return out
}

func (p updatePlan) update(home string) approvedUpdate {
	changes := p.settingChanges(home)
	out := []management.ClientUpdateChange{}
	for _, ch := range changes {
		out = append(out, management.ClientUpdateChange{
			File: ch.file, Setting: strings.Join(ch.path, "."), Change: ch.kind, From: ch.from, To: ch.to, Edited: ch.edited,
		})
	}
	slices.SortStableFunc(out, func(a, b management.ClientUpdateChange) int {
		return boolOrder(b.Edited) - boolOrder(a.Edited)
	})
	more := p.More + max(0, len(out)-shownToolChanges)
	return approvedUpdate{plan: p.id(), summary: updateSummary(changes), changes: out[:min(len(out), shownToolChanges)], more: more}
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

func plainValue(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func hasRenewal(tool *host.AppTool) bool {
	return slices.ContainsFunc(tool.App.Operations, func(o host.AppOperation) bool {
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		return o.ID == "apply" && json.Unmarshal(o.InputSchema, &schema) == nil && schema.Properties["renewal"] != nil
	})
}

func planUpdate(ctx context.Context, tool *host.AppTool, input map[string]any, key string) (updatePlan, error) {
	asked := map[string]any{"renewal": renewalPlan}
	for k, v := range input {
		asked[k] = v
	}
	raw, err := tool.Call(ctx, "apply", asked, map[string]string{"key": key})
	if err != nil {
		return updatePlan{}, err
	}
	var p updatePlan
	if err := json.Unmarshal(raw, &p); err != nil {
		return updatePlan{}, fmt.Errorf("%s gave a plan pluxy cannot read: %v", tool.ID, err)
	}
	return p, nil
}

func windowWasDefault(tokens *int, rec *toolRecord) bool {
	connectedBeforeWindowsWereRead := rec != nil && !rec.AgentToolsOnly && rec.Build == ""
	return tokens == nil || connectedBeforeWindowsWereRead && *tokens == claudeWindowDefault
}

func (c *Core) toolBuild(id string) string {
	in, ok := c.cur.Load().pkgs[clientPackages[id]]
	if !ok {
		return ""
	}
	version, commit, _ := buildinfo.Get()
	sum := sha256.Sum256([]byte(strings.Join([]string{version, commit, in.Fingerprint}, "\n")))
	return hex.EncodeToString(sum[:8])
}

func toolAddonsDiffer(before, after packages.State) bool {
	for _, pkg := range clientPackages {
		if before[pkg].Fingerprint != after[pkg].Fingerprint || before[pkg].Enabled != after[pkg].Enabled {
			return true
		}
	}
	return false
}

func (c *Core) toolAddonsChanged() {
	select {
	case c.toolUpdatePoke <- struct{}{}:
	default:
	}
}

func (m *setupManager) offer(id string, u management.ClientUpdate) {
	m.offersMu.Lock()
	defer m.offersMu.Unlock()
	if m.offers == nil {
		m.offers = map[string]management.ClientUpdate{}
	}
	m.offers[id] = u
}

func (m *setupManager) offered(id string) (management.ClientUpdate, bool) {
	m.offersMu.Lock()
	defer m.offersMu.Unlock()
	u, ok := m.offers[id]
	return u, ok
}

func (m *setupManager) forgetOffer(id string) {
	m.offersMu.Lock()
	defer m.offersMu.Unlock()
	delete(m.offers, id)
}

func (m *setupManager) updateOf(id string, rec *toolRecord) *management.ClientUpdate {
	if rec == nil || rec.AgentToolsOnly {
		return nil
	}
	if u, ok := m.offered(id); ok {
		return &u
	}
	if u := rec.Update; u != nil && !u.Undone {
		return &management.ClientUpdate{State: management.ClientUpdateApplied, At: &u.At, Summary: u.Summary, Changes: u.Changes, More: u.More, Seen: u.Seen}
	}
	return nil
}

func (c *Core) offeredUpdates() []string {
	if c.setup == nil {
		return nil
	}
	var notices []string
	for _, id := range connectableTools() {
		if u, ok := c.setup.offered(id); ok {
			spec, _ := clientSpecByID(id)
			notices = append(notices, fmt.Sprintf("pluxy can bring %s's settings up to date (%s), which it does not do by itself because you changed some of them: see its page, or run pluxy tool update %s",
				spec.name, countedChanges(len(u.Changes)+u.More), id))
		}
	}
	return notices
}

func countedChanges(n int) string {
	if n == 1 {
		return "1 change"
	}
	return fmt.Sprintf("%d changes", n)
}

func (c *Core) keepToolsUpToDate(ctx context.Context) {
	due, wait := connectableTools(), toolUpdateFirst
	timer := time.NewTimer(wait)
	defer timer.Stop()
	if c.opts.SafeMode {
		timer.Stop()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.agentToolsPoke:
			c.followAgentTools(ctx)
			continue
		case <-c.toolUpdatePoke:
			due, wait = connectableTools(), toolUpdateFirst
		case <-timer.C:
			due = slices.DeleteFunc(due, func(id string) bool { return c.bringToolUpToDate(ctx, id) })
			wait = min(wait*2, toolUpdateLongest)
		}
		if len(due) > 0 && !c.opts.SafeMode {
			timer.Reset(wait)
		}
	}
}

func (c *Core) bringToolUpToDate(ctx context.Context, id string) (settled bool) {
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	rec, err := c.setup.record(id)
	if err != nil || rec == nil || rec.AgentToolsOnly || rec.Format < toolRecordFormat {
		return true
	}
	build := c.toolBuild(id)
	if build == "" || rec.Build == build {
		return true
	}
	if c.listenerUnknown() {
		return false
	}
	client := management.SetupClient{ID: id, Name: ClientToolName(id)}
	plan, settled, err := c.planToolUpdate(ctx, client, rec, writtenJustNow)
	if err != nil {
		log.Printf("setup: %s keeps the settings an earlier pluxy wrote: %v", client.Name, fileError(err))
		return true
	}
	if plan == nil {
		return settled
	}
	approved := plan.update(userHomeDir())
	switch {
	case !plan.Due:
		rec.Build = build
		if err := c.setup.saveRecord(id, rec); err != nil {
			log.Printf("error: setup: noting that %s is up to date: %v", client.Name, err)
		}
		return true
	case plan.Safe && (rec.Update == nil || !rec.Update.Undone):
		if _, err = c.connectClientLocked(ctx, id, client, connectRequest{renew: &approved}); err == nil {
			log.Printf("setup: %s now has the settings this pluxy writes (%s); pluxy tool update %s --undo puts the earlier ones back", client.Name, countedChanges(len(approved.changes)+approved.more), id)
			return true
		}
		if again, settled, planErr := c.planToolUpdate(ctx, client, rec, writtenJustNow); planErr == nil && again == nil && !settled {
			return false
		}
		log.Printf("setup: %s could not be brought up to date by itself, so pluxy offers it instead: %v", client.Name, err)
	}
	c.offerUpdate(ctx, id, approved)
	return true
}

func (c *Core) offerUpdate(ctx context.Context, id string, u approvedUpdate) {
	c.setup.offer(id, management.ClientUpdate{State: management.ClientUpdateOffered, Plan: u.plan, Summary: u.summary, Changes: u.changes, More: u.more})
	listen, tlsEnable := c.setupCoreTarget()
	c.publishClientChanged(c.clientNow(ctx, id, userHomeDir(), coreAddress(listen, tlsEnable)))
}

func (c *Core) planToolUpdate(ctx context.Context, client management.SetupClient, rec *toolRecord, mustWait func([]toolTarget) bool) (plan *updatePlan, settled bool, err error) {
	key := c.recordedKey(rec)
	if key == "" {
		return nil, true, nil
	}
	prog, err := c.clientTool(ctx, client.ID, client.Name, userHomeDir(), false)
	if errors.Is(err, errAddonNotInstalled) {
		return nil, true, nil
	}
	if err != nil {
		return nil, true, err
	}
	if !hasRenewal(prog) {
		return nil, true, nil
	}
	listen, tlsEnable := c.setupCoreTarget()
	baseURL, err := server.LocalURL(listen, tlsEnable)
	if err != nil {
		return nil, false, nil
	}
	p, err := previewTool(ctx, prog, map[string]any{"base_url": baseURL})
	if err != nil {
		return nil, true, err
	}
	var now toolSettings
	if err := json.Unmarshal(p.readBack(), &now); err != nil {
		return nil, true, err
	}
	if !p.Applied || p.CreateFolder != nil || !pointsAtCore(client.ID, now.BaseURL, coreAddress(listen, tlsEnable)) {
		return nil, true, nil
	}
	if mustWait(p.Targets) || c.modelsIncomplete(ctx) {
		return nil, false, nil
	}
	input, chosen, replaced, err := c.connectInput(ctx, prog, client.ID, "", p, rec)
	if err != nil {
		return nil, true, err
	}
	input["targets"], input["base_url"] = p.Targets, baseURL
	next, err := planUpdate(ctx, prog, input, key)
	if err != nil {
		return nil, true, err
	}
	if len(replaced) > 0 || now.Model != "" && chosen != "" && now.Model != chosen {
		next.Safe = false
	}
	return &next, true, nil
}

func (c *Core) modelsIncomplete(ctx context.Context) bool {
	s, release := c.acquire()
	defer release()
	return len(s.Router.AccountsWithoutList(ctx)) > 0
}

func neverWait([]toolTarget) bool { return false }

func writtenJustNow(targets []toolTarget) bool {
	return slices.ContainsFunc(targets, func(t toolTarget) bool {
		fi, err := os.Stat(t.Target)
		return err == nil && time.Since(fi.ModTime()).Abs() < toolQuiet
	})
}

func waitForPause(ctx context.Context, name string, targets []toolTarget) error {
	ctx, cancel := context.WithTimeout(ctx, toolPauseWithin)
	defer cancel()
	for {
		var newest time.Time
		for _, t := range targets {
			if fi, err := os.Stat(t.Target); err == nil && fi.ModTime().After(newest) {
				newest = fi.ModTime()
			}
		}
		since := time.Since(newest)
		if since < 0 || since >= toolPause {
			return nil
		}
		select {
		case <-ctx.Done():
			return &editError{http.StatusConflict, "conflict", name + " is writing its settings right now: try again in a moment"}
		case <-time.After(toolPause - since):
		}
	}
}

func (c *Core) waitForTool(ctx context.Context, client management.SetupClient) error {
	prog, err := c.clientTool(ctx, client.ID, client.Name, userHomeDir(), false)
	if err != nil {
		return fileError(err)
	}
	p, err := previewTool(ctx, prog, map[string]any{})
	if err != nil {
		return fileError(err)
	}
	return waitForPause(ctx, client.Name, p.Targets)
}

func (c *Core) UpdateClient(ctx context.Context, tool, plan string) (management.ClientConnection, error) {
	id, client, err := canonicalTool(tool)
	if err != nil {
		return management.ClientConnection{}, err
	}
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	offer, ok := c.setup.offered(id)
	switch {
	case !ok:
		return management.ClientConnection{}, &editError{http.StatusConflict, "conflict", client.Name + " has no update waiting"}
	case offer.Plan != plan:
		return management.ClientConnection{}, errPlanChanged
	}
	if err := c.waitForTool(ctx, client); err != nil {
		return management.ClientConnection{}, err
	}
	reply, err := c.connectClientLocked(ctx, id, client, connectRequest{renew: &approvedUpdate{plan: offer.Plan, summary: offer.Summary, changes: offer.Changes, more: offer.More, asked: true}})
	if errors.Is(err, errPlanChanged) {
		c.planAgain(ctx, client)
	}
	return reply, err
}

func (c *Core) planAgain(ctx context.Context, client management.SetupClient) {
	c.setup.forgetOffer(client.ID)
	rec, err := c.setup.record(client.ID)
	if err != nil || rec == nil {
		return
	}
	plan, _, err := c.planToolUpdate(ctx, client, rec, neverWait)
	if err != nil || plan == nil || !plan.Due {
		return
	}
	c.offerUpdate(ctx, client.ID, plan.update(userHomeDir()))
}

func (c *Core) KeepClientSettings(ctx context.Context, tool string) (management.ClientConnection, error) {
	id, _, err := canonicalTool(tool)
	if err != nil {
		return management.ClientConnection{}, err
	}
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	rec, err := c.setup.record(id)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	if rec != nil {
		rec.Build = c.toolBuild(id)
		if err := c.setup.saveRecord(id, rec); err != nil {
			return management.ClientConnection{}, err
		}
	}
	c.setup.forgetOffer(id)
	return c.changedClient(ctx, id, nil), nil
}

func (c *Core) SeenClientUpdate(ctx context.Context, tool string) (management.ClientConnection, error) {
	id, client, err := canonicalTool(tool)
	if err != nil {
		return management.ClientConnection{}, err
	}
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	rec, err := c.setup.record(id)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	if rec == nil || rec.Update == nil || rec.Update.Undone {
		return management.ClientConnection{}, &editError{http.StatusConflict, "conflict", "pluxy has not updated " + client.Name + "'s settings"}
	}
	if !rec.Update.Seen {
		rec.Update.Seen = true
		if err := c.setup.saveRecord(id, rec); err != nil {
			return management.ClientConnection{}, err
		}
	}
	listen, tlsEnable := c.setupCoreTarget()
	return management.ClientConnection{Client: c.clientNow(ctx, id, userHomeDir(), coreAddress(listen, tlsEnable)), Files: []management.ClientConnectionFile{}}, nil
}

func (c *Core) changedClient(ctx context.Context, id string, files []management.ClientConnectionFile) management.ClientConnection {
	listen, tlsEnable := c.setupCoreTarget()
	home, coreURL := userHomeDir(), coreAddress(listen, tlsEnable)
	c.setup.refreshClient(ctx, id, home, coreURL)
	reply := management.ClientConnection{Client: c.clientNow(ctx, id, home, coreURL), Files: files}
	if reply.Files == nil {
		reply.Files = []management.ClientConnectionFile{}
	}
	c.publishClientChanged(reply.Client)
	return reply
}

func (c *Core) UndoClientUpdate(ctx context.Context, tool string) (management.ClientConnection, error) {
	id, client, err := canonicalTool(tool)
	if err != nil {
		return management.ClientConnection{}, err
	}
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	rec, err := c.setup.record(id)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	if rec == nil || rec.Update == nil || rec.Update.Undone {
		return management.ClientConnection{}, &editError{http.StatusConflict, "conflict", "pluxy has no update of " + client.Name + "'s settings to undo"}
	}
	prog, err := c.addonProgram(ctx, id, client.Name, userHomeDir(), false, disconnecting)
	if err != nil {
		return management.ClientConnection{}, fileError(err)
	}
	if err := c.waitForTool(ctx, client); err != nil {
		return management.ClientConnection{}, err
	}
	hadTools := rec.AgentTools != nil
	if hadTools {
		if _, err := c.clearAgentTools(ctx, prog, client.Name); err != nil {
			return management.ClientConnection{}, err
		}
		rec.AgentTools, rec.Format = nil, toolRecordFormat
		if err := c.setup.saveRecord(id, rec); err != nil {
			return management.ClientConnection{}, err
		}
	}
	files, err := c.undoRenewal(ctx, prog, client.Name)
	if err == nil {
		rec.Update.Undone = true
		err = c.setup.saveRecord(id, rec)
	}
	if hadTools {
		c.putBackAgentTools(ctx, prog, id, client.Name)
	}
	if err != nil {
		return management.ClientConnection{}, err
	}
	log.Printf("setup: put %s's settings back as they were before this pluxy updated them: %s", client.Name, joinPaths(files))
	return c.changedClient(ctx, id, files), nil
}

func (c *Core) undoRenewal(ctx context.Context, prog *host.AppTool, name string) ([]management.ClientConnectionFile, error) {
	p, err := previewTool(ctx, prog, map[string]any{})
	if err != nil {
		return nil, fileError(err)
	}
	out, err := callTool(ctx, prog, "clear", map[string]any{"targets": p.Targets, "renewal": renewalUndo}, nil)
	if err != nil {
		return nil, fileError(err)
	}
	if len(out.Changed) == 0 {
		return nil, &editError{http.StatusConflict, "conflict", name + "'s settings are as they were before the update already, or its add-on no longer has them"}
	}
	return connectedFiles(userHomeDir(), p.Targets, out), nil
}

func (c *Core) followPiPlugin(ctx context.Context, prog *host.AppTool, baseURL string) {
	p, err := previewTool(ctx, prog, map[string]any{"base_url": baseURL})
	if err != nil {
		return
	}
	var read struct {
		Adapter struct {
			Update  bool            `json:"update"`
			Version string          `json:"version"`
			Bundled string          `json:"bundled"`
			Pin     json.RawMessage `json:"pin"`
		} `json:"adapter"`
	}
	if json.Unmarshal(p.Pi, &read) != nil || !read.Adapter.Update {
		return
	}
	if _, err := callTool(ctx, prog, "update", map[string]any{"targets": p.Targets, "plugin": read.Adapter.Pin}, nil); err != nil {
		log.Printf("setup: Pi keeps pluxy's plugin %s, because updating it to %s failed: %v", read.Adapter.Version, read.Adapter.Bundled, err)
		return
	}
	log.Printf("setup: pluxy's plugin in Pi went from %s to %s", read.Adapter.Version, read.Adapter.Bundled)
}

func (c *Core) handleToolUpdates(m *server.Management) {
	m.Handle("GET /setup/clients/{id}/update", func(w http.ResponseWriter, r *http.Request) {
		id, client, err := canonicalTool(r.PathValue("id"))
		if err != nil {
			c.writeChangeError(w, err)
			return
		}
		rec, err := c.setup.record(id)
		if err != nil {
			c.writeChangeError(w, fileError(err))
			return
		}
		respond.JSON(w, http.StatusOK, management.ClientUpdateReply{ID: id, Name: client.Name, Update: c.setup.updateOf(id, rec)})
	})
	handle := func(path string, do func(ctx context.Context, tool, plan string) (management.ClientConnection, error)) {
		m.Handle("POST /setup/clients/{id}/update"+path, func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Plan string `json:"plan"`
			}
			if !respond.ReadOptional(w, r, &req) {
				return
			}
			v, err := do(r.Context(), r.PathValue("id"), req.Plan)
			if err != nil {
				c.writeChangeError(w, err)
				return
			}
			respond.JSON(w, http.StatusOK, v)
		})
	}
	handle("", c.UpdateClient)
	handle("/keep", func(ctx context.Context, tool, _ string) (management.ClientConnection, error) {
		return c.KeepClientSettings(ctx, tool)
	})
	handle("/seen", func(ctx context.Context, tool, _ string) (management.ClientConnection, error) {
		return c.SeenClientUpdate(ctx, tool)
	})
	handle("/undo", func(ctx context.Context, tool, _ string) (management.ClientConnection, error) {
		return c.UndoClientUpdate(ctx, tool)
	})
}
