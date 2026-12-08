//go:build windows

package testenv

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func LockFolder(t testing.TB, dir string) (unlock func()) {
	t.Helper()
	me := userSID(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	locked := []string{dir}
	icacls(t, dir, "/deny", "*"+me+":(WD,AD,DC)")
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		icacls(t, path, "/deny", "*"+me+":(DE)")
		locked = append(locked, path)
	}
	unlock = func() {
		for _, path := range locked {
			if _, err := os.Lstat(path); err == nil {
				icacls(t, path, "/remove:d", "*"+me)
			}
		}
	}
	t.Cleanup(unlock)
	return unlock
}

func UnlockTree(t testing.TB, root string) {
	t.Helper()
	me := userSID(t)
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err == nil {
			icacls(t, path, "/remove:d", "*"+me)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func userSID(t testing.TB) string {
	t.Helper()
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid, err := user.User.Sid.String()
	if err != nil {
		t.Fatal(err)
	}
	return sid
}

var icaclsPath = func() string {
	if path, err := exec.LookPath("icacls"); err == nil {
		return path
	}
	return filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe")
}()

func icacls(t testing.TB, args ...string) {
	t.Helper()
	if out, err := exec.Command(icaclsPath, args...).CombinedOutput(); err != nil {
		t.Fatalf("icacls %v: %v: %s", args, err, out)
	}
}
