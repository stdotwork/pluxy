package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/keptfile"
	"github.com/stdotwork/pluxy/internal/legacy"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const siwcPart = "siwc"

var sharedLoginTypes = []string{"claude", "codex", "xai", "antigravity", "kimi", "kimi-ai"}

type switchAccount struct {
	File string `json:"file"`
	ID   string `json:"id"`
	Part string `json:"part,omitempty"`
	Seen string `json:"seen"`
}

func (a switchAccount) same(b switchAccount) bool {
	return a.File == b.File && a.Part == b.Part && strings.EqualFold(a.ID, b.ID)
}

type linkedLogin struct {
	switchAccount
	known bool
	file  protocol.Credential
}

func linkedAccounts(ls []linkedLogin) []switchAccount {
	out := make([]switchAccount, len(ls))
	for i, l := range ls {
		out[i] = l.switchAccount
	}
	return out
}

func accountIDs(as []switchAccount) []string {
	out := make([]string, len(as))
	for i, a := range as {
		out[i] = a.ID
	}
	return out
}

func (c *Core) credRecord(id string) (cred.Record, bool) {
	for _, r := range c.creds.Records() {
		if r.ID == id {
			return r, true
		}
	}
	return cred.Record{}, false
}

func (c *Core) linkLogins(dir string, known []switchAccount) ([]linkedLogin, []string, error) {
	names, err := legacy.AuthFiles(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	raw := map[string]map[string]any{}
	data := map[string][]byte{}
	for _, name := range names {
		m, b, err := readAuthJSON(dir, name)
		if err != nil {
			continue
		}
		typ, _ := m["type"].(string)
		if slices.Contains(sharedLoginTypes, strings.ToLower(strings.TrimSpace(typ))) {
			raw[name], data[name] = m, b
		}
	}
	files, _, err := legacy.ReadAuthFiles(names, func(name string) ([]byte, error) {
		if b, ok := data[name]; ok {
			return b, nil
		}
		return nil, fs.ErrNotExist
	}, legacy.ImportOptions{}, time.Now())
	if err != nil {
		return nil, nil, err
	}
	var out []linkedLogin
	var notes []string
	for _, f := range files {
		part := ""
		if isSIWC(f.Record.Credential) {
			part = siwcPart
		}
		r, ok := c.credRecord(f.Record.ID)
		ok = ok && sameProvider(r, f.Record)
		if !ok || !sameLogin(r.Credential, f.Record.Credential) {
			if h, held := c.signInHolder(f.Record); held {
				r, ok = h, true
			} else if k, off := c.turnedOffFor(f, part, known); off {
				r, ok = k, true
			}
		}
		if !ok {
			continue
		}
		access, refresh := fileLogin(raw[f.File], part)
		a := switchAccount{File: f.File, ID: r.ID, Part: part, Seen: fingerprint(access, refresh)}
		wasOurs := slices.ContainsFunc(known, a.same)
		if !wasOurs && !sameLogin(r.Credential, f.Record.Credential) {
			notes = append(notes, fmt.Sprintf("The account %s and the auth file %s hold different sign-ins, so pluxy leaves the file to CLIProxyAPI and the account as it is.", r.ID, f.File))
			continue
		}
		out = append(out, linkedLogin{switchAccount: a, known: wasOurs, file: f.Record.Credential})
	}
	return out, notes, nil
}

func sameProvider(r, file cred.Record) bool {
	return r.Extension == file.Extension && r.Credential.Kind == protocol.CredentialOAuth
}

func (c *Core) signInHolder(file cred.Record) (cred.Record, bool) {
	for _, r := range c.creds.Records() {
		if sameProvider(r, file) && sameLogin(r.Credential, file.Credential) {
			return r, true
		}
	}
	return cred.Record{}, false
}

func (c *Core) turnedOffFor(f legacy.AuthFile, part string, known []switchAccount) (cred.Record, bool) {
	i := slices.IndexFunc(known, func(k switchAccount) bool { return k.File == f.File && k.Part == part })
	if i < 0 {
		return cred.Record{}, false
	}
	r, ok := c.credRecord(known[i].ID)
	return r, ok && sameProvider(r, f.Record)
}

func sameLogin(a, b protocol.Credential) bool {
	return (a.AccessToken != "" || a.RefreshToken != "") && a.AccessToken == b.AccessToken && a.RefreshToken == b.RefreshToken
}

func isSIWC(c protocol.Credential) bool {
	var d map[string]any
	if len(c.Data) == 0 || json.Unmarshal(c.Data, &d) != nil {
		return false
	}
	on, _ := d["siwc"].(bool)
	return on
}

func fingerprint(access, refresh string) string {
	sum := sha256.Sum256([]byte(access + "\x00" + refresh))
	return hex.EncodeToString(sum[:])
}

func (c *Core) switchBackFile() *keptfile.File {
	return keptfile.New(filepath.Join(StateDir(c.opts.ConfigPath), switchBackName), "sign-ins turned off in CLIProxyAPI", "pluxy no longer turns those on again",
		func(b []byte) error {
			var off map[string][]switchAccount
			if err := json.Unmarshal(b, &off); err != nil {
				return err
			}
			if off == nil {
				return errors.New("it holds no list")
			}
			return nil
		})
}

func (c *Core) loadTurnedOff() map[string][]switchAccount {
	out := map[string][]switchAccount{}
	if b, err := c.switchBackFile().Load(); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func (c *Core) saveTurnedOff(off map[string][]switchAccount) error {
	if len(off) == 0 {
		return c.switchBackFile().Remove()
	}
	return c.switchBackFile().SaveJSON(off)
}

func (c *Core) turnOffShared(ctx context.Context, authDir string, accounts []switchAccount) ([]string, error) {
	var off []switchAccount
	for _, a := range accounts {
		cur, ok := c.credRecord(a.ID)
		if !ok || cur.Disabled {
			continue
		}
		if _, err := c.creds.SetDisabled(a.ID, true); errors.Is(err, cred.ErrNotFound) {
			continue
		} else if err != nil {
			return accountIDs(off), err
		}
		off = append(off, a)
	}
	if len(off) > 0 {
		back := c.loadTurnedOff()
		list := back[authDir]
		for _, a := range off {
			if !slices.ContainsFunc(list, a.same) {
				list = append(list, a)
			}
		}
		back[authDir] = list
		if err := c.saveTurnedOff(back); err != nil {
			return accountIDs(off), err
		}
	}
	for _, a := range accounts {
		if err := c.creds.Settle(ctx, a.ID); err != nil {
			return accountIDs(off), err
		}
	}
	return accountIDs(off), nil
}

func (c *Core) sharedToTurnOn(known []switchAccount, linked []linkedLogin) (on, stayOff []switchAccount) {
	for _, k := range known {
		cur, ok := c.credRecord(k.ID)
		if !ok || !cur.Disabled {
			continue
		}
		if slices.ContainsFunc(linked, func(l linkedLogin) bool { return l.known && l.same(k) }) {
			on = append(on, k)
		} else {
			stayOff = append(stayOff, k)
		}
	}
	return on, stayOff
}

func stayOffNotes(stayOff []switchAccount) []string {
	var notes []string
	for _, k := range stayOff {
		notes = append(notes, fmt.Sprintf("The account %s stays off: CLIProxyAPI's auth file %s no longer holds its sign-in. Turn it on in pluxy if its sign-in still works.", k.ID, k.File))
	}
	return notes
}

func (c *Core) turnOnShared(ctx context.Context, authDir string, known []switchAccount, linked []linkedLogin) ([]string, []string, error) {
	turnOn, keep := c.sharedToTurnOn(known, linked)
	notes := stayOffNotes(keep)
	var on []string
	for _, k := range turnOn {
		l := linked[slices.IndexFunc(linked, func(l linkedLogin) bool { return l.known && l.same(k) })]
		if err := c.creds.Settle(ctx, l.ID); err != nil {
			return on, notes, err
		}
		if cur, ok := c.credRecord(l.ID); ok && !sameLogin(cur.Credential, l.file) {
			if _, err := c.creds.Adopt(l.ID, l.file); err != nil {
				return on, notes, err
			}
		}
		if _, err := c.creds.SetDisabled(l.ID, false); err != nil {
			return on, notes, err
		}
		on = append(on, l.ID)
	}
	back := c.loadTurnedOff()
	if _, ok := back[authDir]; ok || len(keep) > 0 {
		delete(back, authDir)
		if len(keep) > 0 {
			back[authDir] = keep
		}
		if err := c.saveTurnedOff(back); err != nil {
			return on, notes, err
		}
	}
	return on, notes, nil
}

func (c *Core) turnOnAgain(authDir string, ids []string) ([]string, error) {
	var on []string
	for _, id := range ids {
		if _, err := c.creds.SetDisabled(id, false); errors.Is(err, cred.ErrNotFound) {
			continue
		} else if err != nil {
			return on, err
		}
		on = append(on, id)
	}
	back := c.loadTurnedOff()
	list := slices.DeleteFunc(back[authDir], func(a switchAccount) bool { return slices.Contains(on, a.ID) })
	delete(back, authDir)
	if len(list) > 0 {
		back[authDir] = list
	}
	return on, c.saveTurnedOff(back)
}

type handBackItem struct {
	switchAccount
	changed bool
	renewed bool
}

type handBackPlan []handBackItem

func (p handBackPlan) count(pick func(handBackItem) bool) int {
	files := map[string]bool{}
	for _, i := range p {
		if pick(i) {
			files[i.File] = true
		}
	}
	return len(files)
}

func (p handBackPlan) files() int { return p.count(func(handBackItem) bool { return true }) }

func (p handBackPlan) renewed() int { return p.count(func(i handBackItem) bool { return i.renewed }) }

func (p handBackPlan) changedSince() int {
	return p.count(func(i handBackItem) bool { return i.changed })
}

func (c *Core) planHandBack(rec *switchRecord) (handBackPlan, error) {
	if len(rec.Accounts) == 0 {
		return nil, nil
	}
	plan := make(handBackPlan, len(rec.Accounts))
	for i, a := range rec.Accounts {
		item := handBackItem{switchAccount: a}
		m, _, err := readAuthJSON(rec.AuthDir, a.File)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			item.changed = true
		case err != nil:
			return nil, fmt.Errorf("%s: %w", filepath.Join(rec.AuthDir, a.File), err)
		default:
			access, refresh := fileLogin(m, a.Part)
			item.changed = fingerprint(access, refresh) != a.Seen
			if cur, ok := c.credRecord(a.ID); ok && !item.changed {
				item.renewed = access != cur.Credential.AccessToken || refresh != cur.Credential.RefreshToken
			}
		}
		plan[i] = item
	}
	return plan, nil
}

func (c *Core) handLoginsBack(rec *switchRecord, plan handBackPlan) (int, error) {
	backup := filepath.Join(StateDir(c.opts.ConfigPath), switchBackupDir)
	saved, written := map[string]bool{}, map[string]bool{}
	for _, item := range plan {
		if item.changed {
			continue
		}
		cur, ok := c.credRecord(item.ID)
		if !ok {
			continue
		}
		path := filepath.Join(rec.AuthDir, item.File)
		f, err := openAuthFile(rec.AuthDir, item.File)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return len(written), fmt.Errorf("%s: %w", path, err)
		}
		m, b, info, err := f.read()
		if err != nil {
			f.Close()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return len(written), fmt.Errorf("%s: %w", path, err)
		}
		access, refresh := fileLogin(m, item.Part)
		if fingerprint(access, refresh) != item.Seen || access == cur.Credential.AccessToken && refresh == cur.Credential.RefreshToken {
			f.Close()
			continue
		}
		err = func() error {
			defer f.Close()
			if !saved[item.File] {
				saveAs := filepath.Join(backup, item.File)
				if err := os.MkdirAll(filepath.Dir(saveAs), 0o700); err != nil {
					return err
				}
				if err := private.WritePath(saveAs, b, private.WriteOptions{Mode: 0o600}); err != nil {
					return err
				}
				saved[item.File] = true
			}
			setLogin(m, item.Part, cur.Credential)
			next, err := json.MarshalIndent(m, "", "  ")
			if err != nil {
				return err
			}
			if err := f.write(append(next, '\n'), info.Mode().Perm()); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			return nil
		}()
		if err != nil {
			return len(written), err
		}
		written[item.File] = true
		for i := range rec.Accounts {
			if rec.Accounts[i].same(item.switchAccount) {
				rec.Accounts[i].Seen = fingerprint(fileLogin(m, item.Part))
			}
		}
	}
	return len(written), nil
}

type authFile struct {
	root   *os.Root
	folder string
	name   string
	linked bool
}

func openAuthFile(dir, name string) (*authFile, error) {
	if !filepath.IsLocal(name) || !strings.HasSuffix(strings.ToLower(name), ".json") {
		return nil, fmt.Errorf("%q is not an auth file name", name)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	sub := filepath.Dir(name)
	if sub != "." {
		top := root
		root, err = top.OpenRoot(sub)
		top.Close()
		if err != nil {
			return nil, err
		}
	}
	return &authFile{root: root, folder: filepath.Join(dir, sub), name: filepath.Base(name)}, nil
}

func (a *authFile) Close() error { return a.root.Close() }

func (a *authFile) write(data []byte, mode fs.FileMode) error {
	if a.linked {
		mode = private.FileMode
	}
	return private.Write(a.root, a.folder, "."+a.name+".", a.name, data, private.WriteOptions{Mode: mode})
}

func readAuthJSON(dir, name string) (map[string]any, []byte, error) {
	f, err := openAuthFile(dir, name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	m, b, _, err := f.read()
	return m, b, err
}

func (a *authFile) read() (map[string]any, []byte, fs.FileInfo, error) {
	root, name := a.root, a.name
	before, err := root.Lstat(name)
	if err != nil {
		return nil, nil, nil, err
	}
	var f *os.File
	want := before
	switch {
	case before.Mode().IsRegular():
		f, err = root.Open(name)
	case before.Mode()&fs.ModeSymlink != 0:
		a.linked = true
		if want, err = os.Stat(filepath.Join(a.folder, name)); err != nil {
			return nil, nil, nil, err
		}
		if !want.Mode().IsRegular() {
			return nil, nil, nil, fmt.Errorf("%s is not a plain file", name)
		}
		f, err = private.Open(filepath.Join(a.folder, name))
	default:
		return nil, nil, nil, fmt.Errorf("%s is not a plain file", name)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil {
		return nil, nil, nil, err
	}
	if !os.SameFile(want, after) {
		return nil, nil, nil, fmt.Errorf("%s changed while pluxy read it", name)
	}
	b, err := bounded.ReadAll(f, legacy.MaxAuthFile)
	if err != nil {
		return nil, nil, nil, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil {
		return nil, nil, nil, err
	}
	if m == nil {
		return nil, nil, nil, fmt.Errorf("%s is not a JSON object", name)
	}
	return m, b, after, nil
}

func loginSection(m map[string]any, part string) map[string]any {
	if part != siwcPart {
		return m
	}
	s, ok := m[siwcPart].(map[string]any)
	if !ok {
		s = map[string]any{}
		m[siwcPart] = s
	}
	return s
}

func fileLogin(m map[string]any, part string) (access, refresh string) {
	if part == siwcPart {
		if _, ok := m[siwcPart].(map[string]any); !ok {
			return "", ""
		}
	}
	s := loginSection(m, part)
	text := func(k string) string {
		v, _ := s[k].(string)
		return strings.TrimSpace(v)
	}
	access = text("access_token")
	if access == "" && part == siwcPart {
		access = text("access")
	}
	return access, text("refresh_token")
}

func setLogin(m map[string]any, part string, cur protocol.Credential) {
	s := loginSection(m, part)
	accessKey := "access_token"
	if _, has := s[accessKey]; !has && part == siwcPart {
		if _, old := s["access"]; old {
			accessKey = "access"
		}
	}
	s[accessKey] = cur.AccessToken
	s["refresh_token"] = cur.RefreshToken
	if cur.ExpiresAt > 0 {
		expiresKey := "expired"
		if _, has := s[expiresKey]; !has && part == siwcPart {
			expiresKey = "expires_at"
		}
		s[expiresKey] = time.Unix(cur.ExpiresAt, 0).UTC().Format(time.RFC3339)
	}
	if part == "" {
		s["last_refresh"] = time.Now().UTC().Format(time.RFC3339)
	}
	var data map[string]any
	if len(cur.Data) > 0 && json.Unmarshal(cur.Data, &data) == nil {
		for _, k := range []string{"id_token", "account_id"} {
			if v, ok := data[k].(string); ok && v != "" {
				if _, had := s[k]; had {
					s[k] = v
				}
			}
		}
	}
}
