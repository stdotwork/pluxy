package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const installReceiptName = "install.json"

type installReceipt struct {
	Format   int      `json:"format"`
	Version  string   `json:"version"`
	Platform string   `json:"platform"`
	Dir      string   `json:"dir"`
	Program  string   `json:"program"`
	Link     string   `json:"link"`
	Files    []string `json:"files"`
}

func readInstallReceipt(program string) (*installReceipt, error) {
	program, err := filepath.EvalSymlinks(program)
	if err != nil {
		return nil, nil
	}
	dir := filepath.Dir(program)
	raw, err := private.ReadFile(filepath.Join(dir, installReceiptName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r installReceipt
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s is not readable: %w", installReceiptName, err)
	}
	if r.Format != 1 {
		return nil, fmt.Errorf("%s has format %d, which this pluxy does not read", installReceiptName, r.Format)
	}
	if r.Dir != dir || r.Program != program {
		return nil, fmt.Errorf("%s was written for %s, not for this program in %s", installReceiptName, r.Program, dir)
	}
	if r.Link != "" && !filepath.IsAbs(r.Link) {
		return nil, fmt.Errorf("%s names the link %q, which is not an absolute path", installReceiptName, r.Link)
	}
	for _, name := range r.Files {
		if name == "" || name != filepath.Base(name) || !filepath.IsLocal(name) {
			return nil, fmt.Errorf("%s lists %q, which is not a file in %s", installReceiptName, name, dir)
		}
	}
	return &r, nil
}

func (u *uninstaller) loadInstall() {
	program, err := executable()
	if err != nil {
		return
	}
	u.install, u.installErr = readInstallReceipt(program)
}

func (u *uninstaller) removeProgram() {
	r := u.install
	if r == nil {
		if u.installErr != nil {
			u.kept("the program", u.installErr.Error()+", so it stays: remove its folder yourself")
		}
		return
	}
	if u.stuck || len(u.report.Failed) > 0 {
		u.kept(r.Dir, "something above could not be removed, so the program stays for you to run pluxy uninstall again")
		return
	}
	if r.Link != "" {
		u.removeLink(r)
	}
	for _, name := range slices.Concat(r.Files, []string{installReceiptName}) {
		path := filepath.Join(r.Dir, name)
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := removeWithRetry(path); err != nil {
			u.failed(path, err)
			return
		}
	}
	u.did("Removed the program %s and its files in %s", r.Program, r.Dir)
	u.programRemoved = true
	if err := os.Remove(r.Dir); err == nil {
		u.did("Removed the folder %s", r.Dir)
	} else if entries, rerr := os.ReadDir(r.Dir); rerr == nil && len(entries) > 0 {
		u.kept(r.Dir, fmt.Sprintf("the folder holds %d other files, which install.sh did not put there", len(entries)))
	}
}

func (u *uninstaller) removeLink(r *installReceipt) {
	info, err := os.Lstat(r.Link)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		u.failed(r.Link, err)
		return
	}
	target, terr := os.Readlink(r.Link)
	if info.Mode()&fs.ModeSymlink == 0 || terr != nil || target != r.Program {
		u.kept(r.Link, "it is not the link install.sh made to "+r.Program+", so remove it yourself if it is pluxy's")
		return
	}
	if err := os.Remove(r.Link); err != nil {
		u.failed(r.Link, err)
		return
	}
	u.did("Removed the link %s", r.Link)
}
