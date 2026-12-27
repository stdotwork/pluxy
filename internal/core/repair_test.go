package core

import (
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
)

func stopped() bool { return false }

func TestRepairPutsBackTheLastSettingsThatWorked(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free.Close()
	h, path := startManagementCore(t, strings.Replace(servingCore, "127.0.0.1:8317", free.Addr().String(), 1))
	atStart, _ := os.ReadFile(path)
	if kept, _ := os.ReadFile(lastGoodPath(path)); string(kept) != string(atStart) {
		t.Errorf("kept at the start:\n%s\nwant the config as pluxy keeps it, with no key in clear:\n%s", kept, atStart)
	}
	if rec := manageCall(t, h, http.MethodPost, "/client-keys", `{"label":"kept"}`); rec.Code >= 300 {
		t.Fatalf("adding a key = %d %s", rec.Code, rec.Body)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const damaged = `{"listen": "127.0.0.1:0", "client_ke`
	writeTestFile(t, path, damaged)

	r, err := RepairConfig(path, stopped)
	if err != nil || !r.Restored || !strings.Contains(r.Problem, "not valid JSON") {
		t.Fatalf("repair = %+v, %v", r, err)
	}
	if now, _ := os.ReadFile(path); string(now) != string(good) {
		t.Errorf("config after the repair:\n%s\nwant the last one that worked, keys included:\n%s", now, good)
	}
	if kept, _ := os.ReadFile(r.Damaged); string(kept) != damaged {
		t.Errorf("the damaged file was kept as %q", kept)
	}
	if again, err := RepairConfig(path, stopped); err != nil || again.Restored || again.Problem != "" {
		t.Errorf("repair of a good config = %+v, %v, want nothing done", again, err)
	}
}

func TestRepairKeepsASettingsFileItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file this user cannot read")
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.MkdirAll(filepath.Dir(lastGoodPath(path)), 0o700); err != nil {
		t.Fatal(err)
	}
	const edited = `{"listen": "127.0.0.1:0", "client_keys": ["edited"], "management_key": "k"}`
	writeTestFile(t, lastGoodPath(path), `{"listen": "127.0.0.1:0", "client_keys": ["earlier"], "management_key": "k"}`)
	writeTestFile(t, path, edited)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	r, err := RepairConfig(path, func() bool { return true })
	if err != nil || !r.Restored || r.Damaged == "" {
		t.Fatalf("repair = %+v, %v, want the file it could not read kept beside the config", r, err)
	}
	if err := os.Chmod(r.Damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if kept, _ := os.ReadFile(r.Damaged); string(kept) != edited {
		t.Errorf("the file was kept as %q", kept)
	}
}

func TestRepairWithoutAnEarlierConfigChangesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, "{")
	if _, err := RepairConfig(path, stopped); !errors.Is(err, ErrNoLastGood) {
		t.Fatalf("repair = %v, want ErrNoLastGood", err)
	}
	if now, _ := os.ReadFile(path); string(now) != "{" {
		t.Errorf("config = %q, want it left alone", now)
	}
}

func TestRepairLeavesAPortAnotherProgramTook(t *testing.T) {
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	taken := ln.Addr().String()
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, `{"listen": "`+taken+`", "client_keys": ["a-client-key-of-this-test"], "management_key": "a-management-key-of-this-test"}`)

	if r, err := RepairConfig(path, func() bool { return true }); err != nil || r.Listen != taken || r.ListenFrom != "" {
		t.Fatalf("repair while this pluxy holds the port = %+v, %v, want it kept", r, err)
	}
	r, err := RepairConfig(path, stopped)
	if err != nil || r.ListenFrom != taken || r.Listen == taken {
		t.Fatalf("repair = %+v, %v", r, err)
	}
	now, _ := os.ReadFile(path)
	if !strings.Contains(string(now), r.Listen) || !strings.Contains(string(now), "a-client-key-of-this-test") {
		t.Errorf("config after the repair:\n%s", now)
	}
	free, err := net.Listen("tcp", r.Listen)
	if err != nil {
		t.Fatalf("the new address is not free: %v", err)
	}
	free.Close()
}

func TestRepairKeepsEachDamagedFileInTheSameSecond(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.MkdirAll(filepath.Dir(lastGoodPath(path)), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, lastGoodPath(path), `{"listen":"127.0.0.1:0","client_keys":["earlier"],"management_key":"k"}`)
	synctest.Test(t, func(t *testing.T) {
		damaged := []string{`{"listen":`, `{"client_keys":[`, ""}
		var backups []string
		for _, data := range damaged {
			writeTestFile(t, path, data)
			r, err := RepairConfig(path, func() bool { return true })
			if err != nil || !r.Restored {
				t.Fatalf("repair = %+v, %v", r, err)
			}
			backups = append(backups, r.Damaged)
		}
		for i, backup := range backups {
			if got, err := os.ReadFile(backup); err != nil || string(got) != damaged[i] {
				t.Errorf("backup %d at %s = %q, %v, want %q", i, backup, got, err, damaged[i])
			}
		}
	})
}

func TestRepairKeepsAnEditMadeWhileRestoring(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.MkdirAll(filepath.Dir(lastGoodPath(path)), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, lastGoodPath(path), `{"listen":"127.0.0.1:0","client_keys":["earlier"],"management_key":"k"}`)
	writeTestFile(t, path, "{")
	beforeConfigRename = func() { writeTestFile(t, path, "new edit") }
	t.Cleanup(func() { beforeConfigRename = func() {} })
	r, err := RepairConfig(path, stopped)
	if !errors.Is(err, errFileChanged) || r.Restored {
		t.Errorf("repair = %+v, %v, want to stop when the file changed", r, err)
	}
	for name, want := range map[string]string{path: "new edit", r.Damaged: "{"} {
		if got, err := os.ReadFile(name); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestRepairKeepsAnEditMadeWhileCheckingWhoHoldsThePort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	path := filepath.Join(t.TempDir(), "config.json")
	original := strings.Replace(servingCore, "127.0.0.1:8317", ln.Addr().String(), 1)
	writeTestFile(t, path, original)
	edited := strings.Replace(original, ln.Addr().String(), "127.0.0.1:0", 1)
	checked := false
	_, err = RepairConfig(path, func() bool {
		checked = true
		writeTestFile(t, path, edited)
		return false
	})
	if !checked || !errors.Is(err, errFileChanged) {
		t.Errorf("checked port = %v, repair = %v, want the concurrent edit reported", checked, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != edited {
		t.Errorf("repair lost the edit made during the port check: %v", err)
	}
}

func TestRepairSkipsPortsTakenOnlyOnIPv6(t *testing.T) {
	held, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	defer held.Close()
	next := held.Addr().(*net.TCPAddr).Port + 1
	blocked, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(next)))
	if err != nil {
		t.Skipf("cannot reserve adjacent port: %v", err)
	}
	defer blocked.Close()
	v4, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(next)))
	if err != nil {
		t.Skipf("adjacent port unavailable on IPv4: %v", err)
	}
	v4.Close()

	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, strings.Replace(servingCore, "127.0.0.1:8317", held.Addr().String(), 1))
	r, err := RepairConfig(path, stopped)
	if err != nil || r.ListenFrom != held.Addr().String() || !strings.HasPrefix(r.Listen, "[::1]:") {
		t.Fatalf("repair = %+v, %v", r, err)
	}
	free, err := net.Listen("tcp6", r.Listen)
	if err != nil {
		t.Fatalf("the new address is not free: %v", err)
	}
	free.Close()
}
