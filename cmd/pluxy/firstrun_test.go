package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeListenFlags(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want listenFlag
		fail string
	}{
		{"none", nil, listenFlag{}, ""},
		{"a port", []string{"-port", "7600"}, listenFlag{port: 7600, portSet: true}, ""},
		{"a free port", []string{"-port", "0"}, listenFlag{port: 0, portSet: true}, ""},
		{"an address", []string{"-listen", "0.0.0.0:7600"}, listenFlag{host: "0.0.0.0", port: 7600, portSet: true}, ""},
		{"an IPv6 address", []string{"--listen", "[::1]:7600"}, listenFlag{host: "::1", port: 7600, portSet: true}, ""},
		{"both", []string{"-port", "7600", "-listen", "127.0.0.1:7601"}, listenFlag{}, "--listen or --port, not both"},
		{"a port over 65535", []string{"-port", "70000"}, listenFlag{}, "--port must be between 0 and 65535"},
		{"a negative port", []string{"-port", "-1"}, listenFlag{}, "--port must be between 0 and 65535"},
		{"an address without a port", []string{"-listen", "127.0.0.1"}, listenFlag{}, "is not an IP address and port"},
		{"a host name", []string{"-listen", "localhost:7600"}, listenFlag{}, "is not an IP address and port"},
		{"a port with an inherited socket", []string{"-port", "7600", "-listen-fd", "3"}, listenFlag{}, "--listen-fd serves on a socket already open"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got serveOptions
			started := false
			var out, errOut bytes.Buffer
			code := runServe(c.args, &out, &errOut, func(o serveOptions) error {
				got, started = o, true
				return nil
			})
			if c.fail != "" {
				if code != exitUsage || started || !strings.Contains(errOut.String(), c.fail) {
					t.Errorf("exit %d, started %v, stderr %q, want a usage error with %q", code, started, errOut.String(), c.fail)
				}
				return
			}
			if code != exitOK || !started || got.listen != c.want {
				t.Errorf("exit %d, started %v, listen %+v, want %+v (stderr %q)", code, started, got.listen, c.want, errOut.String())
			}
		})
	}
}

func TestListenAddress(t *testing.T) {
	for _, c := range []struct {
		configured string
		want       listenFlag
		out        string
	}{
		{"127.0.0.1:7589", listenFlag{}, "127.0.0.1:7589"},
		{"127.0.0.1:7589", listenFlag{port: 7600, portSet: true}, "127.0.0.1:7600"},
		{"0.0.0.0:7589", listenFlag{port: 0, portSet: true}, "0.0.0.0:0"},
		{"127.0.0.1:7589", listenFlag{host: "0.0.0.0", port: 7600, portSet: true}, "0.0.0.0:7600"},
		{":7589", listenFlag{port: 7600, portSet: true}, ":7600"},
	} {
		if got := listenAddress(c.configured, c.want); got != c.out {
			t.Errorf("listenAddress(%q, %+v) = %q, want %q", c.configured, c.want, got, c.out)
		}
	}
}

func TestFirstStartReturnsTheManagementKeyOnlyForANewConfig(t *testing.T) {
	t.Setenv("PLUXY_INIT_PORT", "0")
	path := filepath.Join(t.TempDir(), "config.json")
	key, _, err := firstStart(path, false, false, listenFlag{})
	if err != nil || len(key) < 20 {
		t.Fatalf("first start: key %q, err %v", key, err)
	}
	b, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(b), key) {
		t.Errorf("the config holds the key, or cannot be read: %v", err)
	}
	if again, _, err := firstStart(path, false, false, listenFlag{}); err != nil || again != "" {
		t.Errorf("a start with a config: key %q, err %v, want none", again, err)
	}
}

func TestFirstStartWritesTheListenFlagIntoTheNewConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, _, err := firstStart(path, false, false, listenFlag{port: 7611, portSet: true}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), `"listen": "127.0.0.1:7611"`) {
		t.Errorf("config %s, err %v, want listen 127.0.0.1:7611", b, err)
	}
	other := filepath.Join(t.TempDir(), "config.json")
	if _, _, err := firstStart(other, false, false, listenFlag{host: "127.0.0.2", port: 7612, portSet: true}); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(other)
	if err != nil || !strings.Contains(string(b), `"listen": "127.0.0.2:7612"`) {
		t.Errorf("config %s, err %v, want listen 127.0.0.2:7612", b, err)
	}
}

func TestFirstKeyLines(t *testing.T) {
	with := strings.Join(firstKeyLines(true, "http://127.0.0.1:7589", "", "KEY123"), "\n")
	for _, want := range []string{
		"run pluxy panel to finish it in your browser",
		"to open http://127.0.0.1:7589/panel/ yourself, sign in with this management key: KEY123",
		"shown only now",
		"pluxy key rotate-management --show-key makes a new one",
		"pluxy setup",
	} {
		if !strings.Contains(with, want) {
			t.Errorf("with the panel, no %q in:\n%s", want, with)
		}
	}
	without := strings.Join(firstKeyLines(false, "http://127.0.0.1:7589", " --config x", "KEY123"), "\n")
	if strings.Contains(without, "browser") || !strings.Contains(without, "pluxy setup --config x") || !strings.Contains(without, "KEY123") {
		t.Errorf("without the panel:\n%s", without)
	}
}

func TestWelcomeNamesTheCommandToStart(t *testing.T) {
	var out bytes.Buffer
	welcome(&out)
	for _, want := range []string{"pluxy serve", "pluxy setup", "pluxy help", "-port"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("welcome has no %q:\n%s", want, out.String())
		}
	}
}
