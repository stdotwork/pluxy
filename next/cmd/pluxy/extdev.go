package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

const (
	devPoll     = 250 * time.Millisecond
	devSettle   = 300 * time.Millisecond
	devCleanup  = 15 * time.Second
	devReadyFor = 30 * time.Second
)

type devLoop struct {
	x       *invocation
	dir     string
	id      string
	tried   bool
	trial   bool
	digest  string
	skipped map[string]bool
}

type fileStamp struct {
	size    int64
	modTime time.Time
	mode    fs.FileMode
}

func runExtDev(x *invocation) error {
	x.client = withInstallTimeout(x.client)
	dir, err := filepath.Abs(x.args[0])
	if err != nil {
		return err
	}
	m, err := host.LoadManifest(filepath.Join(dir, host.ManifestFile))
	if err != nil {
		return usageError{fmt.Sprintf("%s is not a package folder: %v", x.args[0], err)}
	}
	d := &devLoop{x: x, dir: dir, id: m.ID}
	d.skip(m)

	ctx, cancel := context.WithCancel(x.ctx)
	defer cancel()
	ready := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		ended <- x.client.EventsAbout(ctx, []string{management.EventPackageLog, management.EventPackageChanged}, d.id, d.show(ready))
	}()
	select {
	case <-ready:
	case err := <-ended:
		return err
	case <-x.ctx.Done():
		return nil
	case <-time.After(devReadyFor):
		return errors.New("core did not open its event stream")
	}

	if err := d.load(); err != nil {
		return err
	}
	defer d.remove()
	if d.trial {
		x.eprintf("pluxy: watching %s; each save reloads %s, and Ctrl-C removes it\n", x.errCell(d.dir), x.errCell(d.id))
	} else {
		x.eprintf("pluxy: watching %s; the next save tries again\n", x.errCell(d.dir))
	}
	seen := d.snapshot()
	tick := time.NewTicker(devPoll)
	defer tick.Stop()
	for {
		select {
		case <-x.ctx.Done():
			return nil
		case err := <-ended:
			if x.ctx.Err() != nil {
				return nil
			}
			d.tried = false
			if errors.Is(err, management.ErrEventsEnded) {
				return errors.New("core ended the event stream, so it has likely stopped: the trial ended with it")
			}
			return err
		case <-tick.C:
		}
		now := d.snapshot()
		if maps.Equal(now, seen) {
			continue
		}
		for {
			select {
			case <-x.ctx.Done():
				return nil
			case <-time.After(devSettle):
			}
			settled := d.snapshot()
			if maps.Equal(settled, now) {
				break
			}
			now = settled
		}
		if err := d.load(); err != nil {
			return err
		}
		seen = d.snapshot()
	}
}

func (d *devLoop) skip(m *host.Manifest) {
	d.skipped = map[string]bool{}
	for _, prog := range m.Programs {
		d.skipped[filepath.Clean(filepath.FromSlash(prog))] = true
	}
}

func editorTemp(name string) bool {
	for _, suffix := range []string{"~", ".swp", ".swo", ".swx", ".swpx", "___jb_tmp___", "___jb_old___"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return name == "4913" || strings.HasPrefix(name, ".#") || (len(name) > 1 && strings.HasPrefix(name, "#") && strings.HasSuffix(name, "#"))
}

func (d *devLoop) snapshot() map[string]fileStamp {
	files := map[string]fileStamp{}
	_ = filepath.WalkDir(d.dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(d.dir, p)
		if e.IsDir() {
			if e.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.skipped[rel] || editorTemp(e.Name()) {
			return nil
		}
		if info, err := e.Info(); err == nil {
			files[rel] = fileStamp{size: info.Size(), modTime: info.ModTime(), mode: info.Mode()}
		}
		return nil
	})
	return files
}

func (d *devLoop) load() error {
	x := d.x
	m, err := host.LoadManifest(filepath.Join(d.dir, host.ManifestFile))
	if err != nil {
		x.eprintf("pluxy: %v\n", err)
		return nil
	}
	if m.ID != d.id {
		x.eprintf("pluxy: the manifest's id is now %s, not %s: stop pluxy ext dev and start it again to try the new ID\n", x.errCell(m.ID), x.errCell(d.id))
		return nil
	}
	d.skip(m)
	if !d.build(m) {
		return nil
	}
	req := management.InstallRequest{Source: &packages.Source{Kind: packages.SourceFolder, Path: d.dir}, Enable: true, Replace: true, AllowUnverified: true, Trial: true}
	var r management.PackageReply
	d.tried = true
	_, err = x.client.Call(x.ctx, http.MethodPost, "/packages", nil, req, &r)
	var ae *management.APIError
	switch {
	case x.ctx.Err() != nil:
		return nil
	case errors.As(err, &ae) && ae.Status == http.StatusForbidden && ae.Code == "local_only":
		return errors.New("pluxy ext dev needs core on this machine, since core reads the folder itself; for a core elsewhere, pack the folder with pluxy-pack and use pluxy ext try <file>")
	case errors.As(err, &ae) && ae.Status == http.StatusConflict && !d.trial:
		return err
	case errors.As(err, &ae) && ae.Status == http.StatusConflict:
		d.tried = false
		return fmt.Errorf("%s is no longer on trial (pluxy ext keep keeps it, for one), so pluxy ext dev stops: %v", d.id, err)
	case err != nil:
		x.eprintf("pluxy: %v\n", err)
		if d.trial {
			x.eprintf("pluxy: %s keeps running the copy installed before\n", x.errCell(d.id))
		}
		return nil
	}
	p := r.Package
	state := p.State
	if p.Error != "" {
		state += ": " + p.Error
	}
	switch {
	case !d.trial:
		x.eprintf("pluxy: %s %s is on trial from %s: %s\n", x.errCell(p.ID), x.errCell(p.Version), x.errCell(d.dir), x.errCell(state))
	case p.SHA256 == d.digest:
		x.eprintf("pluxy: %s's files are as they were, so it keeps running\n", x.errCell(p.ID))
	default:
		x.eprintf("pluxy: reloaded %s %s: %s\n", x.errCell(p.ID), x.errCell(p.Version), x.errCell(state))
	}
	d.trial, d.digest = true, p.SHA256
	return nil
}

func (d *devLoop) build(m *host.Manifest) bool {
	x := d.x
	if _, err := os.Stat(filepath.Join(d.dir, "go.mod")); err != nil {
		return true
	}
	prog, err := m.Program()
	if err != nil {
		x.eprintf("pluxy: %v\n", err)
		return false
	}
	if err := os.MkdirAll(filepath.Dir(prog), 0o755); err != nil {
		x.eprintf("pluxy: %v\n", err)
		return false
	}
	x.eprintf("pluxy: building %s\n", x.errCell(d.id))
	cmd := exec.CommandContext(x.ctx, "go", "build", "-o", prog, ".")
	cmd.Dir = d.dir
	out, err := cmd.CombinedOutput()
	if x.ctx.Err() != nil {
		return false
	}
	if err != nil {
		x.eprintf("pluxy: go build failed: %v\n", err)
		if len(out) > 0 {
			_ = writeEscapedText(x.stderr, out)
		}
		if d.trial {
			x.eprintf("pluxy: %s keeps running its last good build\n", x.errCell(d.id))
		}
		return false
	}
	return true
}

func (d *devLoop) show(ready chan struct{}) func(management.Event) error {
	opened := false
	return func(ev management.Event) error {
		x := d.x
		switch ev.Type {
		case management.EventReady:
			if !opened {
				opened = true
				close(ready)
			}
		case management.EventPackageLog:
			var l management.PackageLog
			if json.Unmarshal(ev.Data, &l) == nil {
				x.printf("%s\n", x.cell(l.Line))
			}
		case management.EventPackageChanged:
			var c management.PackageChanged
			if json.Unmarshal(ev.Data, &c) == nil && (c.Error != "" || c.State == host.StateCrashed || c.State == host.StateQuarantined || c.State == "failed") {
				state := c.State
				if c.Error != "" {
					state += ": " + c.Error
				}
				x.eprintf("pluxy: %s is %s\n", x.errCell(c.ID), x.errCell(state))
			}
		}
		if ev.Lost > 0 {
			x.eprintf("pluxy: %d lines of %s's log were dropped because this terminal fell behind\n", ev.Lost, x.errCell(d.id))
		}
		return nil
	}
}

func (d *devLoop) remove() {
	if !d.tried {
		return
	}
	x := d.x
	ctx, cancel := context.WithTimeout(context.Background(), devCleanup)
	defer cancel()
	var r management.PackagesReply
	if _, err := x.client.Call(ctx, http.MethodGet, "/packages", nil, nil, &r); err != nil {
		x.eprintf("pluxy: %s was not removed: %v\n", x.errCell(d.id), err)
		return
	}
	for _, p := range r.Packages {
		if p.ID != d.id {
			continue
		}
		if !p.Trial || p.Source.Kind != packages.SourceFolder || filepath.Clean(p.Source.Path) != d.dir {
			if d.trial {
				x.eprintf("pluxy: %s was kept, so it stays installed\n", x.errCell(d.id))
			}
			return
		}
		_, err := x.client.Call(ctx, http.MethodDelete, management.PackagePath(d.id), url.Values{"trial": {"true"}}, nil, nil)
		var ae *management.APIError
		if errors.As(err, &ae) && ae.Status == http.StatusConflict {
			x.eprintf("pluxy: %s was kept, so it stays installed\n", x.errCell(d.id))
			return
		}
		if err != nil {
			x.eprintf("pluxy: %s was not removed: %v\n", x.errCell(d.id), err)
			return
		}
		x.eprintf("pluxy: removed the trial of %s\n", x.errCell(d.id))
		return
	}
}
