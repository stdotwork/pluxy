package packages

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/internal/keptfile"
)

func TestADamagedStateComesBackFromItsCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, StateFile)
	want := State{"pluxy/claude": {ID: "pluxy/claude", Version: "1.0.0", Pinned: true}}
	if err := SaveState(dir, want); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(keptfile.Copy(path)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadState(dir); err != nil {
		t.Fatal(err)
	}
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, damaged := range map[string][]byte{"half": whole[:len(whole)/2], "zeros": make([]byte, len(whole)), "empty": {}} {
		if err := os.WriteFile(path, damaged, 0o600); err != nil {
			t.Fatal(err)
		}
		got, found, err := LoadState(dir)
		if err != nil || !found || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: LoadState = %v, %v, %v; want %v", name, got, found, err, want)
		}
		if now, _ := os.ReadFile(path); string(now) != string(whole) {
			t.Errorf("%s: %s is not whole again", name, StateFile)
		}
	}
	newer := []byte(`{"format": 9, "packages": []}`)
	if err := os.WriteFile(path, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadState(dir); err == nil {
		t.Error("a state file of a newer pluxy was replaced by the copy")
	}
}
