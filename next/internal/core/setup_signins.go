package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/manage"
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

func readSignInFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, &editError{http.StatusNotFound, "not_found", "the sign-in is no longer on this computer"}
	case err != nil:
		return nil, &editError{http.StatusInternalServerError, "internal", err.Error()}
	case !info.Mode().IsRegular():
		return nil, &editError{http.StatusConflict, "conflict", path + " is not a regular file, so pluxy leaves it alone"}
	case info.Size() > signInFileMax:
		return nil, &editError{http.StatusConflict, "conflict", path + " is larger than 1 MiB, so pluxy leaves it alone"}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, &editError{http.StatusInternalServerError, "internal", err.Error()}
	}
	defer f.Close()
	data, err := bounded.ReadAll(f, signInFileMax)
	if errors.Is(err, bounded.ErrTooLarge) {
		return nil, &editError{http.StatusConflict, "conflict", path + " is larger than 1 MiB, so pluxy leaves it alone"}
	}
	if err != nil {
		return nil, &editError{http.StatusInternalServerError, "internal", err.Error()}
	}
	return data, nil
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
	data, err := readSignInFile(path)
	if err != nil {
		return management.SignInMoved{}, err
	}
	reply, ierr := m.ImportFile(ctx, found.importer, data, nil)
	if ierr != nil {
		return management.SignInMoved{}, ierr
	}
	moved := management.SignInMoved{Account: fmt.Sprint(reply["account"])}
	now, err := readSignInFile(path)
	switch {
	case err == nil && bytes.Equal(now, data):
		if err := os.Remove(path); err != nil {
			moved.Problem = "pluxy took the sign-in but could not remove " + path + ": " + err.Error() + "; remove it, so only pluxy renews the sign-in"
			return moved, nil
		}
		moved.Removed = path
	case err == nil:
		moved.Problem = path + " changed while pluxy took the sign-in, so pluxy left it; sign out of Codex, so only pluxy renews the sign-in"
		return moved, nil
	}
	conn, err := c.ConnectClient(ctx, found.client, "", "")
	if err != nil {
		moved.Problem = "pluxy took the sign-in but could not point " + found.client + " at pluxy: " + err.Error()
		return moved, nil
	}
	moved.Connected = &conn
	return moved, nil
}

func (c *Core) handleSignIns(m *server.Management) {
	m.Handle("POST /setup/sign-ins/{from}/use", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !manage.ReadOptionalJSON(w, r, &req) {
			return
		}
		v, err := c.UseSignIn(r.Context(), m, r.PathValue("from"))
		var ierr *server.ImportError
		switch {
		case errors.As(err, &ierr):
			manage.WriteJSON(w, ierr.Status, ierr.Body)
		case err != nil:
			c.writeChangeError(w, err)
		default:
			manage.WriteJSON(w, http.StatusOK, v)
		}
	})
}
