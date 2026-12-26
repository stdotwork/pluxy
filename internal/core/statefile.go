package core

import (
	"encoding/json"
	"path/filepath"

	"github.com/stdotwork/pluxy/internal/keptfile"
)

const stateFileVersion = 1

type stateFile struct{ *keptfile.File }

type stateDoc struct {
	V    int             `json:"v"`
	Data json.RawMessage `json:"data"`
}

func newStateFile[T any](dir, name, what, without string) stateFile {
	return stateFile{keptfile.New(filepath.Join(dir, name), what, without, func(b []byte) error {
		var v T
		return readStateDoc(b, &v)
	})}
}

func readStateDoc(b []byte, v any) error {
	var doc stateDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	if err := keptfile.Version(doc.V, stateFileVersion); err != nil {
		return err
	}
	return json.Unmarshal(doc.Data, v)
}

func (f stateFile) load(v any) bool {
	b, err := f.Load()
	return err == nil && readStateDoc(b, v) == nil
}

func (f stateFile) save(v any) { f.Report(f.write(v)) }

func (f stateFile) write(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return f.SaveJSON(stateDoc{V: stateFileVersion, Data: data})
}
