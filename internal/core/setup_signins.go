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
			if b, err := private.ReadFile(path); f.importer != "" && err == nil && info.Size() <= signInFileMax && signInParked(b) {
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

func signInParked(data []byte) bool {
	var f struct {
		Tokens json.RawMessage `json:"tokens"`
	}
	return usesAPIKey(data) && json.Unmarshal(data, &f) == nil && len(f.Tokens) > 0 && string(f.Tokens) != "null"
}

func usesAPIKey(data []byte) bool {
	var f struct {
		AuthMode string `json:"auth_mode"`
	}
	return json.Unmarshal(data, &f) == nil && f.AuthMode == "apikey"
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
	file, err := readSignInFile(path)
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
	moved := management.SignInMoved{Account: fmt.Sprint(reply["account"])}
	again := "pluxy setup use-sign-in " + found.from
	if onlyHere {
		again += " --only-here"
	}
	left := func(why string) (management.SignInMoved, error) {
		moved.Note = c.signInNote(moved.Account, found.client, onlyHere, false)
		moved.Problem = why + "; " + path + " stays, so " + found.client + " and pluxy both renew the sign-in and will sign each other out: run " + again + " again, or sign out of " + found.client
		return moved, nil
	}
	pointed := false
	switched := func(why string) (management.SignInMoved, error) {
		moved.Note = c.signInNote(moved.Account, found.client, onlyHere, false)
		if moved.Note == "" && onlyHere {
			moved.Note = "account " + moved.Account + " stays on this computer, as you asked"
		}
		moved.Problem = found.client + " was signed in to another account while pluxy took account " + moved.Account + ": " + why +
			". pluxy keeps account " + moved.Account + ", did not take the other sign-in and left " + path + " as it is. To take the other one and connect " + found.client + ", run " + again + " again"
		if pointed {
			moved.Problem += "; until then " + found.client + "'s settings point at pluxy and may not work with that sign-in, and pluxy tool disconnect " + found.client + " puts them back"
		}
		return moved, nil
	}
	now := func() (signInFile, error) {
		f, err := readSignInFile(path)
		if isNotFound(err) {
			return signInFile{}, nil
		}
		return f, err
	}
	for range signInTries {
		seen, err := now()
		if err != nil {
			return left("pluxy took the sign-in but could not read " + path + " again: " + c.scrub(err.Error()))
		}
		if seen.data != nil && !bytes.Equal(seen.data, file.data) {
			_, ierr := m.ImportFile(ctx, found.importer, seen.data, options, &server.SetupImport{Account: moved.Account})
			switch {
			case ierr != nil && ierr.Body.Error.Code == cred.CodeDifferentAccount:
				return switched(c.scrub(ierr.Error()))
			case ierr != nil:
				return left(found.client + " renewed the sign-in while pluxy took it, and taking the renewed one failed: " + c.scrub(ierr.Error()))
			}
			file = seen
		}
		conn, err := c.connectClientIf(ctx, found.client, "", "", nil, func() error {
			if f, err := now(); err != nil || !bytes.Equal(f.data, seen.data) {
				return &editError{http.StatusConflict, "conflict", path + " changed while pluxy connected " + found.client}
			}
			return nil
		})
		if after, unread := now(); unread == nil && after.data != nil && !usesAPIKey(after.data) && !bytes.Equal(after.data, seen.data) {
			pointed = pointed || err == nil
			continue
		}
		if err != nil {
			return left("pluxy took the sign-in but could not point " + found.client + " at pluxy: " + c.scrub(err.Error()))
		}
		moved.Connected = &conn
		if err := c.creds.LetGo(moved.Account); err != nil {
			log.Printf("link: account %s stays on this pluxy: %v", moved.Account, err)
		}
		moved.Note = c.signInNote(moved.Account, found.client, onlyHere, true)
		return moved, nil
	}
	return left(found.client + " keeps changing " + path)
}

func (c *Core) signInNote(id, client string, onlyHere, connected bool) string {
	r, ok := c.creds.Record(id)
	if !ok || r.Home != "" {
		return ""
	}
	only, notMoved := c.homeBound.staysHere(r)
	switch {
	case only == nil, connected && (r.Moving != nil || !*only):
		return ""
	case r.Moving != nil:
		return fmt.Sprintf("account %s was sent to your home, which has not confirmed it yet; once it has, connect %s with pluxy tool connect %s", id, client, client)
	case !*only:
		return fmt.Sprintf("account %s is still set to go to your home, though %s is not connected: %s. Once the home has it, connect %s with pluxy tool connect %s; to keep the account on this computer instead, run pluxy account set %s only_here=true before it goes",
			id, client, notMoved, client, client, id)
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
