package core

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	mrand "math/rand/v2"
	"net"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/home"
	"github.com/stdotwork/pluxy/next/internal/link"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/thismachine"
)

const DefaultPort = link.DefaultPort

type FirstConfig struct {
	Path          string
	Listen        string
	ManagementKey string
}

func WriteFirstConfig(path string, port int) (FirstConfig, error) {
	return WriteFirstConfigOn(path, "127.0.0.1", port, "")
}

func WriteFirstConfigOn(path, host string, port int, pagesListen string) (FirstConfig, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return FirstConfig{}, err
	}
	if server.IsYAML(abs) {
		return FirstConfig{}, fmt.Errorf("%s is a config.yaml, which pluxy does not write: name a .json file", abs)
	}
	if port < -1 || port > 65535 {
		return FirstConfig{}, fmt.Errorf("port %d is not a port", port)
	}
	if port, err = pickPort(port, DefaultPort); err != nil {
		return FirstConfig{}, fmt.Errorf("finding a free port: %w", err)
	}
	listen := net.JoinHostPort(host, strconv.Itoa(port))
	key := rand.Text()
	hash, err := hashKey(key)
	if err != nil {
		return FirstConfig{}, err
	}
	var pages *server.ExtensionPagesConfig
	if pagesListen != "" {
		pages = &server.ExtensionPagesConfig{Listen: pagesListen}
	}
	b, err := json.MarshalIndent(struct {
		Listen                string                       `json:"listen"`
		ClientKeys            []string                     `json:"client_keys"`
		ManagementKey         string                       `json:"management_key"`
		ManagementAllowRemote bool                         `json:"management_allow_remote,omitempty"`
		ExtensionPages        *server.ExtensionPagesConfig `json:"extension_pages,omitempty"`
	}{listen, []string{rand.Text()}, hash, !thismachine.IsLoopback(host), pages}, "", "  ")
	if err != nil {
		return FirstConfig{}, err
	}
	dir := filepath.Dir(abs)
	root, err := home.OpenDir(dir)
	if err != nil {
		return FirstConfig{}, err
	}
	defer root.Close()
	if err := cred.CreatePrivateIn(root, dir, filepath.Base(abs), append(b, '\n')); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return FirstConfig{}, &fs.PathError{Op: "write a first config", Path: abs, Err: fs.ErrExist}
		}
		return FirstConfig{}, fmt.Errorf("writing %s: %w", abs, err)
	}
	return FirstConfig{Path: abs, Listen: listen, ManagementKey: key}, nil
}

const preferredTries = 64

func pickPort(port, preferred int) (int, error) {
	if port == -1 {
		for offset := range preferredTries {
			p := preferred + offset
			if p > 65535 {
				break
			}
			if portFree(p) {
				return p, nil
			}
		}
		port = 0
	}
	if port == 0 {
		return freePort()
	}
	return port, nil
}

func portFree(port int) bool {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

const (
	pickFrom  = 20000
	pickTo    = 32768
	pickTries = 64
)

func freePort() (int, error) {
	lo, hi := ephemeralPorts()
	return freePortOutside(lo, hi)
}

func freePortOutside(lo, hi int) (int, error) {
	for range pickTries {
		p := pickFrom + mrand.IntN(pickTo-pickFrom)
		if p >= lo && p <= hi {
			continue
		}
		if portFree(p) {
			return p, nil
		}
	}
	return anyFreePort()
}

func ephemeralPorts() (lo, hi int) {
	b, err := private.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	if f := strings.Fields(string(b)); err == nil && len(f) == 2 {
		l, errL := strconv.Atoi(f[0])
		h, errH := strconv.Atoi(f[1])
		if errL == nil && errH == nil {
			return l, h
		}
	}
	return 49152, 65535
}

func anyFreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }
func (e *ConfigError) Unwrap() error { return e.Err }
