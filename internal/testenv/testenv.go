package testenv

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const programEnvFile = "testenv-program.env"

func Exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// A process that another test starts meanwhile would inherit the open file, and starting the program
// would fail with "text file busy": https://go.dev/issue/22315
func WriteProgram(path string, program []byte) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return private.WritePath(path, program, private.WriteOptions{Mode: 0o755, NoSync: true})
}

func Program(t testing.TB, dir, name string, env ...string) string {
	t.Helper()
	if !inDir(dir) {
		t.Fatalf("testenv.Program: %s is not in a folder from testenv.Dir: on Windows t.TempDir cannot remove a link to the running test binary", dir)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := Exe(name)
	dst := filepath.Join(dir, file)
	if err := os.Link(self, dst); err != nil {
		if err := copyFile(self, dst); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { os.Remove(dst) })
	if len(env) > 0 {
		if err := private.WritePath(filepath.Join(dir, programEnvFile), []byte(strings.Join(env, "\n")+"\n"), private.WriteOptions{Mode: 0o644}); err != nil {
			t.Fatal(err)
		}
	}
	return file
}

func AllowTestLoginHosts(t testing.TB) {
	t.Helper()
	if os.Getenv(protocol.EnvTestLoginHosts) != "1" {
		t.Setenv(protocol.EnvTestLoginHosts, "1")
	}
}

func ApplyProgramEnv() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	f, err := private.Open(filepath.Join(filepath.Dir(self), programEnvFile))
	if err != nil {
		return
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if k, v, ok := strings.Cut(lines.Text(), "="); ok {
			os.Setenv(k, v)
		}
	}
}

func copyFile(src, dst string) error {
	in, err := private.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func Symlink(t testing.TB, oldname, newname string) {
	t.Helper()
	err := os.Symlink(oldname, newname)
	if err == nil {
		return
	}
	if runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(1314)) {
		t.Skip("Windows refuses symbolic links to a user without Developer Mode or administrator rights (error 1314)")
	}
	t.Fatal(err)
}

func PrivateFile(path string) (bool, error) {
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		return info.Mode().Perm() == 0o600, nil
	}
	f, err := private.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	return private.FilePrivate(f)
}

func SkipUnderRace(t testing.TB) {
	t.Helper()
	if raceDetector {
		t.Skip("builds bodies the size of a production limit, minutes under the race detector; the runs without -race cover it")
	}
}
