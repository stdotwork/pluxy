//go:build linux

package service

import (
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
	const want = "Environment=PATH=/home/a/.local/bin:/usr/bin:/tmp.d/bin:/usr/local/bin\n"
	if !strings.Contains(string(data), want) {
		t.Errorf("unit lacks %q:\n%s", want, data)
	}
}

func TestUnitOmitsPathWhenOnlyTransientFoldersRemain(t *testing.T) {
	u := Unit{Program: "/usr/bin/pluxy", Config: "/home/a/config.json", Path: []string{"/tmp/a", "/var/tmp/b"}}
	data, err := u.Render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "Environment=") {
		t.Errorf("unit sets an environment from temporary folders only:\n%s", data)
	}
}
