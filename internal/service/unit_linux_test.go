//go:build linux

package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnitRoundTrips(t *testing.T) {
	u := Unit{Program: "/opt/my pluxy/pluxy", Config: "/home/a/100%/$HOME/config.json", Path: []string{"/usr/bin", "relative", "/home/a/.local/bin", "/odd:dir"}, Linger: LingerByPluxy}
	data, err := u.Render()
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		`ExecStart="/opt/my pluxy/pluxy" serve -config /home/a/100%%/$$HOME/config.json` + "\n",
		`Environment=PATH=/usr/bin:/home/a/.local/bin` + "\n",
		"Restart=always\n",
		"StartLimitIntervalSec=0\n",
		"WantedBy=default.target\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("unit lacks %q:\n%s", want, text)
		}
	}
	got, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Program != u.Program || got.Config != u.Config || got.Linger != u.Linger {
		t.Errorf("parsed %+v, want %+v", got, u)
	}
}

func TestRenderRefuses(t *testing.T) {
	for _, u := range []Unit{
		{Program: "pluxy", Config: "/c.json"},
		{Program: "/p", Config: "c.json"},
		{Program: "/p\n[Service]", Config: "/c.json"},
		{Program: `/p\`, Config: "/c.json"},
	} {
		if _, err := u.Render(); err == nil {
			t.Errorf("Render(%+v) wrote a unit", u)
		}
	}
}

func TestUnitPathKeepsToolFoldersOnly(t *testing.T) {
	t.Setenv("TMPDIR", "/home/a/scratch")
	u := Unit{Program: "/usr/bin/pluxy", Config: "/home/a/config.json", Path: []string{
		"/tmp/go-build123/b001/exe",
		"/home/a/.local/bin",
		"/usr/bin",
		"/var/tmp/shell-1",
		"/run/user/1000/snap/bin",
		"/dev/shm/x",
		"/tmp.d/bin",
		"/home/a/scratch/run7/bin",
		"/usr/bin/",
		"/home/a/.local/bin",
		"/usr/local/bin",
	}}
	data, err := u.Render()
	if err != nil {
		t.Fatal(err)
	}
	const want = "Environment=PATH=/home/a/.local/bin:/usr/bin:/tmp.d/bin:/home/a/scratch/run7/bin:/usr/local/bin\n"
	if !strings.Contains(string(data), want) {
		t.Errorf("unit lacks %q:\n%s", want, data)
	}
}

func TestUnitOmitsPathWhenOnlyTransientFoldersRemain(t *testing.T) {
	u := Unit{Program: "/usr/bin/pluxy", Config: "/home/a/config.json", Path: []string{"/tmp/a", "/var/tmp/b", "/tmp/", "/run/user/1000/bin/"}}
	data, err := u.Render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "Environment=") {
		t.Errorf("unit sets an environment from temporary folders only:\n%s", data)
	}
}

func TestUnitPathKeepsEntriesAsWritten(t *testing.T) {
	dirs := []string{"/opt//tool/./bin/", "/usr//bin", "/usr/bin/", "/opt/not-installed-yet/bin", "/usr/bin"}
	const want = "/opt//tool/./bin:/usr//bin:/usr/bin:/opt/not-installed-yet/bin"
	if got := cleanPath(dirs); got != want {
		t.Errorf("cleanPath(%q) = %q, want %q", dirs, got, want)
	}
}

func TestUnitPathKeepsNeighboursOfTempRoots(t *testing.T) {
	dirs := []string{"/tmpfoo/bin", "/tmp.d/bin", "/var/tmpx/bin", "/dev/shmx/bin", "/run/user2/bin", "/var/foldersx/bin", "/private/tmpx/bin"}
	if got, want := cleanPath(dirs), strings.Join(dirs, ":"); got != want {
		t.Errorf("cleanPath(%q) = %q, want %q", dirs, got, want)
	}
}

func TestUnitPathKeepsSymlinkDotDotEntry(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"other/nested/bin", "other/bin"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "other", "nested"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	entry := root + "/alias/../bin"
	if filepath.Clean(entry) == entry {
		t.Fatalf("%q needs no cleaning, so the test would not show the change", entry)
	}
	if got := keepEntries([]string{entry}, nil); got != entry {
		t.Fatalf("keepEntries kept %q, want %q", got, entry)
	}
	intended, err := os.Stat(filepath.Join(root, "other", "bin"))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := os.Stat(entry)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(intended, resolved) {
		t.Errorf("%q does not resolve to %q", entry, filepath.Join(root, "other", "bin"))
	}
}
