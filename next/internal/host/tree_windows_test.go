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

func writePIDAtomic(name string, pid int) {
	tmp := name + ".tmp"
	_ = os.WriteFile(tmp, []byte(strconv.Itoa(pid)), 0o600)
	_ = os.Rename(tmp, name)
}

func windowsOrphanParent() {
	manifest := os.Getenv("PLUXY_TEST_MANIFEST")
	_, _ = Start(manifest, Options{StartTimeout: 30 * time.Second, Log: io.Discard})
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
	select {}
}

func windowsHoldStartOnly() {
	writePIDAtomic("child.pid", os.Getpid())
	select {}
}

func windowsHoldGrandchild() {
	writePIDAtomic("grandchild.pid", os.Getpid())
	select {}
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
	select {}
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

func TestKilledCoreDuringStartLeavesNoExtension(t *testing.T) {
	t.Run("during_handshake", func(t *testing.T) {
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

	t.Run("rapid_kill_during_start", func(t *testing.T) {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		for i := range 15 {
			dir := fakePackage(t, "windows-hold-start-only")
			childPIDPath := filepath.Join(dir, "child.pid")
			t.Cleanup(func() { killFromFile(childPIDPath) })

			parent := exec.Command(exe)
			parent.Env = append(os.Environ(),
				protocol.EnvExtensionID+"=hosttest/windows-orphan-parent",
				"PLUXY_TEST_MANIFEST="+filepath.Join(dir, ManifestFile),
			)
			if err := parent.Start(); err != nil {
				t.Fatal(err)
			}
			timer := time.NewTimer(time.Duration(i*3) * time.Millisecond)
			<-timer.C
			_ = parent.Process.Kill()
			_ = parent.Wait()

			if b, err := os.ReadFile(childPIDPath); err == nil {
				if pid, err := strconv.Atoi(string(b)); err == nil && pid > 0 {
					if !waitForExit(pid, 5*time.Second) {
						t.Fatalf("iteration %d: extension pid %d survived TerminateProcess of core", i, pid)
					}
				}
			}
		}
	})
}

func TestChildIsInKillOnCloseJobAtBirth(t *testing.T) {
	dir := fakePackage(t, "windows-check-job")
	_, _ = Start(filepath.Join(dir, ManifestFile), Options{StartTimeout: 10 * time.Second, Log: io.Discard})

	b, err := os.ReadFile(filepath.Join(dir, "job.json"))
	if err != nil {
		t.Fatalf("child did not write job.json: %v", err)
	}
	var snap jobSnapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.LimitFlags&jobObjectLimitKillOnJobClose == 0 {
		t.Errorf("child job LimitFlags = 0x%x, want JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE (0x%x)", snap.LimitFlags, jobObjectLimitKillOnJobClose)
	}
	if !slices.Contains(snap.PIDs, uint64(snap.PID)) {
		t.Errorf("child job PIDs = %v, want child pid %d", snap.PIDs, snap.PID)
	}
	if slices.Contains(snap.PIDs, uint64(os.Getpid())) {
		t.Errorf("child job PIDs = %v contains parent pid %d; child is not in its own job", snap.PIDs, os.Getpid())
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
