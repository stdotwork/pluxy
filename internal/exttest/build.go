package exttest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/testenv"
)

var local = Builder(".", os.Environ())

func Local(t *testing.T) string {
	t.Helper()
	return local(t)
}

func Builder(pkg string, env []string) func(*testing.T) string {
	build := sync.OnceValues(func() ([]byte, error) {
		dir, err := os.MkdirTemp("", "pluxy-extension-build-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, testenv.Exe("program"))
		cmd := exec.Command("go", "build", "-buildvcs=false", "-o", path, pkg)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("building %s: %w\n%s", pkg, err, out)
		}
		return private.ReadFile(path)
	})
	return func(t *testing.T) string {
		t.Helper()
		manifest, err := private.ReadFile(filepath.Join(pkg, host.ManifestFile))
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		m, err := host.ParseManifest(manifest, dir)
		if err != nil {
			t.Fatal(err)
		}
		path, err := m.Program()
		if err != nil {
			t.Fatal(err)
		}
		program, err := build()
		if err != nil {
			t.Fatal(err)
		}
		if err := testenv.WriteProgram(path, program); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(dir, host.ManifestFile)
		if err := private.WritePath(dst, manifest, private.WriteOptions{Mode: 0o644, NoSync: true}); err != nil {
			t.Fatal(err)
		}
		return dst
	}
}
