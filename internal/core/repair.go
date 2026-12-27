package core

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
)

const lastGoodFile = "config-last-good"

var ErrNoLastGood = errors.New("pluxy has no earlier settings to put back")

type Repair struct {
	Config     string `json:"config"`
	Problem    string `json:"problem,omitempty"`
	Restored   bool   `json:"restored"`
	Damaged    string `json:"damaged,omitempty"`
	ListenFrom string `json:"listen_from,omitempty"`
	Listen     string `json:"listen"`
}

func PortInUse(err error) bool {
	const wsaeaddrinuse = syscall.Errno(10048)
	return errors.Is(err, syscall.EADDRINUSE) || runtime.GOOS == "windows" && errors.Is(err, wsaeaddrinuse)
}

func ListenOnceFree(limit time.Duration, listen func() (string, error)) (string, error) {
	for deadline := time.Now().Add(limit); ; time.Sleep(5 * time.Millisecond) {
		bound, err := listen()
		if err == nil || !PortInUse(err) || time.Now().After(deadline) {
			return bound, err
		}
	}
}

func lastGoodPath(configPath string) string {
	return filepath.Join(StateDir(configPath), lastGoodFile+filepath.Ext(configPath))
}

func HasLastGood(configPath string) bool {
	_, err := os.Stat(lastGoodPath(configPath))
	return err == nil
}

func (c *Core) keepLastGood(b []byte) {
	if err := private.WritePath(lastGoodPath(c.opts.ConfigPath), b, private.WriteOptions{}); err != nil {
		log.Printf("error: keeping a copy of the working settings: %v", err)
	}
}

func RepairConfig(path string, runsNow func() bool) (Repair, error) {
	r := Repair{Config: path}
	b, err := private.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return r, err
	}
	unread := err != nil
	var cfg *server.Config
	if err == nil {
		cfg, err = server.ParseConfig(b, path)
	}
	if err != nil {
		r.Problem = err.Error()
		kept, lost := private.ReadFile(lastGoodPath(path))
		if lost != nil {
			return r, ErrNoLastGood
		}
		if cfg, err = server.ParseConfig(kept, path); err != nil {
			return r, ErrNoLastGood
		}
		r.Damaged, err = keepDamaged(path, b, unread)
		if err != nil {
			return r, fmt.Errorf("keeping the damaged file: %w", err)
		}
		if unread {
			err = private.WritePath(path, kept, private.WriteOptions{BeforePlace: func() error {
				original, err := os.Lstat(r.Damaged)
				current, statErr := os.Lstat(path)
				if err != nil || statErr != nil || !os.SameFile(original, current) {
					return errFileChanged
				}
				return nil
			}})
		} else {
			err = writeRepair(path, b, kept)
		}
		if err != nil {
			return r, fmt.Errorf("putting back the last settings (damaged file kept as %s): %w", r.Damaged, err)
		}
		b, r.Restored = kept, true
	}
	r.Listen = cfg.Listen
	if runsNow() {
		return r, nil
	}
	return r, r.leaveTakenPort(b, path)
}

func writeRepair(path string, before, after []byte) error {
	return writeFileAtomicIf(path, after, func() bool {
		now, err := private.ReadFile(path)
		return err == nil && bytes.Equal(now, before)
	})
}

func keepDamaged(path string, data []byte, unread bool) (string, error) {
	base := path + ".damaged-" + time.Now().UTC().Format("20060102-150405")
	name := base
	for i := 1; ; i++ {
		var err error
		if unread {
			err = os.Link(path, name)
		} else {
			err = private.WritePath(name, data, private.WriteOptions{NoReplace: true})
		}
		if err == nil {
			return name, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		name = base + "-" + strconv.Itoa(i)
	}
}

func (r *Repair) leaveTakenPort(b []byte, path string) error {
	host, port, err := net.SplitHostPort(r.Listen)
	if err != nil {
		return nil
	}
	n, err := strconv.Atoi(port)
	if err != nil || n == 0 {
		return nil
	}
	ln, err := net.Listen("tcp", r.Listen)
	if err == nil {
		return ln.Close()
	}
	if !PortInUse(err) {
		return nil
	}
	free, err := repairPort(host, n+1)
	if err != nil {
		return fmt.Errorf("finding a free port: %w", err)
	}
	d, err := configdoc.Parse(b, server.IsYAML(path))
	if err != nil {
		return err
	}
	to := net.JoinHostPort(host, strconv.Itoa(free))
	if err := d.Set(configdoc.String(to), "listen"); err != nil {
		return err
	}
	text, err := d.Bytes()
	if err != nil {
		return err
	}
	if _, err := server.ParseConfig(text, path); err != nil {
		return err
	}
	if err := writeRepair(path, b, text); err != nil {
		return err
	}
	r.ListenFrom, r.Listen = r.Listen, to
	return nil
}

func repairPort(host string, first int) (int, error) {
	try := func(port int) (int, error) {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			return 0, err
		}
		return ln.Addr().(*net.TCPAddr).Port, ln.Close()
	}
	for p := first; p < first+preferredTries && p <= 65535; p++ {
		if port, err := try(p); err == nil {
			return port, nil
		}
	}
	lo, hi := ephemeralPorts()
	for range pickTries {
		p := pickFrom + rand.IntN(pickTo-pickFrom)
		if p >= lo && p <= hi {
			continue
		}
		if port, err := try(p); err == nil {
			return port, nil
		}
	}
	return try(0)
}
