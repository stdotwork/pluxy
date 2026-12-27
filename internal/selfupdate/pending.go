package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

const PendingName = ".pluxy-pending.json"

type pending struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	At     time.Time `json:"at"`
	Starts int       `json:"starts"`
}

func writePending(dir string, p pending) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return private.WritePath(filepath.Join(dir, PendingName), append(body, '\n'), private.WriteOptions{Mode: 0o644})
}

func readPending(dir string) (pending, bool, error) {
	raw, err := private.ReadFile(filepath.Join(dir, PendingName))
	if errors.Is(err, fs.ErrNotExist) {
		return pending{}, false, nil
	}
	if err != nil {
		return pending{}, false, err
	}
	var p pending
	if err := json.Unmarshal(raw, &p); err != nil || !ReleaseVersion(p.To) {
		return pending{}, false, fmt.Errorf("%s is damaged", filepath.Join(dir, PendingName))
	}
	return p, true, nil
}

func clearPending(dir string) error {
	if err := os.Remove(filepath.Join(dir, PendingName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

type Trial struct {
	dir     string
	version string
}

type Undone struct {
	From string
	To   string
	At   time.Time
}

func Start(ctx context.Context, program, version string) (*Trial, *Undone, error) {
	resolved, not, err := check(program, version)
	if err != nil || not != nil {
		return nil, nil, err
	}
	dir := filepath.Dir(resolved)
	p, ok, err := readPending(dir)
	if err != nil {
		return nil, nil, errors.Join(err, clearPending(dir))
	}
	switch {
	case !ok:
		return nil, nil, nil
	case p.To != version:
		return nil, nil, clearPending(dir)
	case p.Starts == 0:
		p.Starts = 1
		if err := writePending(dir, p); err != nil {
			return nil, nil, err
		}
		return &Trial{dir: dir, version: version}, nil, nil
	}
	in, err := Find(resolved, version)
	if err != nil {
		return nil, nil, err
	}
	to, err := Rollback(ctx, in)
	if errors.Is(err, ErrNoPrevious) {
		err = errors.Join(err, clearPending(dir))
	}
	if err != nil && to == "" {
		return nil, nil, fmt.Errorf("pluxy %s did not keep running after the update, and the earlier version cannot go back in place: %w", version, err)
	}
	return nil, &Undone{From: version, To: to, At: time.Now().UTC()}, err
}

func (t *Trial) Confirm() error {
	p, ok, err := readPending(t.dir)
	if err != nil || !ok || p.To != t.version {
		return err
	}
	return clearPending(t.dir)
}

func (t *Trial) Release() error {
	p, ok, err := readPending(t.dir)
	if err != nil || !ok || p.To != t.version || p.Starts == 0 {
		return err
	}
	p.Starts = 0
	return writePending(t.dir, p)
}
