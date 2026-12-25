package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"sync"

	"github.com/stdotwork/pluxy/internal/private"
)

type stateFile struct {
	path    string
	version int
	what    string

	mu    sync.Mutex
	saved []byte
}

type stateDoc struct {
	V    int             `json:"v"`
	Data json.RawMessage `json:"data"`
}

func (f *stateFile) load(v any) bool {
	b, err := private.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	var doc stateDoc
	if err == nil {
		err = json.Unmarshal(b, &doc)
	}
	if err == nil && doc.V != f.version {
		err = fmt.Errorf("it is version %d of the file, and this core reads version %d", doc.V, f.version)
	}
	if err == nil {
		err = json.Unmarshal(doc.Data, v)
	}
	if err != nil {
		log.Printf("%s: %s cannot be read, so core starts without it and writes it again: %v", f.what, f.path, err)
		return false
	}
	f.mu.Lock()
	f.saved = b
	f.mu.Unlock()
	return true
}

func (f *stateFile) save(v any) {
	if err := f.write(v); err != nil {
		log.Printf("error: %s: %v", f.what, err)
	}
}

func (f *stateFile) write(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(stateDoc{V: f.version, Data: data}, "", "  ")
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if bytes.Equal(b, f.saved) {
		return nil
	}
	if err := private.WritePath(f.path, b, private.WriteOptions{}); err != nil {
		return fmt.Errorf("saving %s: %w", f.path, err)
	}
	f.saved = b
	return nil
}
