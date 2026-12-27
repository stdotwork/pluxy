package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

const planName = "plan.json"

type plan struct {
	Program  string   `json:"program"`
	Old      []string `json:"old"`
	New      []string `json:"new"`
	Rollback bool     `json:"rollback,omitempty"`
}

var rename = private.Rename

func move(dir, from, to string) error {
	rf, err := filepath.Rel(dir, from)
	if err != nil {
		return err
	}
	rt, err := filepath.Rel(dir, to)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return rename(root, rf, rt)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func names(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out, nil
}

func (in *Install) owned() []string {
	var want []string
	if in.Kind == KindInstaller {
		want = append(slices.DeleteFunc(slices.Clone(in.Receipt.Files), func(n string) bool { return n == PreviousName || n == ReceiptName }), ReceiptName)
	} else {
		want = []string{in.programName(), BundledName, NoticesName}
	}
	if !slices.Contains(want, in.programName()) {
		want = append(want, in.programName())
	}
	return slices.DeleteFunc(want, func(n string) bool { return !exists(filepath.Join(in.Dir, n)) })
}

func (in *Install) prepare(newDir, version string) (plan, error) {
	got, err := names(newDir)
	if err != nil {
		return plan{}, err
	}
	got = slices.DeleteFunc(got, func(n string) bool { return n == ReceiptName })
	for _, n := range got {
		if n == PreviousName || strings.HasPrefix(n, ".") || !plainName(n) {
			return plan{}, fmt.Errorf("the new version holds %q at its top, a name pluxy keeps for itself", n)
		}
	}
	if !slices.Contains(got, in.programName()) {
		return plan{}, fmt.Errorf("the new version holds no %s", in.programName())
	}
	if in.Kind == KindInstaller {
		r := *in.Receipt
		r.Version = version
		r.Files = append(slices.Clone(got), PreviousName)
		slices.Sort(r.Files)
		body, err := json.Marshal(r)
		if err != nil {
			return plan{}, err
		}
		if err := private.WritePath(filepath.Join(newDir, ReceiptName), append(body, '\n'), private.WriteOptions{Mode: 0o644}); err != nil {
			return plan{}, err
		}
		got = append(got, ReceiptName)
	}
	p := plan{Program: in.programName(), Old: in.owned(), New: got}
	for _, n := range p.New {
		if !slices.Contains(p.Old, n) && exists(filepath.Join(in.Dir, n)) {
			return plan{}, fmt.Errorf("the new version would replace %s, which pluxy did not put there: nothing was changed", filepath.Join(in.Dir, n))
		}
	}
	return p, nil
}

const stageLockName = ".lock"

var ErrBusy = errors.New("another pluxy update is changing these files")

type stage struct {
	dir  string
	lock *os.File
	kept bool
}

func newStage(dir string) (*stage, error) {
	st, err := os.MkdirTemp(dir, stagePrefix)
	if err != nil {
		return nil, fmt.Errorf("pluxy cannot write to %s, where it is installed: %w", dir, err)
	}
	lock, err := lockStage(st, true)
	if err != nil {
		os.RemoveAll(st)
		return nil, err
	}
	return &stage{dir: st, lock: lock}, nil
}

func lockStage(st string, create bool) (*os.File, error) {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(filepath.Join(st, stageLockName), flags, 0o600)
	if err != nil {
		return nil, err
	}
	ok, err := private.TryLock(f)
	if err == nil && !ok {
		err = ErrBusy
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (s *stage) release() {
	s.lock.Close()
	if !s.kept {
		_ = os.RemoveAll(s.dir)
	}
}

type BackupError struct {
	Version string
	Err     error
}

func (e *BackupError) Error() string {
	return fmt.Sprintf("pluxy %s is installed, but saving the previous version failed: %v. The next update or rollback will retry this step", e.Version, e.Err)
}

func (e *BackupError) Unwrap() error { return e.Err }

func (s *stage) finish(dir, version string) error {
	if err := savePrevious(dir, s.dir); err != nil {
		s.kept = true
		return &BackupError{Version: version, Err: err}
	}
	return nil
}

func writePlan(st string, p plan) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return private.WritePath(filepath.Join(st, planName), body, private.WriteOptions{Mode: 0o600})
}

func (in *Install) fresh() (*Install, error) {
	if err := recoverDir(in.Dir); err != nil {
		return nil, err
	}
	return Find(in.Program, in.Version)
}

func (c *Client) Install(ctx context.Context, in *Install, r *Release) error {
	in, err := in.fresh()
	if err != nil {
		return err
	}
	s, err := newStage(in.Dir)
	if err != nil {
		return err
	}
	defer s.release()
	st := s.dir
	archive := filepath.Join(st, r.Archive)
	newDir := filepath.Join(st, "new")
	err = c.Download(ctx, r, archive)
	if err == nil {
		err = Unpack(ctx, archive, r.Version, c.Platform, newDir)
	}
	if err == nil {
		err = os.Remove(archive)
	}
	if err == nil {
		err = checkProgram(ctx, filepath.Join(newDir, in.programName()), r.Version)
	}
	var p plan
	if err == nil {
		p, err = in.prepare(newDir, r.Version)
	}
	if err == nil {
		err = writePlan(st, p)
	}
	if err == nil {
		err = writePending(in.Dir, pending{From: in.Version, To: r.Version, At: time.Now().UTC()})
	}
	if err != nil {
		return err
	}
	if err := swap(in.Dir, st, p); err != nil {
		if uerr := undo(in.Dir, st, p); uerr != nil {
			s.kept = true
			return fmt.Errorf("%w; putting the earlier files back failed too (%v): pluxy update --rollback or the next pluxy update finishes it", err, uerr)
		}
		return errors.Join(err, clearPending(in.Dir))
	}
	return s.finish(in.Dir, r.Version)
}

func checkProgram(ctx context.Context, program, want string) error {
	got, err := ProgramVersion(ctx, program)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("the downloaded program says it is pluxy %s, not %s: nothing was installed", got, want)
	}
	return nil
}

func Rollback(ctx context.Context, in *Install) (string, error) {
	in, err := in.fresh()
	if err != nil {
		return "", err
	}
	if !in.HasPrevious() {
		return "", ErrNoPrevious
	}
	version, err := ProgramVersion(ctx, filepath.Join(in.Previous(), in.programName()))
	if err != nil {
		return "", fmt.Errorf("the kept version cannot go back in place: %w", err)
	}
	s, err := newStage(in.Dir)
	if err != nil {
		return "", err
	}
	defer s.release()
	st := s.dir
	newDir := filepath.Join(st, "new")
	if err := writePlan(st, plan{Program: in.programName(), Rollback: true}); err != nil {
		return "", err
	}
	if err := move(in.Dir, in.Previous(), newDir); err != nil {
		return "", err
	}
	putBack := func(cause error) (string, error) {
		if err := move(in.Dir, newDir, in.Previous()); err != nil {
			s.kept = true
			return "", fmt.Errorf("%w; the kept version is still in %s (%v)", cause, newDir, err)
		}
		return "", cause
	}
	p, err := in.prepare(newDir, version)
	if err == nil {
		p.Rollback = true
		err = writePlan(st, p)
	}
	if err != nil {
		return putBack(err)
	}
	if err := swap(in.Dir, st, p); err != nil {
		if uerr := undo(in.Dir, st, p); uerr != nil {
			s.kept = true
			return "", fmt.Errorf("%w; putting the files back failed too (%v): the next pluxy update --rollback finishes it", err, uerr)
		}
		return putBack(err)
	}
	return version, errors.Join(s.finish(in.Dir, version), clearPending(in.Dir))
}

var ErrNoPrevious = errors.New("no earlier version is kept to go back to")

func swap(dir, st string, p plan) error {
	oldDir, newDir := filepath.Join(st, "old"), filepath.Join(st, "new")
	if err := os.Mkdir(oldDir, 0o755); err != nil {
		return err
	}
	for _, n := range p.Old {
		if n != p.Program {
			if err := move(dir, filepath.Join(dir, n), filepath.Join(oldDir, n)); err != nil {
				return err
			}
		}
	}
	for _, n := range p.New {
		if n != p.Program {
			if err := move(dir, filepath.Join(newDir, n), filepath.Join(dir, n)); err != nil {
				return err
			}
		}
	}
	return replaceProgram(dir, filepath.Join(dir, p.Program), filepath.Join(oldDir, p.Program), filepath.Join(newDir, p.Program), slices.Contains(p.Old, p.Program))
}

func replaceProgram(dir, cur, keep, next string, hadOld bool) error {
	if hadOld && (runtime.GOOS == "windows" || os.Link(cur, keep) != nil) {
		if err := move(dir, cur, keep); err != nil {
			return err
		}
		if err := move(dir, next, cur); err != nil {
			_ = move(dir, keep, cur)
			return err
		}
		return nil
	}
	if err := move(dir, next, cur); err != nil {
		if hadOld {
			_ = os.Remove(keep)
		}
		return err
	}
	return nil
}

func undo(dir, st string, p plan) error {
	oldDir, newDir := filepath.Join(st, "old"), filepath.Join(st, "new")
	var errs []error
	move := func(from, to string) {
		if err := move(dir, from, to); err != nil {
			errs = append(errs, err)
		}
	}
	prog, kept := filepath.Join(dir, p.Program), filepath.Join(oldDir, p.Program)
	switch {
	case exists(kept) && !exists(prog):
		move(kept, prog)
	case exists(kept):
		if err := os.Remove(kept); err != nil {
			errs = append(errs, err)
		}
	}
	for _, n := range p.New {
		if n != p.Program && exists(filepath.Join(dir, n)) && !exists(filepath.Join(newDir, n)) {
			move(filepath.Join(dir, n), filepath.Join(newDir, n))
		}
	}
	for _, n := range p.Old {
		if n != p.Program && exists(filepath.Join(oldDir, n)) && !exists(filepath.Join(dir, n)) {
			move(filepath.Join(oldDir, n), filepath.Join(dir, n))
		}
	}
	return errors.Join(errs...)
}

func savePrevious(dir, st string) error {
	oldDir, prev := filepath.Join(st, "old"), filepath.Join(dir, PreviousName)
	if exists(oldDir) {
		if exists(prev) {
			if err := move(dir, prev, filepath.Join(st, "replaced")); err != nil {
				return err
			}
		}
		if err := move(dir, oldDir, prev); err != nil {
			return err
		}
	}
	return nil
}

func recoverDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), stagePrefix) {
			continue
		}
		if err := recoverStage(dir, filepath.Join(dir, e.Name())); err != nil {
			if errors.Is(err, ErrBusy) {
				return fmt.Errorf("%w in %s", ErrBusy, dir)
			}
			return fmt.Errorf("an earlier update in %s was cut off and cannot be finished: %w", dir, err)
		}
	}
	return nil
}

func recoverStage(dir, st string) error {
	lock, err := lockStage(st, false)
	switch {
	case errors.Is(err, ErrBusy):
		return err
	case err == nil:
		defer lock.Close()
	}
	raw, err := private.ReadFile(filepath.Join(st, planName))
	if errors.Is(err, fs.ErrNotExist) {
		discard(st, lock)
		return nil
	}
	if err != nil {
		return err
	}
	var p plan
	if err := json.Unmarshal(raw, &p); err != nil || !plainName(p.Program) || slices.ContainsFunc(slices.Concat(p.Old, p.New), func(n string) bool { return !plainName(n) || n == PreviousName }) {
		return fmt.Errorf("%s is damaged", filepath.Join(st, planName))
	}
	newDir := filepath.Join(st, "new")
	if !exists(filepath.Join(newDir, p.Program)) {
		if err := savePrevious(dir, st); err != nil {
			return err
		}
		discard(st, lock)
		return nil
	}
	if err := undo(dir, st, p); err != nil {
		return err
	}
	if p.Rollback && !exists(filepath.Join(dir, PreviousName)) {
		if err := move(dir, newDir, filepath.Join(dir, PreviousName)); err != nil {
			return err
		}
	}
	discard(st, lock)
	return nil
}

func discard(st string, lock *os.File) {
	if lock != nil {
		lock.Close()
	}
	_ = os.RemoveAll(st)
}
