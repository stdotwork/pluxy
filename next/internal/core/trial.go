package core

import (
	"bytes"
	"io"
	"log"
	"os"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/next/internal/events"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

func (c *Core) hostOptions(pkg *packages.Installed) host.Options {
	opts := c.opts.Host
	if pkg == nil || !pkg.Trial {
		return opts
	}
	out := opts.Log
	if out == nil {
		out = os.Stderr
	}
	opts.Log = &trialLog{out: out, bus: c.events, id: pkg.ID, version: pkg.Version, prefix: "[" + pkg.ID + "] "}
	return opts
}

type trialLog struct {
	out         io.Writer
	bus         *events.Bus
	id, version string
	prefix      string
	mu          sync.Mutex
	partial     []byte
}

func (l *trialLog) Write(p []byte) (int, error) {
	n, err := l.out.Write(p)
	if !l.bus.Listening() {
		return n, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.partial = append(l.partial, p...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimPrefix(string(l.partial[:i]), l.prefix)
		l.partial = l.partial[i+1:]
		if err := l.bus.PublishAbout(management.EventPackageLog, l.id, management.PackageLog{ID: l.id, Version: l.version, Line: line}); err != nil {
			log.Printf("events: %v", err)
		}
	}
	return n, err
}
