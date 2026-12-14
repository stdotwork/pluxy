package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/stdotwork/pluxy/next/internal/selfupdate"
)

const installReceiptName = selfupdate.ReceiptName

func (u *uninstaller) loadInstall() {
	program, err := executable()
	if err != nil {
		return
	}
	u.install, u.installErr = selfupdate.ReadReceipt(program)
}

func (u *uninstaller) removeProgram() {
	r := u.install
	if r == nil {
		if u.installErr != nil {
			u.kept("the program", u.installErr.Error()+", so it stays: remove its folder yourself")
			return
		}
		u.removePrevious()
		return
	}
	if u.stuck || len(u.report.Failed) > 0 {
		u.kept(r.Dir, "something above could not be removed, so the program stays for you to run pluxy uninstall again")
		return
	}
	if r.Link != "" {
		u.removeLink(r)
	}
	for _, name := range slices.Concat(r.Files, []string{installReceiptName, selfupdate.PendingName}) {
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

func (u *uninstaller) removeLink(r *selfupdate.Receipt) {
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

func unpackedProgram() string {
	program, err := executable()
	if err != nil {
		return ""
	}
	if program, err = filepath.EvalSymlinks(program); err != nil || selfupdate.InDesktopApp(program) {
		return ""
	}
	if info, err := os.Stat(filepath.Join(filepath.Dir(program), selfupdate.BundledName, "index.json")); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return program
}

func keptPrevious(program string) string {
	previous := filepath.Join(filepath.Dir(program), selfupdate.PreviousName)
	if info, err := os.Lstat(filepath.Join(previous, filepath.Base(program))); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return previous
}

func (u *uninstaller) removePrevious() {
	program := unpackedProgram()
	if program == "" {
		return
	}
	u.unpacked = filepath.Dir(program)
	previous := keptPrevious(program)
	if previous == "" {
		return
	}
	if u.stuck || len(u.report.Failed) > 0 {
		u.kept(previous, "something above could not be removed, so the earlier version pluxy update kept stays with the program")
		return
	}
	if err := removeWithRetry(previous); err != nil {
		u.failed(previous, err)
		return
	}
	u.did("Removed %s, the earlier version pluxy update kept", previous)
}
