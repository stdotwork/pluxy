package core

import (
	"path/filepath"
	"time"

	"github.com/stdotwork/pluxy/next/internal/resources"
	"github.com/stdotwork/pluxy/next/internal/server"
)

const bindingsFile = "bindings.json"

const bindingsSaveDelay = 2 * time.Second

type bindings struct {
	store *resources.Store
	file  *stateFile
}

func openBindings(dir string) *bindings {
	b := &bindings{store: server.NewBindings(), file: &stateFile{path: filepath.Join(dir, bindingsFile), version: 1, what: "resource bindings"}}
	var saved []resources.Saved
	if b.file.load(&saved) {
		b.store.Restore(saved)
	}
	return b
}

func (b *bindings) save() { b.file.save(b.store.Saved()) }

// Bindings is the store of which account holds each resource an upstream keeps, for
// server.NewHandler. Core keeps it in its state folder across restarts.
func (c *Core) Bindings() *resources.Store { return c.bindings.store }
