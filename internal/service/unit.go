package service

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const Name = "pluxy.service"

type Unit struct {
	Program string
	Config  string
	Path    []string
	Linger  LingerOwner
}

type LingerOwner string

const (
	LingerByPluxy LingerOwner = "pluxy"
	LingerBefore  LingerOwner = "before"
	LingerOff     LingerOwner = "off"
)

const header = "# Written by pluxy service install; pluxy service remove takes it out.\n"

func (u Unit) Render() ([]byte, error) {
	for _, p := range []string{u.Program, u.Config} {
		if !filepath.IsAbs(p) {
			return nil, fmt.Errorf("%q is not an absolute path", p)
		}
		if strings.ContainsFunc(p, isControl) || strings.HasSuffix(p, `\`) {
			return nil, fmt.Errorf("%q holds a control character or ends in a backslash, which a unit file cannot carry", p)
		}
	}
	var b bytes.Buffer
	b.WriteString(header)
	b.WriteString("[Unit]\n")
	b.WriteString("Description=pluxy\n")
	b.WriteString("StartLimitIntervalSec=0\n\n")
	b.WriteString("[Service]\n")
	b.WriteString("Type=simple\n")
	fmt.Fprintf(&b, "ExecStart=%s serve -config %s\n", execArg(u.Program), execArg(u.Config))
	if path := cleanPath(u.Path); path != "" {
		fmt.Fprintf(&b, "Environment=%s\n", quote("PATH="+path, false))
	}
	b.WriteString("Restart=always\n")
	b.WriteString("RestartSec=2\n")
	b.WriteString("KillMode=mixed\n")
	b.WriteString("TimeoutStopSec=30\n\n")
	b.WriteString("[Install]\n")
	b.WriteString("WantedBy=default.target\n\n")
	b.WriteString("[X-Pluxy]\n")
	fmt.Fprintf(&b, "Program=%s\n", u.Program)
	fmt.Fprintf(&b, "Config=%s\n", u.Config)
	linger := u.Linger
	if linger == "" {
		linger = LingerOff
	}
	fmt.Fprintf(&b, "Linger=%s\n", linger)
	return b.Bytes(), nil
}

var ErrNotOurs = errors.New("the unit file was not written by pluxy service install")

func Parse(data []byte) (Unit, error) {
	var u Unit
	section := ""
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";"):
			continue
		case strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]"):
			section = line[1 : len(line)-1]
			continue
		}
		if section != "X-Pluxy" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "Program":
			u.Program = v
		case "Config":
			u.Config = v
		case "Linger":
			u.Linger = LingerOwner(v)
		}
	}
	if err := sc.Err(); err != nil {
		return Unit{}, err
	}
	if u.Program == "" || u.Config == "" {
		return Unit{}, ErrNotOurs
	}
	return u, nil
}

func cleanPath(dirs []string) string {
	return keepEntries(dirs, transientDirs())
}

func keepEntries(dirs []string, transient []string) string {
	seen := make(map[string]bool)
	var keep []string
	for _, d := range dirs {
		if !filepath.IsAbs(d) || strings.ContainsFunc(d, isControl) || strings.Contains(d, ":") {
			continue
		}
		d = trimTrailingSlashes(d)
		if seen[d] || underAny(d, transient) {
			continue
		}
		seen[d] = true
		keep = append(keep, d)
	}
	return strings.Join(keep, ":")
}

func trimTrailingSlashes(d string) string {
	if t := strings.TrimRight(d, "/"); t != "" {
		return t
	}
	return "/"
}

func transientDirs() []string {
	return []string{"/tmp", "/var/tmp", "/dev/shm", "/run/user", "/var/folders", "/private/tmp", "/private/var/tmp", "/private/var/folders"}
}

func underAny(d string, roots []string) bool {
	for _, r := range roots {
		if d == r || strings.HasPrefix(d, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// In ExecStart= % starts a specifier and $ a variable, so both are doubled there; Environment=
// expands specifiers only:
// https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html#Command%20lines
func execArg(s string) string { return quote(s, true) }

func quote(s string, exec bool) string {
	s = strings.ReplaceAll(s, "%", "%%")
	if exec {
		s = strings.ReplaceAll(s, "$", "$$")
	}
	if s != "" && !strings.ContainsAny(s, " \t\"'\\;") {
		return s
	}
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}
