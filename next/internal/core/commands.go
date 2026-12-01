package core

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/commands"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const maxCommandRunsPerPackage = 8

type packageCommands struct {
	id, title string
	decls     []commands.Decl
	g         *host.Managed
	cause     error
}

func (p packageCommands) decl(name string) (commands.Decl, bool) {
	i := slices.IndexFunc(p.decls, func(d commands.Decl) bool { return d.Name == name })
	if i < 0 {
		return commands.Decl{}, false
	}
	return p.decls[i], true
}

func (c *Core) prepareCommands(next *snapshot) {
	for _, id := range slices.Sorted(maps.Keys(next.exts)) {
		g := next.exts[id]
		m := g.Manifest()
		if decls := m.Contributions().Commands; len(decls) > 0 {
			next.commands = append(next.commands, packageCommands{id: id, title: m.Title, decls: decls, g: g})
		}
	}
}

func stoppedCommands(id, manifest string, cause error) (packageCommands, bool) {
	m, err := host.LoadManifest(manifest)
	if err != nil || m.ID != id || len(m.Contributions().Commands) == 0 {
		return packageCommands{}, false
	}
	return packageCommands{id: id, title: m.Title, decls: m.Contributions().Commands, cause: cause}, true
}

func (c *Core) Commands() []management.Command {
	out := []management.Command{}
	cur := c.cur.Load()
	if cur == nil {
		return out
	}
	for _, p := range cur.commands {
		for _, d := range p.decls {
			out = append(out, management.Command{Name: d.Name, Summary: d.Summary, Usage: d.Usage, Package: p.id, PackageTitle: p.title,
				TimeoutSeconds: int(d.Timeout() / time.Second)})
		}
	}
	slices.SortFunc(out, func(a, b management.Command) int {
		if n := strings.Compare(a.Name, b.Name); n != 0 {
			return n
		}
		return strings.Compare(a.Package, b.Package)
	})
	return out
}

type commandSlots struct {
	mu   sync.Mutex
	busy map[string]int
}

func (s *commandSlots) take(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[id] >= maxCommandRunsPerPackage {
		return false
	}
	if s.busy == nil {
		s.busy = map[string]int{}
	}
	s.busy[id]++
	return true
}

func (s *commandSlots) free(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[id]--; s.busy[id] <= 0 {
		delete(s.busy, id)
	}
}

func refuse(status int, code, format string, args ...any) *manage.CommandError {
	return &manage.CommandError{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

func (c *Core) RunCommand(ctx context.Context, req management.CommandRunRequest) (manage.CommandRun, *manage.CommandError) {
	if !commands.ValidName(req.Command) {
		return nil, refuse(http.StatusBadRequest, "invalid_request", "command must be the name of a command: 1 to 64 characters from a-z, 0-9 and -, starting with a letter")
	}
	if req.Package != "" && !host.ValidID(req.Package) {
		return nil, refuse(http.StatusBadRequest, "invalid_request", "package %q is not a package ID of the form publisher/name", req.Package)
	}
	run := protocol.CommandRun{Name: req.Command, Args: req.Args, TTY: req.TTY}
	if err := host.CheckCommandRun(run); err != nil {
		return nil, refuse(http.StatusBadRequest, "invalid_request", "%v", err)
	}
	if c.opts.SafeMode {
		return nil, refuse(http.StatusServiceUnavailable, "unavailable", "core is in safe mode: no package's program runs")
	}
	s, release := c.acquire()
	var found []packageCommands
	for _, p := range s.commands {
		if _, ok := p.decl(req.Command); ok && (req.Package == "" || req.Package == p.id) {
			found = append(found, p)
		}
	}
	switch {
	case len(found) == 0 && req.Package != "":
		release()
		return nil, refuse(http.StatusNotFound, "not_found", "no package that is turned on declares the command %q in %s", req.Command, req.Package)
	case len(found) == 0:
		release()
		return nil, refuse(http.StatusNotFound, "not_found", "no package that is turned on declares the command %q", req.Command)
	case len(found) > 1:
		release()
		ids := make([]string, len(found))
		for i, p := range found {
			ids[i] = p.id
		}
		return nil, refuse(http.StatusConflict, "conflict", "the command %q is declared by %s: name one of them in package", req.Command, strings.Join(ids, " and "))
	}
	p := found[0]
	if p.g == nil {
		release()
		return nil, refuse(http.StatusServiceUnavailable, "unavailable", "package %s is not running: %v", p.id, p.cause)
	}
	if !c.commandSlots.take(p.id) {
		release()
		return nil, refuse(http.StatusTooManyRequests, "rate_limit", "package %s already runs %d commands; wait for one to end", p.id, maxCommandRunsPerPackage)
	}
	began := time.Now()
	stream, lerr := p.g.Command(ctx, run)
	if lerr != nil {
		c.commandSlots.free(p.id)
		release()
		return nil, commandStartError(lerr)
	}
	return &commandRun{pkg: p.id, name: req.Command, args: len(req.Args), stream: stream, began: began, release: func() {
		c.commandSlots.free(p.id)
		release()
	}}, nil
}

func commandStartError(lerr *llm.Error) *manage.CommandError {
	e := &manage.CommandError{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: lerr.Message, RetryAfterMS: lerr.RetryAfterMS}
	switch lerr.Code {
	case llm.CodeInvalidRequest:
		e.Status, e.Code = http.StatusBadRequest, "invalid_request"
	case llm.CodeUnsupported:
		e.Status, e.Code = http.StatusNotFound, "not_found"
	}
	return e
}

type commandRun struct {
	pkg, name string
	args      int
	stream    *host.CommandStream
	began     time.Time
	release   func()

	mu    sync.Mutex
	ended string
	once  sync.Once
}

func (r *commandRun) Package() string { return r.pkg }

func (r *commandRun) Next() (host.CommandEvent, bool) {
	ev, ok := r.stream.Next()
	if ok {
		switch ev.Type {
		case protocol.TypeCommandExit:
			r.end(fmt.Sprintf("exit %d", ev.Code))
			r.Close()
		case llm.EventError:
			if ev.Error.Code == llm.CodeCancelled {
				r.end("cancelled")
			} else {
				r.end("failed with " + ev.Error.Code)
			}
			r.Close()
		}
	}
	return ev, ok
}

func (r *commandRun) end(how string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended == "" {
		r.ended = how
	}
}

func (r *commandRun) Close() {
	r.once.Do(func() {
		r.stream.Close()
		r.mu.Lock()
		how := r.ended
		r.mu.Unlock()
		if how == "" {
			how = "cancelled"
		}
		log.Printf("command %s of %s: %s after %s (%d args)", r.name, r.pkg, how, time.Since(r.began).Round(time.Millisecond), r.args)
		r.release()
	})
}
