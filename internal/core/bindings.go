package core

import (
	"time"

	"github.com/stdotwork/pluxy/internal/resources"
	"github.com/stdotwork/pluxy/internal/server"
)

const bindingsFile = "bindings.json"

const bindingsSaveDelay = 2 * time.Second

type bindings struct {
	store *resources.Store
	file  stateFile
}

func openBindings(dir string) *bindings {
	b := &bindings{store: server.NewBindings(), file: newStateFile[[]resources.Saved](dir, bindingsFile, "which account holds a file or a conversation", "a conversation or file made before may not be found")}
	var saved []resources.Saved
	if b.file.load(&saved) {
		b.store.Restore(saved)
	}
	return b
}

func (b *bindings) save() { b.file.save(b.store.Saved()) }

func (c *Core) Bindings() *resources.Store { return c.bindings.store }
