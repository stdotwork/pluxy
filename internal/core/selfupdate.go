package core

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/selfupdate"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/management"
)

const selfUpdateFileName = "self-update.json"

var (
	selfUpdateEvery = 24 * time.Hour
	selfUpdateTick  = time.Minute
)

type Restart struct {
	Program string
	Exit    bool
	Undo    func() error
}

type selfUpdateRecord struct {
	CheckedAt  *time.Time                 `json:"checked_at,omitempty"`
	Latest     string                     `json:"latest,omitempty"`
	CheckError string                     `json:"check_error,omitempty"`
	Last       *management.CoreUpdateDone `json:"last,omitempty"`
	Note       string                     `json:"note,omitempty"`
}

type programVersion struct {
	mod     time.Time
	version string
}

type selfUpdater struct {
	file    stateFile
	program string
	version string
	client  *selfupdate.Client
	restart chan Restart

	mu       sync.Mutex
	rec      selfUpdateRecord
	task     *management.CoreUpdateTask
	versions map[string]programVersion
	checking sync.Mutex
}

func newSelfUpdater(stateDir, program string) *selfUpdater {
	if program == "" {
		program, _ = os.Executable()
	}
	version, _, _ := buildinfo.Get()
	u := &selfUpdater{
		file:    newStateFile[selfUpdateRecord](stateDir, selfUpdateFileName, "pluxy update check", "pluxy looks for updates again"),
		program: program,
		version: version,
		client:  selfupdate.NewClient(),
		restart: make(chan Restart, 1),
	}
	u.file.load(&u.rec)
	return u
}

func RecordUndone(configPath string, u selfupdate.Undone, reason string) {
	f := newStateFile[selfUpdateRecord](StateDir(configPath), selfUpdateFileName, "pluxy update check", "pluxy looks for updates again")
	var rec selfUpdateRecord
	f.load(&rec)
	rec.Last = &management.CoreUpdateDone{Action: management.CoreUpdateActionRollback, From: u.From, To: u.To, At: u.At, Reason: reason}
	rec.Note = undoneText(*rec.Last)
	f.save(rec)
}

func undoneText(d management.CoreUpdateDone) string {
	return "warning: pluxy went back from " + d.From + " to " + d.To + " by itself on " + d.At.Local().Format("2006-01-02 15:04") + ": " + d.Reason
}

func (u *selfUpdater) undoneNotice() string {
	if u == nil {
		return ""
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if d := u.rec.Last; d != nil && d.Reason != "" && d.To == u.version {
		return undoneText(*d)
	}
	return ""
}

func (u *selfUpdater) logNote() {
	u.mu.Lock()
	note := u.rec.Note
	u.rec.Note = ""
	rec := u.rec
	u.mu.Unlock()
	if note != "" {
		log.Print(note)
		u.file.save(rec)
	}
}

func (c *Core) UpdateRestartAsked() <-chan Restart { return c.self.restart }

func (c *Core) ListenAddr() string {
	addr, _ := c.listenAddr.Load().(string)
	return addr
}

func (c *Core) InFlight() int { return c.requests.Len() }

func (c *Core) findInstall() (*selfupdate.Install, error) {
	if c.inheritedListen.Load() {
		return nil, &selfupdate.NotUpdatable{Reason: selfupdate.ReasonSupervised, Why: "core runs on a socket another program handed it (-listen-fd), and that program starts it again: update pluxy there"}
	}
	return selfupdate.Find(c.self.program, c.self.version)
}

func installView(in *selfupdate.Install, err error) management.CoreInstall {
	var not *selfupdate.NotUpdatable
	switch {
	case errors.As(err, &not):
		return management.CoreInstall{Reason: string(not.Reason), Why: not.Why}
	case err != nil:
		return management.CoreInstall{Reason: string(selfupdate.ReasonLayout), Why: err.Error()}
	}
	return management.CoreInstall{Updatable: true, Kind: string(in.Kind), Dir: in.Dir, Program: in.Program}
}

func (u *selfUpdater) previousVersion(ctx context.Context, in *selfupdate.Install) string {
	if in == nil || !in.HasPrevious() {
		return ""
	}
	return u.versionOf(ctx, filepath.Join(in.Previous(), filepath.Base(in.Program)))
}

func (u *selfUpdater) versionOf(ctx context.Context, program string) string {
	info, err := os.Stat(program)
	if err != nil {
		return ""
	}
	u.mu.Lock()
	known, ok := u.versions[program]
	u.mu.Unlock()
	if ok && known.mod.Equal(info.ModTime()) {
		return known.version
	}
	v, err := selfupdate.ProgramVersion(ctx, program)
	if err != nil {
		return ""
	}
	u.mu.Lock()
	if u.versions == nil {
		u.versions = map[string]programVersion{}
	}
	u.versions[program] = programVersion{info.ModTime(), v}
	u.mu.Unlock()
	return v
}

func (c *Core) restartMode() string {
	if runtime.GOOS != "windows" {
		return management.CoreRestartInPlace
	}
	st, ok, err := service.ReadRunState(service.LogsDir(c.opts.ConfigPath))
	if err == nil && ok && st.CorePID == os.Getpid() {
		return management.CoreRestartService
	}
	return management.CoreRestartManual
}

func newer(latest, running string) bool {
	n, ok := host.CompareVersions(latest, running)
	return ok && n > 0
}

func (c *Core) SelfUpdate(ctx context.Context) management.CoreUpdate {
	u := c.self
	in, err := c.findInstall()
	cfg := c.Config()
	v := management.CoreUpdate{
		Version: u.version,
		Install: installView(in, err),
		Check:   cfg == nil || cfg.Update.CheckOn(),
		Restart: c.restartMode(),
	}
	v.Previous = u.previousVersion(ctx, in)
	if in != nil {
		v.Installed = u.installedNotRunning(ctx, in)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	v.Latest, v.CheckedAt, v.CheckError, v.Last = u.rec.Latest, u.rec.CheckedAt, u.rec.CheckError, u.rec.Last
	v.Newer = newer(v.Latest, cmp.Or(v.Installed, u.version))
	if u.task != nil {
		t := *u.task
		v.Task = &t
	}
	return v
}

func (u *selfUpdater) check(ctx context.Context) (string, error) {
	u.checking.Lock()
	defer u.checking.Unlock()
	latest, err := u.client.Latest(ctx)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	now := time.Now().UTC()
	u.mu.Lock()
	u.rec.CheckedAt = &now
	u.rec.CheckError = ""
	if err != nil {
		u.rec.CheckError = err.Error()
	} else {
		u.rec.Latest = latest
	}
	rec := u.rec
	u.mu.Unlock()
	u.file.save(rec)
	if err == nil && newer(latest, u.version) {
		log.Printf("pluxy %s is out (this is %s): pluxy update installs it", latest, u.version)
	}
	return latest, err
}

func (c *Core) selfCheckWhenDue() {
	cfg := c.Config()
	if cfg == nil || !cfg.Update.CheckOn() {
		return
	}
	u := c.self
	if _, err := c.findInstall(); err != nil {
		return
	}
	u.mu.Lock()
	last := u.rec.CheckedAt
	u.mu.Unlock()
	if last != nil && time.Since(*last) < selfUpdateEvery {
		return
	}
	_, _ = u.check(c.bgCtx)
	c.reportUpdate()
}

func (c *Core) startSelfUpdate() {
	if err := selfupdate.Recover(c.self.program, c.self.version); err != nil {
		log.Printf("pluxy update: %v", err)
	}
	c.self.logNote()
	if c.opts.SafeMode {
		return
	}
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		tick := time.NewTicker(selfUpdateTick)
		defer tick.Stop()
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-tick.C:
			}
			c.selfCheckWhenDue()
		}
	}()
}

func awaitingStart(version string) string {
	return "pluxy " + version + " is installed and runs once pluxy is stopped and started again: do that first, or go back with pluxy update --rollback"
}

func (u *selfUpdater) installedNotRunning(ctx context.Context, in *selfupdate.Install) string {
	if v := u.versionOf(ctx, in.Program); v != u.version {
		return v
	}
	return ""
}

func (u *selfUpdater) begin(t management.CoreUpdateTask) (bool, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.task != nil {
		switch {
		case u.task.State == management.CoreUpdateFailed:
		case u.task.State == management.CoreUpdateInstalled && t.Action == management.CoreUpdateActionRollback:
			t.From = u.task.To
		case u.task.State == management.CoreUpdateInstalled:
			return false, awaitingStart(u.task.To)
		default:
			return false, "pluxy is already updating itself: GET /update shows how far it got"
		}
	}
	u.task = &t
	return true, ""
}

func (u *selfUpdater) set(f func(t *management.CoreUpdateTask)) {
	u.mu.Lock()
	f(u.task)
	u.mu.Unlock()
}

func (u *selfUpdater) failed(err error) {
	log.Printf("pluxy update: %v", err)
	u.set(func(t *management.CoreUpdateTask) { t.State, t.Error = management.CoreUpdateFailed, err.Error() })
}

func (c *Core) installed(action, program, to string, undo func() error) {
	u := c.self
	now := time.Now().UTC()
	u.mu.Lock()
	before := u.rec.Last
	u.rec.Last = &management.CoreUpdateDone{Action: action, From: u.task.From, To: to, At: now}
	rec := u.rec
	u.mu.Unlock()
	u.file.save(rec)
	mode := c.restartMode()
	if mode == management.CoreRestartManual {
		log.Printf("pluxy %s is installed; stop pluxy and start it again to run it (pluxy restart keeps %s running)", to, u.version)
		u.set(func(t *management.CoreUpdateTask) { t.State = management.CoreUpdateInstalled })
		return
	}
	log.Printf("pluxy %s is installed; core restarts into it once the requests it serves have finished", to)
	u.set(func(t *management.CoreUpdateTask) { t.State = management.CoreUpdateRestarting })
	if undo != nil {
		undo = u.forgetting(before, undo)
	}
	u.restart <- Restart{Program: program, Exit: mode == management.CoreRestartService, Undo: undo}
}

func (u *selfUpdater) forgetting(before *management.CoreUpdateDone, undo func() error) func() error {
	return func() error {
		if err := undo(); err != nil {
			return err
		}
		u.mu.Lock()
		u.rec.Last = before
		rec := u.rec
		u.mu.Unlock()
		u.file.save(rec)
		return nil
	}
}

func (c *Core) handleSelfUpdate(m *server.Management) {
	m.Handle("GET /update", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.SelfUpdate(r.Context()))
	})
	m.Handle("POST /update/check", func(w http.ResponseWriter, r *http.Request) {
		if !selfupdate.ReleaseVersion(c.self.version) {
			respond.Error(w, http.StatusConflict, "source_build", "this pluxy is version "+c.self.version+", built from source, not a release: there is no release to compare it with")
			return
		}
		_, _ = c.self.check(r.Context())
		c.reportUpdate()
		respond.JSON(w, http.StatusOK, c.SelfUpdate(r.Context()))
	})
	m.Handle("POST /update", func(w http.ResponseWriter, r *http.Request) {
		c.startSelfUpdateTask(w, r, management.CoreUpdateActionUpdate)
	})
	m.Handle("POST /update/rollback", func(w http.ResponseWriter, r *http.Request) {
		c.startSelfUpdateTask(w, r, management.CoreUpdateActionRollback)
	})
}

func (c *Core) startSelfUpdateTask(w http.ResponseWriter, r *http.Request, action string) {
	result := c.beginSelfUpdate(r.Context(), action, server.ClientIP(r).String(), nil)
	if result.code != "" {
		respond.Error(w, result.status, result.code, result.why)
		return
	}
	respond.JSON(w, result.status, c.SelfUpdate(r.Context()))
}

type updateResult struct {
	status    int
	code, why string
}

func (c *Core) beginSelfUpdate(ctx context.Context, action, source string, permitted func() bool) updateResult {
	u := c.self
	if err := selfupdate.Recover(u.program, u.version); err != nil {
		code := "layout"
		if errors.Is(err, selfupdate.ErrBusy) {
			code = "busy"
		}
		return updateResult{http.StatusConflict, code, err.Error()}
	}
	in, err := c.findInstall()
	if err != nil {
		code, why := "layout", err.Error()
		var not *selfupdate.NotUpdatable
		if errors.As(err, &not) {
			why = not.Why
			switch not.Reason {
			case selfupdate.ReasonSourceBuild:
				code = "source_build"
			case selfupdate.ReasonPackageManager:
				code = "package_manager"
			case selfupdate.ReasonDesktopApp:
				code = "desktop_app"
			case selfupdate.ReasonContainer:
				code = "container"
			case selfupdate.ReasonSupervised:
				code = "supervised"
			}
		}
		return updateResult{http.StatusConflict, code, why}
	}
	task := management.CoreUpdateTask{Action: action, From: u.version, State: management.CoreUpdateInstalling, StartedAt: time.Now().UTC()}
	installed := u.installedNotRunning(ctx, in)
	var release *selfupdate.Release
	switch action {
	case management.CoreUpdateActionUpdate:
		if installed != "" {
			return updateResult{http.StatusConflict, "busy", awaitingStart(installed)}
		}
		latest, err := u.check(ctx)
		if err != nil {
			return updateResult{http.StatusBadGateway, "check_failed", "could not check for a newer pluxy: " + err.Error()}
		}
		if !newer(latest, u.version) {
			return updateResult{status: http.StatusOK}
		}
		if permitted != nil {
			u.mu.Lock()
			last := u.rec.Last
			u.mu.Unlock()
			if last != nil && last.Action == management.CoreUpdateActionRollback && last.From == latest {
				return updateResult{http.StatusConflict, "restored", "this version was rolled back"}
			}
		}
		if release, err = u.client.Release(ctx, latest); err != nil {
			var nb *selfupdate.NoBuildError
			var refused *selfupdate.RefusedError
			switch {
			case errors.As(err, &nb):
				return updateResult{http.StatusConflict, "no_build", err.Error()}
			case errors.As(err, &refused):
				return updateResult{http.StatusConflict, "release_refused", err.Error()}
			default:
				return updateResult{http.StatusBadGateway, "check_failed", "could not read pluxy's latest release: " + err.Error()}
			}
		}
		task.To = latest
	case management.CoreUpdateActionRollback:
		if task.To = u.previousVersion(ctx, in); task.To == "" {
			return updateResult{http.StatusConflict, "no_previous", selfupdate.ErrNoPrevious.Error()}
		}
		if installed != "" {
			task.From = installed
		}
	}
	if permitted != nil && !permitted() {
		return updateResult{http.StatusConflict, "disabled", "permission withdrawn"}
	}
	if ok, why := u.begin(task); !ok {
		return updateResult{http.StatusConflict, "busy", why}
	}
	c.bgMu.Lock()
	if c.bgClosed {
		c.bgMu.Unlock()
		u.failed(errors.New("core is stopping"))
		return updateResult{http.StatusConflict, "busy", "core is stopping"}
	}
	c.bgWG.Add(1)
	c.bgMu.Unlock()
	c.reportUpdate()
	log.Printf("pluxy update: %s from %s to %s, asked from %s", action, task.From, task.To, source)
	go func() {
		defer c.bgWG.Done()
		c.runSelfUpdate(in, action, release)
		c.reportUpdate()
	}()
	return updateResult{status: http.StatusAccepted}
}

func (c *Core) runSelfUpdate(in *selfupdate.Install, action string, release *selfupdate.Release) {
	u := c.self
	ctx := c.bgCtx
	if action == management.CoreUpdateActionRollback {
		to, err := rollbackProgram(ctx, in)
		if err != nil {
			u.failed(err)
			return
		}
		c.installed(action, in.Program, to, nil)
		return
	}
	if err := u.client.Install(ctx, in, release); err != nil {
		var backup *selfupdate.BackupError
		if !errors.As(err, &backup) {
			u.failed(err)
			return
		}
		log.Printf("warning: pluxy update: %v", err)
	}
	c.installed(action, in.Program, release.Version, func() error {
		_, err := rollbackProgram(context.Background(), in)
		return err
	})
}

func rollbackProgram(ctx context.Context, in *selfupdate.Install) (string, error) {
	to, err := selfupdate.Rollback(ctx, in)
	if to != "" && err != nil {
		log.Printf("warning: pluxy rolled back to %s, but cleanup failed: %v", to, err)
		return to, nil
	}
	return to, err
}
