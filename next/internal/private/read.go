package private

import (
	"bytes"
	"os"
)

// Open opens name for reading, as os.Open does, except that on Windows the open file does not
// stop core from replacing, renaming or removing it, and a reader opening it while core
// replaces it does not fail.
func Open(name string) (*os.File, error) { return openShared(name) }

// ReadFile reads all of name, as os.ReadFile does, but opens it as Open does.
func ReadFile(name string) ([]byte, error) {
	f, err := Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var b bytes.Buffer
	if st, err := f.Stat(); err == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() < 1<<30 {
		b.Grow(int(st.Size()) + bytes.MinRead)
	}
	if _, err := b.ReadFrom(f); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
