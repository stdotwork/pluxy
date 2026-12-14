package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
)

const earlierRecordSuffix = ".earlier.json"

type legacyToolFile struct {
	Path     string      `json:"path"`
	Existed  bool        `json:"existed"`
	Mode     fs.FileMode `json:"mode,omitempty"`
	Original []byte      `json:"original,omitempty"`
	Applied  []byte      `json:"applied"`
}

func (m *setupManager) earlierRecord(tool string) (*toolRecord, error) {
	b, err := private.ReadFile(filepath.Join(m.toolsDir().Path, tool+earlierRecordSuffix))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r, err := parseToolRecord(tool, b)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (m *setupManager) removeEarlierRecord(tool string) error {
	d := m.toolsDir()
	root, err := d.OpenRoot(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(tool + earlierRecordSuffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return private.SyncDir(root)
}

func (c *Core) startMigrations() {
	if _, err := c.loadSwitch(); err != nil {
		log.Printf("migrate: %v", err)
	}
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		c.migrateSetupState(c.bgCtx)
		if c.buildFollowed(c.bgCtx) {
			c.followAgentTools(c.bgCtx)
			if err := c.movePiNames(c.bgCtx); err != nil {
				log.Printf("migrate: Pi keeps the file names an earlier pluxy gave it until it is connected again: %v", err)
			}
		}
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-c.agentToolsPoke:
				c.followAgentTools(c.bgCtx)
			}
		}
	}()
}

func (c *Core) movePiNames(ctx context.Context) error {
	c.setup.toolsMu.Lock()
	moves, err := c.piUnderOldNames(ctx)
	c.setup.toolsMu.Unlock()
	if err != nil || !moves {
		return err
	}
	r, err := c.ConnectClient(ctx, "pi", "", "", nil)
	if err != nil {
		return err
	}
	log.Printf("migrate: Pi now reads pluxy's names: %s", joinPaths(r.Files))
	return nil
}

func (c *Core) piUnderOldNames(ctx context.Context) (bool, error) {
	rec, err := c.setup.record("pi")
	if err != nil || rec == nil || rec.Format < toolRecordFormat {
		return false, err
	}
	_, client, err := canonicalTool("pi")
	if err != nil {
		return false, err
	}
	prog, err := c.clientTool(ctx, "pi", client.Name, userHomeDir(), false)
	if errors.Is(err, errAddonNotInstalled) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	listen, tlsEnable := c.setupCoreTarget()
	baseURL, err := server.LocalURL(listen, tlsEnable)
	if err != nil {
		return false, fmt.Errorf("core's own address is not known: %w", err)
	}
	p, err := previewTool(ctx, prog, map[string]any{"base_url": baseURL})
	if err != nil {
		return false, err
	}
	var read struct {
		Migrate bool `json:"migrate"`
	}
	return p.Applied && json.Unmarshal(p.Pi, &read) == nil && read.Migrate, nil
}

func (c *Core) migrateSetupState(ctx context.Context) {
	for _, id := range connectableTools() {
		if ctx.Err() != nil {
			return
		}
		c.setup.toolsMu.Lock()
		err := c.carryOverTool(ctx, id)
		c.setup.toolsMu.Unlock()
		if err != nil {
			log.Printf("migrate: what an earlier pluxy kept of connecting %s is not carried over yet, and stays as it is: %v", id, err)
		}
	}
}

func (c *Core) carryOverTool(ctx context.Context, id string) error {
	rec, err := c.setup.record(id)
	if err != nil {
		return err
	}
	earlier, err := c.setup.earlierRecord(id)
	if err != nil {
		return err
	}
	if rec != nil && rec.Format >= toolRecordFormat || rec == nil && earlier == nil {
		if earlier != nil {
			return c.setup.removeEarlierRecord(id)
		}
		return nil
	}
	old := cmpRecord(rec, earlier)
	_, client, err := canonicalTool(id)
	if err != nil {
		return err
	}
	home := userHomeDir()
	_, had := c.cur.Load().pkgs[clientPackages[id]]
	prog, err := c.clientTool(ctx, id, client.Name, home, true)
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !had && !keep {
			c.removeAddon(id)
		}
	}()
	listen, tlsEnable := c.setupCoreTarget()
	baseURL, err := server.LocalURL(listen, tlsEnable)
	if err != nil {
		return fmt.Errorf("core's own address is not known: %w", err)
	}
	p, err := previewMaking(ctx, prog, map[string]any{"base_url": baseURL})
	if err != nil {
		return err
	}
	if !p.Applied {
		carried := make([]any, len(p.Targets))
		found := false
		for i, t := range p.Targets {
			for _, f := range old.Files {
				if sameToolFile(home, f.Path, t.Target) {
					carried[i], found = carriedFile(f), true
				}
			}
		}
		if !found {
			return fmt.Errorf("the file it kept is not one %s handles now (%s)", client.Name, joinLegacyPaths(old.Files))
		}
		if _, err := callTool(ctx, prog, "adopt", map[string]any{"targets": p.Targets, "carried": carried}, nil); err != nil {
			return err
		}
	}
	next := &toolRecord{Format: toolRecordFormat, Tool: id, At: old.At, KeyID: old.KeyID, AddonInstalled: !had}
	if err := c.setup.saveRecord(id, next); err != nil {
		return err
	}
	keep = true
	if err := c.setup.removeEarlierRecord(id); err != nil {
		log.Printf("migrate: removing %s%s: %v", id, earlierRecordSuffix, err)
	}
	log.Printf("migrate: what an earlier pluxy kept of connecting %s is now kept by its add-on %s; disconnecting still puts the file back", client.Name, clientPackages[id])
	c.setup.refreshClient(ctx, id, home, coreAddress(listen, tlsEnable))
	return nil
}

func cmpRecord(rec, earlier *toolRecord) *toolRecord {
	if rec != nil {
		return rec
	}
	return earlier
}

func carriedFile(f legacyToolFile) map[string]any {
	var original any
	if f.Existed {
		original = append([]byte{}, f.Original...)
	}
	var mode any
	if runtime.GOOS != "windows" && f.Mode.Perm() != 0 {
		mode = uint32(f.Mode.Perm())
	}
	return map[string]any{"original": original, "original_mode": mode, "applied": f.Applied}
}

func sameToolFile(home, display, target string) bool {
	rel, ok := strings.CutPrefix(display, "~/")
	if !ok {
		return false
	}
	p := filepath.Join(home, filepath.FromSlash(rel))
	if a, err := os.Stat(p); err == nil {
		if b, err := os.Stat(target); err == nil {
			return os.SameFile(a, b)
		}
	}
	return filepath.Join(evalOr(filepath.Dir(p)), filepath.Base(p)) == filepath.Join(evalOr(filepath.Dir(target)), filepath.Base(target))
}

func joinLegacyPaths(files []legacyToolFile) string {
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return strings.Join(paths, ", ")
}

func (c *Core) carryOverOrExplain(ctx context.Context, id, name string) error {
	if err := c.carryOverTool(ctx, id); err != nil {
		return &editError{http.StatusConflict, "conflict", fmt.Sprintf(
			"pluxy cannot yet carry over what an earlier pluxy kept of connecting %s: %v", name, err)}
	}
	return nil
}
