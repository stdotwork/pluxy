package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/bounded"
)

const (
	signInFileMax       = 1 << 20
	claudeCodeConfigMax = 64 << 20
	claudeCodeKeychain  = "Claude Code is signed in on this computer, in the macOS Keychain, which pluxy does not read"
)

type foundSignIn struct {
	path     []string
	provider string
	from     string
	label    string
	importer string
	client   string
}

var foundSignIns = []foundSignIn{
	{path: []string{".codex", "auth.json"}, provider: "pluxy/codex", from: "codex", label: "Codex is signed in on this computer", importer: "codex", client: "codex"},
	{path: []string{".claude", ".credentials.json"}, provider: "pluxy/claude", from: "claude-code", label: "Claude Code is signed in on this computer"},
}

func scanSignIns(home string) []management.SetupSignIn {
	return scanSignInsOn(runtime.GOOS, home)
}

func scanSignInsOn(goos, home string) []management.SetupSignIn {
	out := []management.SetupSignIn{}
	if home == "" {
		return out
	}
	for _, f := range foundSignIns {
		path := filepath.Join(append([]string{home}, f.path...)...)
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			if f.importer != "" && info.Size() <= signInFileMax && signInFileParked(path, info.Size()) {
				continue
			}
			out = append(out, management.SetupSignIn{Provider: f.provider, From: f.from, Label: f.label, Movable: f.importer != ""})
		}
	}
	if goos == "darwin" && !slices.ContainsFunc(out, func(s management.SetupSignIn) bool { return s.From == "claude-code" }) && claudeCodeAccountNamed(home) {
		out = append(out, management.SetupSignIn{Provider: "pluxy/claude", From: "claude-code", Label: claudeCodeKeychain})
	}
	return out
}

func claudeCodeAccountNamed(home string) bool {
	path := filepath.Join(home, ".claude", ".config.json")
	if _, err := os.Lstat(path); err != nil {
		path = filepath.Join(home, ".claude.json")
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := private.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, claudeCodeConfigMax))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return false
		}
		if key == "oauthAccount" {
			var account map[string]json.RawMessage
			return json.Unmarshal(value, &account) == nil && len(account) > 0
		}
	}
	return false
}

func signInNotMovable(goos, from string) error {
	if goos == "darwin" && from == "claude-code" {
		return &editError{http.StatusConflict, "unsupported", "Claude Code keeps its sign-in in the macOS Keychain, which pluxy does not read: sign in to your Claude account in pluxy instead, with pluxy account add pluxy/claude or Add an account on the panel's Accounts page"}
	}
	return &editError{http.StatusConflict, "unsupported", fmt.Sprintf("pluxy cannot take %s's sign-in yet; sign in through pluxy instead", from)}
}

func signInFileParked(path string, size int64) bool {
	f, err := private.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := bounded.ReadAllSized(f, size, signInFileMax)
	return err == nil && signInParked(data)
}

func signInParked(data []byte) bool {
	f, ok := authFields(data)
	return ok && usesAPIKey(data) && holdsTokens(f)
}

func usesAPIKey(data []byte) bool {
	f, ok := authFields(data)
	if !ok {
		return false
	}
	key, _ := f["OPENAI_API_KEY"].(string)
	return f["auth_mode"] == "apikey" || key != "" && !holdsTokens(f)
}

func holdsTokens(auth map[string]any) bool { return auth["tokens"] != nil }

func authFields(data []byte) (map[string]any, bool) {
	var f map[string]any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if d.Decode(&f) != nil || f == nil {
		return nil, false
	}
	_, err := d.Token()
	return f, errors.Is(err, io.EOF)
}

func parkedWithKey(data, signIn []byte, ours func(key string) bool) bool {
	now, ok := authFields(data)
	was, wasOK := authFields(signIn)
	if !ok || !wasOK {
		return false
	}
	if key, _ := now["OPENAI_API_KEY"].(string); now["auth_mode"] != "apikey" || key == "" || !ours(key) {
		return false
	}
	for _, f := range []map[string]any{now, was} {
		delete(f, "auth_mode")
		delete(f, "OPENAI_API_KEY")
	}
	return reflect.DeepEqual(now, was)
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

const signInTries = 3

type signInFile struct {
	data    []byte
	written time.Time
}

func readSignInFile(path string) (signInFile, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return signInFile{}, &editError{http.StatusNotFound, "not_found", "the sign-in is no longer on this computer"}
	case err != nil:
		return signInFile{}, &editError{http.StatusInternalServerError, "internal", err.Error()}
	case !info.Mode().IsRegular():
		return signInFile{}, &editError{http.StatusConflict, "conflict", path + " is not a regular file, so pluxy leaves it alone"}
	}
	f, err := private.Open(path)
	if err != nil {
		return signInFile{}, &editError{http.StatusInternalServerError, "internal", err.Error()}
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return signInFile{}, &editError{http.StatusConflict, "conflict", path + " changed while pluxy read it, so pluxy leaves it alone"}
	}
	data, err := bounded.ReadAll(f, signInFileMax)
	if errors.Is(err, bounded.ErrTooLarge) {
		return signInFile{}, &editError{http.StatusConflict, "conflict", path + " is larger than 1 MiB, so pluxy leaves it alone"}
	}
	if err != nil {
		return signInFile{}, &editError{http.StatusInternalServerError, "internal", err.Error()}
	}
	return signInFile{data: data, written: info.ModTime()}, nil
}

const signInReads = 20

var betweenSignInReads = func(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(50 * time.Millisecond):
	}
}

func readWholeSignInFile(ctx context.Context, path string) (signInFile, error) {
	for reads := 1; ; reads++ {
		f, err := readSignInFile(path)
		if err == nil && json.Valid(f.data) || isNotFound(err) || reads == signInReads || ctx.Err() != nil {
			return f, err
		}
		betweenSignInReads(ctx)
	}
}

func (c *Core) UseSignIn(ctx context.Context, m *server.Management, from string, onlyHere bool) (management.SignInMoved, error) {
	var found *foundSignIn
	for i := range foundSignIns {
		if foundSignIns[i].from == from {
			found = &foundSignIns[i]
		}
	}
	switch {
	case found == nil:
		return management.SignInMoved{}, &editError{http.StatusNotFound, "not_found", fmt.Sprintf("pluxy looks for no sign-in from %q", from)}
	case found.importer == "":
		return management.SignInMoved{}, signInNotMovable(runtime.GOOS, from)
	}
	home := userHomeDir()
	if home == "" {
		return management.SignInMoved{}, &editError{http.StatusInternalServerError, "internal", "core's home folder is not known"}
	}
	path := filepath.Join(append([]string{home}, found.path...)...)
	if err := c.homeBound.claim(ctx); err != nil {
		return management.SignInMoved{}, err
	}
	defer c.homeBound.release()
	defer c.creds.DropHolds()
	file, err := readWholeSignInFile(ctx, path)
	if err != nil {
		return management.SignInMoved{}, err
	}
	if signInParked(file.data) {
		return management.SignInMoved{}, &editError{http.StatusNotFound, "not_found",
			found.client + " already goes through pluxy: its sign-in in " + path + " is kept as it was, and pluxy holds the one that is in use"}
	}
	options := map[string]string{"only_here": strconv.FormatBool(onlyHere)}
	reply, ierr := m.ImportFile(ctx, found.importer, file.data, options, &server.SetupImport{KeepIssuedAfter: file.written})
	if ierr != nil {
		return management.SignInMoved{}, ierr
	}
	account := fmt.Sprint(reply["account"])
	left := signInLeft{account: account, client: found.client, path: path, again: "pluxy setup use-sign-in " + found.from}
	if onlyHere {
		left.again += " --only-here"
	}
	unfinished := func(problem string) (management.SignInMoved, error) {
		return management.SignInMoved{Account: account, Problem: problem, Note: c.signInNote(account, found.client, onlyHere, notConnected)}, nil
	}
	stopped := func(problem string) (management.SignInMoved, error) {
		note := c.signInNote(account, found.client, onlyHere, toolChanged)
		if note == "" && onlyHere {
			note = "account " + account + " stays on this computer, as you asked"
		}
		return management.SignInMoved{Account: account, Problem: problem, Note: note}, nil
	}
	isClientKey := func(key string) bool { return slices.Contains(c.Config().ClientKeys, key) }
	for try := 0; ; try++ {
		seen, err := readWholeSignInFile(ctx, path)
		switch {
		case isNotFound(err):
			return stopped(left.signedOut())
		case err != nil:
			return stopped(left.unusable(c.scrub(err.Error())))
		case bytes.Equal(seen.data, file.data), parkedWithKey(seen.data, file.data, isClientKey):
		case usesAPIKey(seen.data):
			return stopped(left.givenAKey())
		default:
			_, ierr := m.ImportFile(ctx, found.importer, seen.data, options, &server.SetupImport{Account: account})
			switch {
			case ierr == nil:
				file = seen
			case ierr.IDTaken:
				return stopped(left.switchedToTheSameID(c.scrub(ierr.Error())))
			case ierr.Body.Error.Code == cred.CodeDifferentAccount:
				return stopped(left.switched(c.scrub(ierr.Error())))
			case ierr.Status == http.StatusBadRequest:
				return stopped(left.unusable(c.scrub(ierr.Error())))
			default:
				return unfinished(left.renewing(found.client + " renewed the sign-in while pluxy took it, and taking the renewed one failed: " + c.scrub(ierr.Error())))
			}
		}
		if try == signInTries {
			return unfinished(left.renewing(found.client + " keeps changing " + path))
		}
		elsewhere, asked := false, false
		conn, err := c.connectClient(ctx, found.client, connectRequest{mayWrite: func(targets []toolTarget) error {
			if now, err := readSignInFile(path); err != nil || !bytes.Equal(now.data, seen.data) {
				return &editError{http.StatusConflict, "conflict", path + " changed while pluxy connected " + found.client}
			}
			elsewhere = !slices.ContainsFunc(targets, func(t toolTarget) bool { return sameFile(t.Target, path) })
			asked = true
			return nil
		}})
		after, unread := readSignInFile(path)
		same := unread == nil && bytes.Equal(after.data, seen.data)
		if err != nil {
			switch {
			case !same:
				if asked && left.settings == "" {
					left.settings = "may already point at pluxy, so it may not work"
				}
				continue
			case usesAPIKey(seen.data):
				return stopped(left.notFinished(c.scrub(err.Error())))
			}
			return unfinished(left.renewing("pluxy took the sign-in but could not point " + found.client + " at pluxy: " + c.scrub(err.Error())))
		}
		written := unread == nil && conn.Key != nil && parkedWithKey(after.data, seen.data, func(key string) bool { return c.keyID(key) == conn.Key.ID })
		if !written && !(elsewhere && same) {
			left.settings, left.written = "point at pluxy, so it may not work", true
			continue
		}
		if err := c.creds.LetGo(account); err != nil {
			log.Printf("link: account %s stays on this pluxy: %v", account, err)
		}
		return management.SignInMoved{Account: account, Connected: &conn, Note: c.signInNote(account, found.client, onlyHere, connected)}, nil
	}
}

type signInLeft struct {
	account, client, path, again string
	settings                     string
	written                      bool
}

func (l signInLeft) connect() string    { return "pluxy tool connect " + l.client }
func (l signInLeft) disconnect() string { return "pluxy tool disconnect " + l.client }

func (l signInLeft) renewing(why string) string {
	return why + "; " + l.path + " stays, so " + l.client + " and pluxy both renew the sign-in and will sign each other out: run " + l.again + " again, or sign out of " + l.client
}

func (l signInLeft) notFinished(why string) string {
	return "pluxy took the sign-in, and " + l.client + " already has pluxy's key, but connecting it did not finish: " + why + ". Run " + l.connect()
}

func (l signInLeft) switched(why string) string {
	s := l.kept("was signed in to another account", why, "the other sign-in") + " To take the other one and connect " + l.client + ", run " + l.again + " again" + l.untilThen()
	if l.written {
		s += ", and " + l.disconnect() + " puts them back"
	}
	return s
}

func (l signInLeft) switchedToTheSameID(why string) string {
	return l.kept("was signed in to another account", why, "the other sign-in") + " " +
		l.goOn(", which sets the other sign-in aside", "leave "+l.client+" as it is to use the other account without pluxy")
}

func (l signInLeft) givenAKey() string {
	return l.kept("was given an API key", "", "the key") + " " + l.goOn(", which sets the key aside", "leave "+l.client+" as it is to use the key without pluxy")
}

func (l signInLeft) signedOut() string {
	return l.client + " was signed out while pluxy took account " + l.account + ": " + l.path + " is gone. pluxy keeps account " + l.account + ". " +
		l.goOn("", "sign in to "+l.client+" again to use it without pluxy")
}

func (l signInLeft) unusable(why string) string {
	return "pluxy took account " + l.account + " and keeps it, but cannot use what is in " + l.path + " now: " + why + ". pluxy left it as it is. Put it right or remove it, then run " + l.connect() + l.untilThen()
}

func (l signInLeft) kept(what, why, other string) string {
	if why != "" {
		why = ": " + why
	}
	return l.client + " " + what + " while pluxy took account " + l.account + why +
		". pluxy keeps account " + l.account + ", did not take " + other + " and left " + l.path + " as it is."
}

func (l signInLeft) goOn(aside, without string) string {
	s := "To use " + l.client + " through pluxy, run " + l.connect() + aside
	switch {
	case l.written:
		return s + l.untilThen() + ". To use it without pluxy, run " + l.disconnect() + " and then sign in to " + l.client + " again"
	case l.settings != "":
		return s + l.untilThen()
	}
	return s + "; or " + without
}

func (l signInLeft) untilThen() string {
	if l.settings == "" {
		return ""
	}
	return "; until then " + l.client + "'s settings " + l.settings
}

type toolState int

const (
	connected toolState = iota
	notConnected
	toolChanged
)

func (c *Core) signInNote(id, client string, onlyHere bool, tool toolState) string {
	r, ok := c.creds.Record(id)
	if !ok || r.Home != "" {
		return ""
	}
	only, notMoved := c.homeBound.staysHere(r)
	keep := fmt.Sprintf("to keep the account on this computer instead, run pluxy account set %s only_here=true before it goes", id)
	switch {
	case only == nil, tool == connected && (r.Moving != nil || !*only):
		return ""
	case r.Moving != nil && tool == toolChanged:
		return fmt.Sprintf("account %s was sent to your home, which has not confirmed it yet", id)
	case r.Moving != nil:
		return fmt.Sprintf("account %s was sent to your home, which has not confirmed it yet; once it has, connect %s with pluxy tool connect %s", id, client, client)
	case !*only && tool == toolChanged:
		return fmt.Sprintf("account %s is still set to go to your home: %s; %s", id, notMoved, keep)
	case !*only:
		return fmt.Sprintf("account %s is still set to go to your home, though %s is not connected: %s. Once your home has it, connect %s with pluxy tool connect %s; %s",
			id, client, notMoved, client, client, keep)
	case onlyHere:
		return ""
	}
	return fmt.Sprintf("account %s stays on this computer; to give it to your home, which lends it to your other computers, run pluxy account set %s only_here=false", id, id)
}

func isNotFound(err error) bool {
	var ee *editError
	return errors.As(err, &ee) && ee.status == http.StatusNotFound
}

func (c *Core) handleSignIns(m *server.Management) {
	m.Handle("POST /setup/sign-ins/{from}/use", func(w http.ResponseWriter, r *http.Request) {
		var req management.UseSignInRequest
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		v, err := c.UseSignIn(r.Context(), m, r.PathValue("from"), req.OnlyHere)
		var ierr *server.ImportError
		switch {
		case errors.As(err, &ierr):
			respond.JSON(w, ierr.Status, ierr.Body)
		case err != nil:
			c.writeChangeError(w, err)
		default:
			respond.JSON(w, http.StatusOK, v)
		}
	})
}
