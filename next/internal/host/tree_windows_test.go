//go:build windows

package host

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	jobObjectBasicProcessIDListClass = 3
)

var procQueryInformationJobObject = kernel32.NewProc("QueryInformationJobObject")

type jobProcessIDList struct {
	NumberOfAssignedProcesses uint32
	NumberOfProcessIdsInList  uint32
	ProcessIDList             [64]uintptr
}

type jobSnapshot struct {
	PID        int      `json:"pid"`
	LimitFlags uint32   `json:"limit_flags"`
	PIDs       []uint64 `json:"pids"`
}

func init() {
	platformFakes["windows-orphan-parent"] = windowsOrphanParent
	platformFakes["windows-hold-start"] = windowsHoldStart
	platformFakes["windows-hold-start-only"] = windowsHoldStartOnly
	platformFakes["windows-hold-grandchild"] = windowsHoldGrandchild
	platformFakes["windows-check-job"] = windowsCheckJob
	platformFakes["windows-must-not-run"] = windowsMustNotRun
}

// A bare select {} can end a fake with "all goroutines are asleep - deadlock!" (exit status 2);
// the runtime's checkdead skips that while a timer is pending:
// https://github.com/golang/go/blob/go1.26.12/src/runtime/proc.go
func holdForever() {
	for {
		time.Sleep(time.Hour)
	}
}

func writePIDAtomic(name string, pid int) {
	tmp := name + ".tmp"
	_ = os.WriteFile(tmp, []byte(strconv.Itoa(pid)), 0o600)
	_ = os.Rename(tmp, name)
}

func windowsOrphanParent() {
	manifest := os.Getenv("PLUXY_TEST_MANIFEST")
	var log io.Writer = io.Discard
	if f, err := os.Create(filepath.Join(filepath.Dir(manifest), "parent.log")); err == nil {
		log = f
	}
	_, _ = Start(manifest, Options{StartTimeout: 30 * time.Second, Log: log})
}

func windowsHoldStart() {
	writePIDAtomic("child.pid", os.Getpid())
	exe, err := os.Executable()
	if err == nil {
		cmd := exec.Command(exe)
		cmd.Dir = "."
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
			protocol.EnvExtensionID + "=hosttest/windows-hold-grandchild",
		}
		_ = cmd.Start()
	}
	holdForever()
}

func windowsHoldStartOnly() {
	holdForever()
}

func windowsHoldGrandchild() {
	writePIDAtomic("grandchild.pid", os.Getpid())
	holdForever()
}

func windowsCheckJob() {
	var ext jobObjectExtendedLimitInformation
	r1, _, _ := procQueryInformationJobObject.Call(0, jobObjectExtendedLimitInfoClass,
		uintptr(unsafe.Pointer(&ext)), unsafe.Sizeof(ext), 0)
	var list jobProcessIDList
	r2, _, _ := procQueryInformationJobObject.Call(0, jobObjectBasicProcessIDListClass,
		uintptr(unsafe.Pointer(&list)), unsafe.Sizeof(list), 0)
	snap := jobSnapshot{PID: os.Getpid()}
	if r1 != 0 {
		snap.LimitFlags = ext.BasicLimitInformation.LimitFlags
	}
	if r2 != 0 {
		for i := range list.NumberOfProcessIdsInList {
			if int(i) >= len(list.ProcessIDList) {
				break
			}
			snap.PIDs = append(snap.PIDs, uint64(list.ProcessIDList[i]))
		}
	}
	b, _ := json.Marshal(snap)
	_ = os.WriteFile("job.json.tmp", b, 0o600)
	_ = os.Rename("job.json.tmp", "job.json")
}

func windowsMustNotRun() {
	writePIDAtomic("ran.pid", os.Getpid())
	holdForever()
}

const processQueryLimitedInformation = 0x1000

func processBirth(h syscall.Handle) (int64, bool) {
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return 0, false
	}
	return created.Nanoseconds(), true
}

func extensionsBornTo(parent *os.Process, image string) []syscall.Handle {
	ph, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(parent.Pid))
	if err != nil {
		return nil
	}
	parentBorn, ok := processBirth(ph)
	_ = syscall.CloseHandle(ph)
	if !ok {
		return nil
	}
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(snap)
	var pe syscall.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := syscall.Process32First(snap, &pe); err != nil {
		return nil
	}
	var out []syscall.Handle
	for {
		if int(pe.ParentProcessID) == parent.Pid && strings.EqualFold(syscall.UTF16ToString(pe.ExeFile[:]), image) {
			h, err := syscall.OpenProcess(syscall.SYNCHRONIZE|syscall.PROCESS_TERMINATE|processQueryLimitedInformation, false, pe.ProcessID)
			if err == nil {
				if born, ok := processBirth(h); ok && born >= parentBorn {
					out = append(out, h)
				} else {
					_ = syscall.CloseHandle(h)
				}
			}
		}
		if err := syscall.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return out
}

func waitForPIDFile(t *testing.T, path string, limit time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(limit)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if b, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(string(b)); err == nil && pid > 0 {
				return pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", path)
		}
		<-tick.C
	}
}

func waitForExit(pid int, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if !testenv.ProcessExists(pid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		<-tick.C
	}
}

func killedCoreTemp(t *testing.T) string {
	t.Helper()
	tmp, err := os.MkdirTemp("", "kc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmp) })
	return tmp
}

func TestKilledCoreDuringStartLeavesNoExtension(t *testing.T) {
	t.Run("during_handshake", func(t *testing.T) {
		tmp := killedCoreTemp(t)
		dir := fakePackage(t, "windows-hold-start")
		childPIDPath := filepath.Join(dir, "child.pid")
		grandchildPIDPath := filepath.Join(dir, "grandchild.pid")
		t.Cleanup(func() {
			killFromFile(childPIDPath)
			killFromFile(grandchildPIDPath)
		})

		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		parent := exec.Command(exe)
		parent.Env = append(os.Environ(),
			protocol.EnvExtensionID+"=hosttest/windows-orphan-parent",
			"PLUXY_TEST_MANIFEST="+filepath.Join(dir, ManifestFile),
			"TMP="+tmp, "TEMP="+tmp,
		)
		if err := parent.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if parent.Process != nil {
				_ = parent.Process.Kill()
			}
		})

		childPID := waitForPIDFile(t, childPIDPath, 15*time.Second)
		t.Cleanup(func() {
			if t.Failed() {
				out, _ := os.ReadFile(filepath.Join(dir, "parent.log"))
				t.Logf("extension output:\n%s", out)
			}
		})
		grandchildPID := waitForPIDFile(t, grandchildPIDPath, 15*time.Second)

		if err := parent.Process.Kill(); err != nil {
			t.Fatalf("TerminateProcess on parent: %v", err)
		}
		_ = parent.Wait()

		if !waitForExit(childPID, 5*time.Second) {
			t.Errorf("extension pid %d survived TerminateProcess of core during Start", childPID)
		}
		if !waitForExit(grandchildPID, 5*time.Second) {
			t.Errorf("grandchild pid %d survived TerminateProcess of core during Start", grandchildPID)
		}
	})

	t.Run("kill_at_child_birth", func(t *testing.T) {
		const trials = 25
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		tmp := killedCoreTemp(t)
		dir := fakePackage(t, "windows-hold-start-only")
		manifest := filepath.Join(dir, ManifestFile)

		observed := 0
		survivors := 0
		for i := range trials {
			parent := exec.Command(exe)
			parent.Env = append(os.Environ(),
				protocol.EnvExtensionID+"=hosttest/windows-orphan-parent",
				"PLUXY_TEST_MANIFEST="+manifest,
				"TMP="+tmp, "TEMP="+tmp,
			)
			if err := parent.Start(); err != nil {
				t.Fatal(err)
			}

			var children []syscall.Handle
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				if children = extensionsBornTo(parent.Process, testenv.Exe("ext")); len(children) > 0 {
					break
				}
			}
			_ = parent.Process.Kill()
			_ = parent.Wait()

			if len(children) == 0 {
				t.Fatalf("trial %d: never saw an extension of parent %d before timeout", i, parent.Process.Pid)
			}
			observed++
			for _, h := range children {
				if ev, _ := syscall.WaitForSingleObject(h, 2000); ev != syscall.WAIT_OBJECT_0 {
					survivors++
					_ = syscall.TerminateProcess(h, 1)
				}
				_ = syscall.CloseHandle(h)
			}
		}
		t.Logf("kill_at_child_birth: observed=%d/%d survivors=%d", observed, trials, survivors)
		if observed != trials {
			t.Fatalf("observed %d/%d child births", observed, trials)
		}
		if survivors > 0 {
			t.Fatalf("%d/%d extensions survived TerminateProcess at child birth", survivors, trials)
		}
	})
}

func TestChildIsInKillOnCloseJobAtBirth(t *testing.T) {
	const trials = 10
	for i := range trials {
		dir := fakePackage(t, "windows-check-job")
		_, _ = Start(filepath.Join(dir, ManifestFile), Options{StartTimeout: 10 * time.Second, Log: io.Discard})

		b, err := os.ReadFile(filepath.Join(dir, "job.json"))
		if err != nil {
			t.Fatalf("trial %d: child did not write job.json: %v", i, err)
		}
		var snap jobSnapshot
		if err := json.Unmarshal(b, &snap); err != nil {
			t.Fatal(err)
		}
		if snap.LimitFlags&jobObjectLimitKillOnJobClose == 0 {
			t.Fatalf("trial %d: child job LimitFlags = 0x%x, want JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE (0x%x)", i, snap.LimitFlags, jobObjectLimitKillOnJobClose)
		}
		if !slices.Contains(snap.PIDs, uint64(snap.PID)) {
			t.Fatalf("trial %d: child job PIDs = %v, want child pid %d", i, snap.PIDs, snap.PID)
		}
		if slices.Contains(snap.PIDs, uint64(os.Getpid())) {
			t.Fatalf("trial %d: child job PIDs = %v contains parent pid %d; child is not in its own job", i, snap.PIDs, os.Getpid())
		}
	}
}

func TestStartProcessFailsWithoutOrphanWhenJobIsInvalid(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	closedJob, err := newKillOnCloseJob()
	if err != nil {
		t.Fatal(err)
	}
	_ = syscall.CloseHandle(closedJob)

	for _, tc := range []struct {
		name string
		job  syscall.Handle
	}{
		{"invalid_handle", syscall.InvalidHandle},
		{"closed_job", closedJob},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := testenv.Dir(t)
			pidPath := filepath.Join(dir, "ran.pid")
			t.Cleanup(func() { killFromFile(pidPath) })

			cmd := exec.Command(exe)
			cmd.Dir = dir
			cmd.Env = []string{
				"PATH=" + os.Getenv("PATH"),
				"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
				protocol.EnvExtensionID + "=hosttest/windows-must-not-run",
			}
			proc, err := startProcessWithJob(cmd, tc.job)
			if err == nil {
				proc.kill()
				_ = proc.wait()
				t.Fatal("startProcessWithJob succeeded with an invalid job handle, want an error")
			}
			if _, statErr := os.Stat(pidPath); statErr == nil {
				t.Fatalf("child wrote %s despite invalid job handle", pidPath)
			}
		})
	}
}
