package home

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func abs(p string) string {
	if runtime.GOOS == "windows" {
		return "C:" + filepath.FromSlash(p)
	}
	return p
}

func TestDir(t *testing.T) {
	for _, c := range []struct {
		name, goos string
		env        map[string]string
		want, err  string
	}{
		{name: "linux default", goos: "linux", env: map[string]string{"HOME": abs("/home/ann")}, want: abs("/home/ann/.local/share/pluxy")},
		{name: "linux XDG_DATA_HOME", goos: "linux", env: map[string]string{"HOME": abs("/home/ann"), "XDG_DATA_HOME": abs("/data/ann")}, want: abs("/data/ann/pluxy")},
		{name: "linux relative XDG_DATA_HOME", goos: "linux", env: map[string]string{"HOME": abs("/home/ann"), "XDG_DATA_HOME": "data"}, want: abs("/home/ann/.local/share/pluxy")},
		{name: "freebsd default", goos: "freebsd", env: map[string]string{"HOME": abs("/home/ann")}, want: abs("/home/ann/.local/share/pluxy")},
		{name: "macOS", goos: "darwin", env: map[string]string{"HOME": abs("/Users/ann"), "XDG_DATA_HOME": abs("/data/ann")}, want: abs("/Users/ann/Library/Application Support/pluxy")},
		{name: "windows", goos: "windows", env: map[string]string{"LOCALAPPDATA": abs("/la"), "HOME": abs("/home/ann")}, want: abs("/la/pluxy")},
		{name: "PLUXY_HOME", goos: "linux", env: map[string]string{"HOME": abs("/home/ann"), "PLUXY_HOME": abs("/srv/pluxy/")}, want: abs("/srv/pluxy")},
		{name: "PLUXY_HOME on macOS", goos: "darwin", env: map[string]string{"PLUXY_HOME": abs("/srv/pluxy")}, want: abs("/srv/pluxy")},
		{name: "relative PLUXY_HOME", goos: "linux", env: map[string]string{"HOME": abs("/home/ann"), "PLUXY_HOME": "pluxy"}, err: `PLUXY_HOME="pluxy" is not an absolute path`},
		{name: "relative PLUXY_HOME with a backslash", goos: "windows", env: map[string]string{"LOCALAPPDATA": abs("/la"), "PLUXY_HOME": `pluxy\home`}, err: `PLUXY_HOME="pluxy\home" is not an absolute path`},
		{name: "no HOME", goos: "linux", env: map[string]string{}, err: "$HOME is not set"},
		{name: "relative HOME", goos: "darwin", env: map[string]string{"HOME": "ann"}, err: "$HOME is not set to an absolute path"},
		{name: "no LOCALAPPDATA", goos: "windows", env: map[string]string{"HOME": abs("/home/ann")}, err: "LOCALAPPDATA"},
	} {
		got, err := dir(c.goos, func(k string) string { return c.env[k] })
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s: %q, %v; want the error %q", c.name, got, err, c.err)
		case c.err != "" && !strings.Contains(err.Error(), "set PLUXY_HOME") && !strings.HasPrefix(err.Error(), "PLUXY_HOME"):
			t.Errorf("%s: %v; want it to say PLUXY_HOME names the folder instead", c.name, err)
		case c.err == "" && (err != nil || got != c.want):
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func TestAppCoreConfig(t *testing.T) {
	for _, c := range []struct {
		goos string
		env  map[string]string
		want string
	}{
		{"linux", map[string]string{"HOME": abs("/home/ann"), "PLUXY_HOME": abs("/srv/pluxy")}, abs("/home/ann/.local/share/dev.pluxy.desktop/core/config.json")},
		{"linux", map[string]string{"HOME": abs("/home/ann"), "XDG_DATA_HOME": abs("/data/ann")}, abs("/data/ann/dev.pluxy.desktop/core/config.json")},
		{"darwin", map[string]string{"HOME": abs("/Users/ann")}, abs("/Users/ann/Library/Application Support/dev.pluxy.desktop/core/config.json")},
		{"windows", map[string]string{"LOCALAPPDATA": abs("/la")}, abs("/la/dev.pluxy.desktop/core/config.json")},
	} {
		if got, err := appCoreConfig(c.goos, func(k string) string { return c.env[k] }); err != nil || got != c.want {
			t.Errorf("%s %v: %q, %v; want %q", c.goos, c.env, got, err, c.want)
		}
	}
}
