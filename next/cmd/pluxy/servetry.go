package main

import (
	"context"
	"errors"
	"log"
	"os"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/core"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/management"
)

type sourceFlags []string

func (s *sourceFlags) String() string { return strings.Join(*s, ",") }

func (s *sourceFlags) Set(v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("give a package source, such as ./my-package or publisher/name")
	}
	*s = append(*s, v)
	return nil
}

func splitTrySource(v string) (arg, named string) {
	v = strings.TrimSpace(v)
	if _, err := os.Stat(v); err == nil {
		return v, ""
	}
	if a, b, ok := strings.Cut(v, " "); ok {
		return a, strings.TrimSpace(b)
	}
	return v, ""
}

func tryOnStart(ctx context.Context, c *core.Core, sources []string) {
	for _, s := range sources {
		p, err := tryPackage(ctx, c, s)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("error: -ext %s: %v", s, err)
			continue
		}
		state := p.State
		if p.Error != "" {
			state += ": " + p.Error
		}
		log.Printf("-ext %s: %s %s is on trial until core stops (%s); pluxy ext keep %s keeps it", s, p.ID, p.Version, state, p.ID)
	}
}

func tryPackage(ctx context.Context, c *core.Core, source string) (management.Package, error) {
	arg, named := splitTrySource(source)
	spec, err := parseInstall(arg, named, installFlags{unverified: true})
	if err != nil {
		return management.Package{}, err
	}
	spec.req.Trial = true
	if spec.file == "" {
		return c.Install(ctx, spec.req)
	}
	f, err := private.Open(spec.file)
	if err != nil {
		return management.Package{}, err
	}
	defer f.Close()
	return c.InstallUpload(ctx, f, spec.req)
}
