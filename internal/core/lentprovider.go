package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

var (
	lentInstallRetry   = 10 * time.Minute
	lentInstallTimeout = 2 * time.Minute
	lentFirstRetry     = 15 * time.Second
)

type lentProviders struct {
	c        *Core
	wake     chan struct{}
	recheck  chan struct{}
	homeSeen map[string]link.HomePackage
	heldSeen map[string]string

	mu         sync.Mutex
	failed     map[string]lentFailure
	installing string
	reported   []management.MissingProvider
	missing    []string
}

type lentFailure struct {
	state   string
	why     string
	version string
	at      time.Time
	tries   int
	gate    *packages.Gate
	from    *packages.Source
	pressed bool
	allowed bool
}

const reviewProvider = "run pluxy link providers on this device to review it"

func (f lentFailure) needsApprovalToRetry() bool {
	return f.gate != nil && f.from != nil && !f.allowed
}

func (f lentFailure) again() time.Time {
	if f.at.IsZero() {
		return time.Time{}
	}
	wait := lentInstallRetry
	if f.state == management.ProviderFailed {
		wait = min(wait, lentFirstRetry<<min(2*(f.tries-1), 10))
	}
	return f.at.Add(wait)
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
		if _, installed := s.pkgs[ext]; !installed && home[ext].Enabled && !slices.Contains(toInstall, ext) {
			toInstall = append(toInstall, ext)
		}
	}
	moves := l.versionMoves(s, home)
	work := append(toInstall, moves...)
	l.forget(work, home)
	l.mu.Lock()
	l.missing = missing
	l.mu.Unlock()
	l.report()
	wait := time.Hour
	for i, ext := range work {
		if ctx.Err() != nil {
			return time.Hour
		}
		if left := l.backoff(ext); left > 0 {
			wait = min(wait, left)
			continue
		}
		switch {
		case i >= len(toInstall):
			l.move(ctx, ext, s.pkgs[ext].Version, home[ext].Version)
		case l.install(ctx, ext, i < lent, home[ext].Version):
			l.c.pokeAccountEvents()
		}
		return time.Second
	}
	return wait
}

func (l *lentProviders) versionMoves(s *snapshot, home map[string]link.HomePackage) []string {
	var out []string
	held := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(home)) {
		p, installed := s.pkgs[id]
		want := home[id].Version
		if !installed || want == "" || p.Version == want {
			continue
		}
		why := ""
		switch {
		case p.Pinned:
			why = fmt.Sprintf("because it is pinned here; pluxy ext unpin %s lets it follow your home", id)
		case p.RolledBack != nil && p.RolledBack.From == want:
			why = fmt.Sprintf("because this device rolled %s back: %s; it follows your home again once your home runs another version", want, cleanText(p.RolledBack.Reason))
		default:
			out = append(out, id)
			continue
		}
		held[id] = want
		if l.heldSeen[id] != want {
			log.Printf("link: your home runs the %s extension %s, and this device keeps %s %s", id, want, p.Version, why)
		}
	}
	l.heldSeen = held
	return out
}

func (l *lentProviders) stillWanted(ext string) bool {
	if slices.Contains(l.lentExtensions(), ext) {
		return true
	}
	home, _ := l.homeSet()
	return home[ext].Enabled
}

func (l *lentProviders) homeRuns(ext, version string) bool {
	home, _ := l.homeSet()
	p, ok := home[ext]
	return ok && p.Version == version
}

func (l *lentProviders) homeSet() (map[string]link.HomePackage, bool) {
	if _, linked := l.c.linkedHome(); !linked {
		return nil, false
	}
	out := map[string]link.HomePackage{}
	for _, p := range l.c.node.HomeSettings().Packages {
		if host.ValidID(p.ID) {
			out[p.ID] = p
		}
	}
	return out, true
}

func (l *lentProviders) followHome(s *snapshot, home map[string]link.HomePackage, linked bool) {
	if !linked {
		l.homeSeen = nil
		return
	}
	for _, id := range slices.Sorted(maps.Keys(l.homeSeen)) {
		if _, still := home[id]; still {
			continue
		}
		if p, installed := s.pkgs[id]; installed && p.Enabled && !l.servesOwn(s, id) && !isToolAddon(id) {
			if _, err := l.c.setEnabledFromCore(id, false); err != nil {
				log.Printf("error: link: your home removed the %s extension, and this device could not turn it off: %v", id, err)
				continue
			}
			log.Printf("link: your home removed the %s extension, so this device turns it off; it stays installed as this device's own", id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(home)) {
		p, installed := s.pkgs[id]
		on := home[id].Enabled
		if !installed || p.Enabled == on {
			continue
		}
		state := "turned off"
		if on {
			state = "turned on"
		}
		if _, err := l.c.setEnabledFromCore(id, on); err != nil {
			log.Printf("error: link: your home has the %s extension %s, and this device could not do the same: %v", id, state, err)
			continue
		}
		log.Printf("link: your home has the %s extension %s, so this device does the same", id, state)
	}
	l.homeSeen = maps.Clone(home)
}

func (l *lentProviders) servesOwn(s *snapshot, ext string) bool {
	return len(s.Config.Extensions[ext].Accounts) > 0 || slices.ContainsFunc(l.c.creds.Records(), func(r cred.Record) bool {
		return r.Home == "" && r.Extension == ext
	})
}

func (l *lentProviders) backoff(ext string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.failed[ext]
	if !ok || f.allowed {
		return 0
	}
	if f.needsApprovalToRetry() {
		return time.Hour
	}
	return max(time.Until(f.again()), 0)
}

func (l *lentProviders) forget(work []string, home map[string]link.HomePackage) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for ext, f := range l.failed {
		if !slices.Contains(work, ext) || f.version != home[ext].Version {
			delete(l.failed, ext)
		}
	}
}

func (l *lentProviders) report() {
	l.mu.Lock()
	now := []management.MissingProvider{}
	for _, ext := range l.missing {
		now = append(now, l.stateOf(ext))
	}
	same := slices.EqualFunc(now, l.reported, func(a, b management.MissingProvider) bool {
		return a.State == b.State && a.Why == b.Why && a.ID == b.ID
	})
	l.reported = now
	l.mu.Unlock()
	if !same && l.c.node != nil {
		l.c.node.SetMissing(now)
		l.c.publishLinkChange(management.EventLinkChanged)
	}
}

func (l *lentProviders) stateOf(ext string) management.MissingProvider {
	s := l.c.cur.Load()
	m := management.MissingProvider{ID: ext, State: management.ProviderQueued}
	f, failed := l.failed[ext]
	p, installed := s.pkgs[ext]
	switch {
	case installed && !p.Enabled:
		m.State = management.ProviderOff
	case installed:
		m.State, m.Why = management.ProviderNotRunning, cleanText(s.failed[ext])
	case l.installing == ext:
		m.State = management.ProviderInstalling
	case failed && !f.at.IsZero():
		m.State, m.Why = f.state, strings.TrimPrefix(f.why, installFailed(ext))
		if f.gate != nil {
			gate := *f.gate
			m.Gate, m.Title = &gate, gate.Title
		}
		if at := f.again().UTC().Truncate(time.Second); f.state == management.ProviderFailed {
			m.RetryAt = &at
		}
	}
	return m
}

func (l *lentProviders) lacking() []management.MissingProvider {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.reported)
}

func (l *lentProviders) installNow(consents []management.ProviderConsent, look bool) error {
	l.mu.Lock()
	for _, c := range consents {
		if f := l.failed[c.ID]; f.gate == nil || f.gate.SHA256 == "" || f.gate.SHA256 != c.SHA256 {
			l.mu.Unlock()
			return fmt.Errorf("%w: %s is not what this device last showed: read it again before you allow it", packages.ErrConflict, c.ID)
		}
	}
	for _, c := range consents {
		f := l.failed[c.ID]
		f.allowed = true
		l.failed[c.ID] = f
	}
	for ext, f := range l.failed {
		f.pressed = look
		if f.gate == nil || f.allowed {
			f.at = time.Time{}
		}
		l.failed[ext] = f
	}
	l.mu.Unlock()
	l.report()
	l.poke()
	return nil
}

func (l *lentProviders) online() {
	l.mu.Lock()
	for ext, f := range l.failed {
		if f.state == management.ProviderFailed && time.Since(f.at) > lentFirstRetry {
			f.at, f.tries = time.Time{}, 0
			l.failed[ext] = f
		}
	}
	l.mu.Unlock()
	l.poke()
}

func (l *lentProviders) install(ctx context.Context, ext string, lent bool, version string) (installed bool) {
	why, done := "your home lends accounts of", "for the accounts your home lends"
	if !lent {
		why, done = "your home has installed", "your home has installed"
	}
	log.Printf("link: %s the %s extension, which this device does not have; installing it from the packages pluxy vouches for", why, ext)
	l.mu.Lock()
	l.installing = ext
	before := l.failed[ext]
	l.mu.Unlock()
	l.report()
	ictx, cancel := context.WithTimeout(ctx, lentInstallTimeout)
	defer cancel()
	gone := l.cancelWhenUnwanted(ictx, cancel, func() bool { return l.stillWanted(ext) })
	defer gone()
	var missed error
	if version != "" && !before.allowed {
		_, missed = l.c.installHomeVersion(ictx, ext, version)
	}
	err := missed
	req := InstallRequest{ID: ext, Enable: true}
	if (version == "" || before.allowed || missed != nil) && ictx.Err() == nil {
		if before.allowed {
			req.AllowUnverified, req.ExpectSHA256, req.Version = true, before.gate.SHA256, before.gate.Version
			if before.from != nil {
				req.ID, req.Source = "", before.from
			}
		}
		var v PackageView
		v, err = l.c.installPackage(ictx, req, false)
		if err == nil && missed != nil {
			why := l.homeVersionMissed(ext, version, missed)
			log.Printf("link: installed the %s extension %s, not %s as your home runs, because %s; it tries %s again in %s", ext, v.Version, version, why, version, lentInstallRetry)
			l.done(ext, &lentFailure{state: management.ProviderNeedsUpdate, why: why, version: version, at: time.Now()})
			return true
		}
	}
	_, entry := l.c.homeEntry(ext)
	from := entry.Source
	elsewhere := from.FromIndex() && from.Kind != packages.SourceRegistry || from.Kind == packages.SourceGit
	if err != nil && !before.allowed && before.pressed && elsewhere && errors.Is(err, packages.ErrNotFound) && ictx.Err() == nil {
		_, err = l.c.installPackage(ictx, InstallRequest{Source: &from, Version: version, Enable: true}, false)
	}
	if err == nil {
		log.Printf("link: installed the %s extension %s", ext, done)
		l.done(ext, nil)
		return true
	}
	if gone() {
		log.Printf("link: your home no longer lends accounts of the %s extension nor has it turned on, so this device stops installing it", ext)
		l.done(ext, nil)
		return false
	}
	f := &lentFailure{state: management.ProviderFailed, why: installFailure(ext, err), version: version, at: time.Now(), tries: before.tries + 1}
	var unverified *packages.UnverifiedError
	comesWith := from.Kind == packages.SourceRegistry && from.Registry == server.BundledRegistry
	switch {
	case before.allowed:
		f.gate, f.from = before.gate, before.from
	case errors.As(err, &unverified):
		f.state = management.ProviderNeedsOK
		if unverified.Gate.SHA256 != "" {
			f.gate = &unverified.Gate
		}
		if unverified.Gate.Source.Kind != packages.SourceRegistry {
			f.from = &from
		}
	case !errors.Is(err, packages.ErrNotFound):
	case elsewhere:
		f.state, f.why = management.ProviderNeedsOK, fmt.Sprintf("your home installed the %s extension from %s, which this device does not use", ext, from.String())
	case comesWith && l.c.opts.Bundled != "":
		f.state = management.ProviderNeedsUpdate
	default:
		f.state = management.ProviderUnavailable
	}
	if f.needsApprovalToRetry() {
		f.state = management.ProviderNeedsOK
		log.Printf("error: link: %s the %s extension, which is not installed here: %s; %s", why, ext, f.why, reviewProvider)
	} else {
		log.Printf("error: link: %s the %s extension, which is not installed here: %s; pluxy ext install %s installs it by hand, and this device tries again in %s", why, ext, f.why, ext, time.Until(f.again()).Round(time.Second))
	}
	l.done(ext, f)
	return false
}

func (l *lentProviders) homeVersionMissed(ext, version string, err error) string {
	if !errors.Is(err, packages.ErrNotFound) {
		return cleanText(err.Error())
	}
	why := fmt.Sprintf("no registry this device uses offers the %s extension %s", ext, version)
	if p, installed := l.c.cur.Load().pkgs[ext]; installed && fromBundled(p) {
		why += ", and it comes with pluxy, so your home most likely runs another pluxy version than this device: update pluxy on this device or on your home so both run the same version (pluxy link status shows your home's version)"
	}
	return why
}

func (l *lentProviders) move(ctx context.Context, ext, from, version string) {
	l.mu.Lock()
	before, retry := l.failed[ext]
	l.mu.Unlock()
	if !retry {
		log.Printf("link: your home runs the %s extension %s and this device runs %s; installing %s from the packages pluxy vouches for", ext, version, from, version)
	}
	ictx, cancel := context.WithTimeout(ctx, lentInstallTimeout)
	defer cancel()
	gone := l.cancelWhenUnwanted(ictx, cancel, func() bool { return l.homeRuns(ext, version) })
	defer gone()
	_, err := l.c.installHomeVersion(ictx, ext, version)
	switch {
	case err == nil:
		log.Printf("link: this device now runs the %s extension %s, as your home does (it ran %s)", ext, version, from)
		l.done(ext, nil)
	case gone():
		log.Printf("link: your home no longer runs the %s extension %s, so this device stops installing it", ext, version)
		l.done(ext, nil)
	default:
		why := l.homeVersionMissed(ext, version, err)
		if !retry || before.why != why {
			log.Printf("error: link: your home runs the %s extension %s, and this device keeps %s: %s; it tries again every %s and says so again only if the reason changes", ext, version, from, why, lentInstallRetry)
		}
		l.done(ext, &lentFailure{state: management.ProviderNeedsUpdate, why: why, version: version, at: time.Now()})
	}
}

func (l *lentProviders) cancelWhenUnwanted(ctx context.Context, cancel context.CancelFunc, wanted func() bool) (gone func() bool) {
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
				if !wanted() {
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
	defer l.report()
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
	return installFailed(ext) + cleanText(err.Error())
}

func installFailed(ext string) string {
	return fmt.Sprintf("this device does not have the %s extension, and installing it failed: ", ext)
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
		return fmt.Sprintf("this device does not have the %s extension yet: installing it now", ext), route.ActionWait
	case f.needsApprovalToRetry():
		return f.why + "; " + reviewProvider, route.ActionInstallExtension
	case failed && time.Now().Before(f.again()):
		return fmt.Sprintf("%s; it tries again at %s", f.why, f.again().Local().Format("2006-01-02 15:04 MST")), route.ActionInstallExtension
	case failed:
		return f.why + "; it tries again now", route.ActionWait
	}
	return fmt.Sprintf("this device does not have the %s extension yet: it is queued to be installed", ext), route.ActionWait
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
		out = append(out, route.WaitingAccount{ID: r.ID, HomeID: r.HomeID, Why: why, Fix: route.ExtensionFix(action, r.Extension)})
	}
	return out
}
