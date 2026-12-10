package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

const signInFileMax = 1 << 20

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
	out := []management.SetupSignIn{}
	if home == "" {
		return out
	}
	for _, f := range foundSignIns {
		info, err := os.Stat(filepath.Join(append([]string{home}, f.path...)...))
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			out = append(out, management.SetupSignIn{Provider: f.provider, From: f.from, Label: f.label, Movable: f.importer != ""})
		}
	}
	return out
}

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

func (c *Core) UseSignIn(ctx context.Context, m *server.Management, from string) (management.SignInMoved, error) {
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
		return management.SignInMoved{}, &editError{http.StatusConflict, "unsupported", fmt.Sprintf("pluxy cannot take %s's sign-in yet; sign in through pluxy instead", from)}
	}
	home := userHomeDir()
	if home == "" {
		return management.SignInMoved{}, &editError{http.StatusInternalServerError, "internal", "core's home folder is not known"}
	}
	path := filepath.Join(append([]string{home}, found.path...)...)
	file, err := readSignInFile(path)
	if err != nil {
		return management.SignInMoved{}, err
	}
	reply, ierr := m.ImportFile(ctx, found.importer, file.data, nil, file.written)
	if ierr != nil {
		return management.SignInMoved{}, ierr
	}
	moved := management.SignInMoved{Account: fmt.Sprint(reply["account"])}
	left := func(why string) (management.SignInMoved, error) {
		moved.Problem = why + "; " + path + " stays, so " + found.client + " and pluxy both renew the sign-in and will sign each other out: press again, or sign out of " + found.client
		return moved, nil
	}
	unchanged := func() (bool, error) {
		now, err := readSignInFile(path)
		if err != nil {
			return false, err
		}
		if !bytes.Equal(now.data, file.data) {
			file = now
			return false, nil
		}
		return true, nil
	}
	gone := false
	for renewed := false; ; renewed = true {
		same, err := unchanged()
		if isNotFound(err) {
			gone = true
			break
		}
		if err != nil {
			return left("pluxy took the sign-in but could not read " + path + " again: " + c.scrub(err.Error()))
		}
		if same {
			break
		}
		if renewed {
			return left(found.client + " keeps changing " + path)
		}
		if _, ierr := m.ImportFile(ctx, found.importer, file.data, nil, time.Time{}); ierr != nil {
			return left(found.client + " renewed the sign-in while pluxy took it, and taking the renewed one failed: " + c.scrub(ierr.Error()))
		}
	}
	conn, err := c.ConnectClient(ctx, found.client, "", "")
	if err != nil {
		return left("pluxy took the sign-in but could not point " + found.client + " at pluxy: " + c.scrub(err.Error()))
	}
	moved.Connected = &conn
	if gone {
		return moved, nil
	}
	if same, err := unchanged(); err != nil || !same {
		return left(found.client + " changed " + path + " while pluxy pointed it at pluxy")
	}
	if err := os.Remove(path); err != nil {
		return left("pluxy took the sign-in and pointed " + found.client + " at pluxy, but could not remove the file: " + c.scrub(err.Error()))
	}
	moved.Removed = path
	return moved, nil
}

func isNotFound(err error) bool {
	var ee *editError
	return errors.As(err, &ee) && ee.status == http.StatusNotFound
}

func (c *Core) handleSignIns(m *server.Management) {
	m.Handle("POST /setup/sign-ins/{from}/use", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		v, err := c.UseSignIn(r.Context(), m, r.PathValue("from"))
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
