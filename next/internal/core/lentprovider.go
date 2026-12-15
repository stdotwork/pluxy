package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/route"
)

var (
	lentInstallRetry   = 10 * time.Minute
	lentInstallTimeout = 2 * time.Minute
)

type lentProviders struct {
	c        *Core
	wake     chan struct{}
	recheck  chan struct{}
	homeSeen map[string]bool

	mu         sync.Mutex
	failed     map[string]lentFailure
	installing string
	reported   []string
}

type lentFailure struct {
	why string
	at  time.Time
}

func newLentProviders(c *Core) *lentProviders {
	return &lentProviders{c: c, wake: make(chan struct{}, 1), recheck: make(chan struct{}, 1), failed: map[string]lentFailure{}}
}

func (l *lentProviders) poke() {
	if l == nil {
		return
	}
	for _, ch := range []chan struct{}{l.wake, l.recheck} {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (l *lentProviders) run(ctx context.Context) {
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	for {
		t.Reset(l.pass(ctx))
		select {
		case <-ctx.Done():
			return
		case <-l.wake:
		case <-t.C:
		}
		if !t.Stop() {
			select {
			case <-t.C:
			default:
			}
		}
	}
}

func (l *lentProviders) lentExtensions() []string {
	var out []string
	for _, r := range l.c.creds.Records() {
		if r.Home != "" && !slices.Contains(out, r.Extension) {
			out = append(out, r.Extension)
		}
	}
	slices.Sort(out)
	return out
}

func (l *lentProviders) pass(ctx context.Context) time.Duration {
	s := l.c.cur.Load()
	if s == nil || l.c.opts.SafeMode {
		return time.Hour
	}
	var missing, toInstall []string
	for _, ext := range l.lentExtensions() {
		if s.exts[ext] != nil {
			continue
		}
		missing = append(missing, ext)
		if _, installed := s.pkgs[ext]; !installed {
			toInstall = append(toInstall, ext)
		}
	}
	lent := len(toInstall)
	home, linked := l.homeSet()
	l.followHome(s, home, linked)
	for _, ext := range slices.Sorted(maps.Keys(home)) {
		if _, installed := s.pkgs[ext]; !installed && home[ext] && !slices.Contains(toInstall, ext) {
			toInstall = append(toInstall, ext)
		}
	}
	l.forget(toInstall)
	l.report(missing)
	wait := time.Hour
	for i, ext := range toInstall {
		if ctx.Err() != nil {
			return time.Hour
		}
		if left := l.backoff(ext); left > 0 {
			wait = min(wait, left)
			continue
		}
		if l.install(ctx, ext, i < lent) {
			l.c.pokeAccountEvents()
		}
		return time.Second
	}
	return wait
}

func (l *lentProviders) stillWanted(ext string) bool {
	if slices.Contains(l.lentExtensions(), ext) {
		return true
	}
	home, _ := l.homeSet()
	return home[ext]
}

func (l *lentProviders) homeSet() (map[string]bool, bool) {
	if _, linked := l.c.linkedHome(); !linked {
		return nil, false
	}
	out := map[string]bool{}
	for _, p := range l.c.node.HomeSettings().Packages {
		if host.ValidID(p.ID) {
			out[p.ID] = p.Enabled
		}
	}
	return out, true
}

func (l *lentProviders) followHome(s *snapshot, home map[string]bool, linked bool) {
	if !linked {
		l.homeSeen = nil
		return
	}
	for _, id := range slices.Sorted(maps.Keys(l.homeSeen)) {
		if _, still := home[id]; still {
			continue
		}
		if p, installed := s.pkgs[id]; installed && p.Enabled {
			if _, err := l.c.setEnabledFromCore(id, false); err != nil {
				log.Printf("error: link: the home removed the %s extension, and this device could not turn it off: %v", id, err)
				continue
			}
			log.Printf("link: the home removed the %s extension, so this device turns it off; it stays installed as this device's own", id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(home)) {
		p, installed := s.pkgs[id]
		if !installed || p.Enabled == home[id] {
			continue
		}
		state := "turned off"
		if home[id] {
			state = "turned on"
		}
		if _, err := l.c.setEnabledFromCore(id, home[id]); err != nil {
			log.Printf("error: link: the home has the %s extension %s, and this device could not do the same: %v", id, state, err)
			continue
		}
		log.Printf("link: the home has the %s extension %s, so this device does the same", id, state)
	}
	l.homeSeen = maps.Clone(home)
}

func (l *lentProviders) backoff(ext string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.failed[ext]
	if !ok {
		return 0
	}
	return max(time.Until(f.at.Add(lentInstallRetry)), 0)
}

func (l *lentProviders) forget(missing []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for ext := range l.failed {
		if !slices.Contains(missing, ext) {
			delete(l.failed, ext)
		}
	}
}

func (l *lentProviders) report(missing []string) {
	l.mu.Lock()
	same := slices.Equal(missing, l.reported)
	l.reported = slices.Clone(missing)
	l.mu.Unlock()
	if !same && l.c.node != nil {
		l.c.node.SetMissing(missing)
	}
}

func (l *lentProviders) install(ctx context.Context, ext string, lent bool) (installed bool) {
	why, done := "the home lends accounts of", "for the accounts the home lends"
	if !lent {
		why, done = "the home has installed", "the home has installed"
	}
	log.Printf("link: %s the %s extension, which this device does not have; installing it from the packages pluxy vouches for", why, ext)
	l.mu.Lock()
	l.installing = ext
	l.mu.Unlock()
	ictx, cancel := context.WithTimeout(ctx, lentInstallTimeout)
	defer cancel()
	gone := l.cancelWhenUnwanted(ictx, cancel, ext)
	defer gone()
	_, err := l.c.installPackage(ictx, InstallRequest{ID: ext, Enable: true}, false)
	if err == nil {
		log.Printf("link: installed the %s extension %s", ext, done)
		l.done(ext, nil)
		return true
	}
	if gone() {
		log.Printf("link: the home no longer lends accounts of the %s extension nor has it turned on, so this device stops installing it", ext)
		l.done(ext, nil)
		return false
	}
	failure := installFailure(ext, err)
	log.Printf("error: link: %s the %s extension, which is not installed here: %s; pluxy ext install %s installs it by hand, and this device tries again in %s", why, ext, failure, ext, lentInstallRetry)
	l.done(ext, &lentFailure{why: failure, at: time.Now()})
	return false
}

func (l *lentProviders) cancelWhenUnwanted(ctx context.Context, cancel context.CancelFunc, ext string) (gone func() bool) {
	var unwanted atomic.Bool
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-l.recheck:
				if !l.stillWanted(ext) {
					unwanted.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	return func() bool {
		select {
		case <-stop:
		default:
			close(stop)
		}
		<-stopped
		return unwanted.Load()
	}
}

func (l *lentProviders) done(ext string, f *lentFailure) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.installing = ""
	if f == nil {
		delete(l.failed, ext)
		return
	}
	l.failed[ext] = *f
}

func installFailure(ext string, err error) string {
	switch {
	case errors.Is(err, packages.ErrUnverified):
		return fmt.Sprintf("this device does not have the %s extension, and pluxy does not install one it cannot vouch for (it is not one that comes with pluxy, nor from a verified registry this device trusts) unless you ask", ext)
	case errors.Is(err, packages.ErrNotFound):
		return fmt.Sprintf("this device does not have the %s extension, and no registry it uses offers it", ext)
	}
	return fmt.Sprintf("this device does not have the %s extension, and installing it failed: %s", ext, cleanText(err.Error()))
}

func (l *lentProviders) gap(ext string, lent bool) (why, action string) {
	if l == nil || l.c.opts.SafeMode || ext == "" {
		return "", ""
	}
	s := l.c.cur.Load()
	if s == nil || s.exts[ext] != nil {
		return "", ""
	}
	where := "pluxy"
	if lent {
		where = "device"
	}
	p, installed := s.pkgs[ext]
	switch {
	case installed && !p.Enabled:
		return fmt.Sprintf("the %s extension that serves this account is turned off on this %s", ext, where), route.ActionEnableExtension
	case installed && s.failed[ext] != "":
		return fmt.Sprintf("the %s extension that serves this account did not start: %s", ext, cleanText(s.failed[ext])), route.ActionCheckExtension
	case installed:
		return fmt.Sprintf("the %s extension that serves this account is not running", ext), route.ActionCheckExtension
	case !lent:
		return fmt.Sprintf("the %s extension that serves this account is not installed on this pluxy", ext), route.ActionInstallExtension
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, failed := l.failed[ext]
	switch {
	case l.installing == ext:
		return fmt.Sprintf("this device does not have the %s extension yet: installing it now", ext), route.ActionInstallExtension
	case failed && time.Now().Before(f.at.Add(lentInstallRetry)):
		return fmt.Sprintf("%s; it tries again at %s", f.why, f.at.Add(lentInstallRetry).Local().Format("2006-01-02 15:04 MST")), route.ActionInstallExtension
	case failed:
		return f.why + "; it tries again now", route.ActionInstallExtension
	}
	return fmt.Sprintf("this device does not have the %s extension yet: it is queued to be installed", ext), route.ActionInstallExtension
}

func (l *lentProviders) waiting() []route.WaitingAccount {
	if l == nil {
		return nil
	}
	var out []route.WaitingAccount
	for _, r := range l.c.creds.Records() {
		if r.Home == "" {
			continue
		}
		why, action := l.gap(r.Extension, true)
		if action == "" {
			continue
		}
		out = append(out, route.WaitingAccount{ID: r.ID, Why: why, Fix: route.ExtensionFix(action, r.Extension)})
	}
	return out
}
