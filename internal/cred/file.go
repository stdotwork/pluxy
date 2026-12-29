package cred

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

type FileBackend struct {
	Dir string
}

const (
	ext         = ".json"
	tmpPrefix   = ".tmp-"
	lockName    = ".lock"
	movesName   = ".moves-taken"
	keptIDsName = ".kept-ids"
)

var beforeRoot = func(dir string) {}

func (f FileBackend) open(create bool) (*os.Root, error) {
	dir := private.Dir{Path: f.Dir, Setting: "credentials_dir", Redo: "sign the accounts in again"}
	checked, err := dir.Open(create)
	if err != nil {
		return nil, err
	}
	defer checked.Close()
	if create && runtime.GOOS != "windows" {
		if err := checked.Chmod(private.DirMode); err != nil {
			return nil, err
		}
	}
	beforeRoot(f.Dir)
	return dir.Root(checked)
}

func storeError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("credential store: %w", err)
}

func (f FileBackend) Lock() (io.Closer, error) {
	file, err := f.lock()
	if err != nil {
		return nil, storeError(err)
	}
	return file, nil
}

func (f FileBackend) lock() (*os.File, error) {
	root, err := f.open(true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := private.Create(root, f.Dir, lockName)
	if errors.Is(err, fs.ErrExist) {
		file, err = root.OpenFile(lockName, os.O_RDWR, 0)
	}
	if err != nil {
		return nil, err
	}
	ok, err := private.TryLock(file)
	if err == nil && !ok {
		err = f.inUse(file)
	}
	if err == nil {
		err = writeHolder(file)
	}
	if err == nil {
		err = removeTemps(root)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

type InUseError struct {
	Dir string
	PID int
}

func (e *InUseError) Error() string {
	holder := "another pluxy core"
	if e.PID > 0 {
		holder += fmt.Sprintf(" (process %d)", e.PID)
	}
	return fmt.Sprintf("%s is in use by %s; stop that core first, or give this one its own credentials_dir", e.Dir, holder)
}

func (f FileBackend) inUse(file *os.File) error {
	b := make([]byte, 32)
	n, _ := file.ReadAt(b, 0)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b[:n])))
	return &InUseError{Dir: f.Dir, PID: pid}
}

func writeHolder(file *os.File) error {
	if err := file.Truncate(0); err != nil {
		return err
	}
	if _, err := file.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0); err != nil {
		return err
	}
	return file.Sync()
}

func removeTemps(root *os.Root) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tmpPrefix) {
			_ = root.Remove(e.Name())
		}
	}
	return nil
}

func (f FileBackend) Load() ([]Record, []Broken, error) {
	recs, broken, err := f.load()
	return recs, broken, storeError(err)
}

func (f FileBackend) load() ([]Record, []Broken, error) {
	root, err := f.open(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return nil, nil, err
	}
	entries, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		return nil, nil, err
	}
	var out []Record
	var broken []Broken
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ext) {
			continue
		}
		b, err := f.readRecord(root, name)
		if err != nil {
			return nil, nil, err
		}
		if b == nil {
			continue
		}
		var r Record
		if err := json.Unmarshal(b, &r); err != nil {
			broken = append(broken, f.broken(name, fmt.Errorf("%s: %w", name, err)))
			continue
		}
		if r.ID+ext != name {
			broken = append(broken, f.broken(name, fmt.Errorf("%s holds account %q", name, r.ID)))
			continue
		}
		out = append(out, r)
	}
	return out, broken, nil
}

func (f FileBackend) broken(name string, err error) Broken {
	path := filepath.Join(f.Dir, name)
	log.Printf("credential store: skipped %s: %v", path, err)
	return Broken{ID: strings.TrimSuffix(name, ext), Path: path, Err: err}
}

func (f FileBackend) readRecord(root *os.Root, name string) ([]byte, error) {
	path := filepath.Join(f.Dir, name)
	skip := func(why string) ([]byte, error) {
		log.Printf("credential store: skipped %s: %s", path, why)
		return nil, nil
	}
	fi, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return skip("it is not a regular file (a link?); core reads only the record files it wrote")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if st, err := file.Stat(); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return skip("it is not a regular file (a link?); core reads only the record files it wrote")
	}
	if ok, owner, err := private.Owner(file); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	} else if !ok {
		return skip("it is owned by " + owner + ", not by this user. Take ownership of it from an elevated prompt " +
			"(for example: takeown /f \"" + path + "\"), or remove it and sign the account in again")
	}
	ok, err := private.FilePrivate(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	b, err := io.ReadAll(file)
	if err != nil || ok {
		return b, err
	}
	file.Close()
	if err := private.Write(root, f.Dir, tmpPrefix, name, b, private.WriteOptions{}); err != nil {
		return nil, fmt.Errorf("making %s private: %w", name, err)
	}
	log.Printf("credential store: made %s private: its own access list let in more than this user and SYSTEM", path)
	return b, nil
}

func (f FileBackend) Save(r Record) error {
	return storeError(f.save(r))
}

func (f FileBackend) save(r Record) error {
	if !ValidID(r.ID) {
		return fmt.Errorf("account ID %q is not valid", r.ID)
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	root, err := f.open(true)
	if err != nil {
		return err
	}
	defer root.Close()
	return private.Write(root, f.Dir, tmpPrefix, r.ID+ext, b, private.WriteOptions{})
}

func (f FileBackend) Delete(id string) error {
	return storeError(f.delete(id))
}

func (f FileBackend) delete(id string) error {
	if !ValidID(id) {
		return fmt.Errorf("account ID %q is not valid", id)
	}
	root, err := f.open(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(id + ext); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return private.SyncDir(root)
}

type movesFile struct {
	Moves []TakenMove `json:"moves"`
}

func (f FileBackend) LoadMoves() ([]TakenMove, error) {
	var file movesFile
	err := f.loadBeside(movesName, &file)
	return file.Moves, storeError(err)
}

func (f FileBackend) SaveMoves(moves []TakenMove) error {
	return storeError(f.saveBeside(movesName, movesFile{Moves: moves}))
}

type keptIDsFile struct {
	Accounts []KeptID `json:"accounts"`
}

func (f FileBackend) LoadKeptIDs() ([]KeptID, error) {
	var file keptIDsFile
	err := f.loadBeside(keptIDsName, &file)
	return file.Accounts, storeError(err)
}

func (f FileBackend) SaveKeptIDs(ids []KeptID) error {
	return storeError(f.saveBeside(keptIDsName, keptIDsFile{Accounts: ids}))
}

const pausePrefix = ".lease-pauses-"

func pauseFile(home string) string {
	return fmt.Sprintf("%s%x", pausePrefix, sha256.Sum256([]byte(home)))
}

func (f FileBackend) LoadLeasePauses(home string) (map[string]*time.Time, error) {
	var pauses map[string]*time.Time
	err := f.loadBeside(pauseFile(home), &pauses)
	return pauses, storeError(err)
}

func (f FileBackend) SaveLeasePauses(home string, pauses map[string]*time.Time) error {
	return storeError(f.saveBeside(pauseFile(home), pauses))
}

func (f FileBackend) KeepLeasePauses(home string) error {
	root, err := f.open(false)
	if err != nil {
		return storeError(err)
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return storeError(err)
	}
	keep := pauseFile(home)
	for _, e := range entries {
		suffix, ok := strings.CutPrefix(e.Name(), pausePrefix)
		if !ok || e.Name() == keep || !e.Type().IsRegular() {
			continue
		}
		if digest, err := hex.DecodeString(suffix); err == nil && len(digest) == sha256.Size {
			if err := root.Remove(e.Name()); err != nil {
				return storeError(err)
			}
		}
	}
	return nil
}

func (f FileBackend) loadBeside(name string, into any) error {
	root, err := f.open(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	path := filepath.Join(f.Dir, name)
	if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	b, err := f.readRecord(root, name)
	if err != nil {
		return err
	}
	if b == nil {
		return fmt.Errorf("%s cannot be read", path)
	}
	if err := json.Unmarshal(b, into); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func (f FileBackend) saveBeside(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	root, err := f.open(true)
	if err != nil {
		return err
	}
	defer root.Close()
	return private.Write(root, f.Dir, tmpPrefix, name, b, private.WriteOptions{})
}

func CreatePrivate(path string, b []byte) error {
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return CreatePrivateIn(root, dir, name, b)
}

func CreatePrivateIn(root *os.Root, dir, name string, b []byte) error {
	return private.Write(root, dir, tmpPrefix, name, b, private.WriteOptions{NoReplace: true})
}
