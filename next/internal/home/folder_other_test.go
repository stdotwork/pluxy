//go:build !windows

package home

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"testing"
)

func TestOpenDirRefusesAnotherUsersFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "home")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	owner := "user ID " + strconv.Itoa(os.Geteuid())
	if u, err := user.LookupId(strconv.Itoa(os.Geteuid())); err == nil && u.Username != "" {
		owner = u.Username
	}
	euid = func() int { return os.Geteuid() + 1 }
	t.Cleanup(func() { euid = os.Geteuid })
	root, err := OpenDir(dir)
	if err == nil {
		root.Close()
		t.Fatal("another user's folder was opened")
	}
	want := "not writing a config in " + dir + ": it belongs to " + owner +
		", not to you, so they could change your keys. Use a folder of your own (PLUXY_HOME or -config)."
	var refused *Refusal
	if !errors.As(err, &refused) || err.Error() != want {
		t.Errorf("error\n%v\nwant\n%s", err, want)
	}

	euid = os.Geteuid
	root, err = OpenDir(dir)
	if err != nil {
		t.Fatalf("this user's own folder: %v", err)
	}
	root.Close()
}

func TestOpenDirGroupWritable(t *testing.T) {
	for _, c := range []struct {
		name   string
		mode   os.FileMode
		groups []int
		refuse bool
	}{
		{"group-writable, the user's own group", 0o775, []int{os.Getegid()}, false},
		{"group-writable only, the user's own group", 0o770, []int{os.Getegid()}, false},
		{"group-writable, a group that is not the user's", 0o775, []int{os.Getegid() + 1}, true},
		{"world-writable, the user's own group", 0o757, []int{os.Getegid()}, true},
		{"world-writable only", 0o702, []int{os.Getegid()}, true},
		{"world and group writable", 0o777, []int{os.Getegid()}, true},
		{"not writable by others", 0o755, []int{os.Getegid() + 1}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "home")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, c.mode); err != nil {
				t.Fatal(err)
			}
			old := gids
			gids = func() []int { return c.groups }
			t.Cleanup(func() { gids = old })
			root, err := OpenDir(dir)
			if err == nil {
				root.Close()
			}
			var refused *Refusal
			if c.refuse != errors.As(err, &refused) || !c.refuse && err != nil {
				t.Errorf("mode %#o: %v, want refused %v", c.mode, err, c.refuse)
			}
		})
	}
}

func TestShellArg(t *testing.T) {
	for in, want := range map[string]string{
		"/home/ann/.local/share/pluxy":           "/home/ann/.local/share/pluxy",
		"/Users/ann/Library/Application Support": "'/Users/ann/Library/Application Support'",
		"/tmp/it's $HOME":                        `'/tmp/it'\''s $HOME'`,
	} {
		if got := shellArg(in); got != want {
			t.Errorf("shellArg(%q) = %s, want %s", in, got, want)
		}
	}
}
