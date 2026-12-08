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
