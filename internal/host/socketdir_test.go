package host

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func longTempDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), strings.Repeat("a-long-folder-name-", 8))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	t.Setenv("TEMP", dir)
	if len(dir) <= maxSocketPath() {
		t.Fatalf("test folder %q is not longer than a socket path may be", dir)
	}
	return dir
}

func TestSocketDirStaysShortWhenTempIsLong(t *testing.T) {
	long := longTempDir(t)
	dir, err := makeSocketDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if strings.HasPrefix(dir, long) {
		t.Fatalf("socket folder %q is under the long temporary folder", dir)
	}
	socket := filepath.Join(dir, extSocket)
	if len(socket) > maxSocketPath() {
		t.Fatalf("socket path %q is %d bytes, over %d", socket, len(socket), maxSocketPath())
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen on the socket path: %v", err)
	}
	ln.Close()
	if !madeByMkdirTemp(filepath.Base(dir)) {
		t.Fatalf("the sweep would not recognise %q", filepath.Base(dir))
	}
}

func TestSocketDirUsesTempWhenItFits(t *testing.T) {
	short, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(short) })
	if len(short) > maxSocketPath()-40 {
		t.Skipf("this machine's temporary folder %q is already too long", short)
	}
	t.Setenv("TMPDIR", short)
	t.Setenv("TMP", short)
	t.Setenv("TEMP", short)
	dir, err := makeSocketDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if filepath.Dir(dir) != filepath.Clean(short) {
		t.Fatalf("socket folder %q is not under %q", dir, short)
	}
}
