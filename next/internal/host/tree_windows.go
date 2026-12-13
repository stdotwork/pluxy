//go:build windows

package host

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	jobObjectExtendedLimitInfoClass = 9
	jobObjectLimitKillOnJobClose    = 0x2000
	processSetQuota                 = 0x0100
	createUnicodeEnvironment        = 0x00000400
	extendedStartupInfoPresent      = 0x00080000
	procThreadAttributeHandleList   = 0x00020002
	procThreadAttributeJobList      = 0x0002000D
)

var (
	kernel32                              = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW                  = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject           = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject          = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject                = kernel32.NewProc("TerminateJobObject")
	procInitializeProcThreadAttributeList = kernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateProcThreadAttribute         = kernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteProcThreadAttributeList     = kernel32.NewProc("DeleteProcThreadAttributeList")
)

type ioCounters struct {
	ReadOperationCount, WriteOperationCount, OtherOperationCount uint64
	ReadTransferCount, WriteTransferCount, OtherTransferCount    uint64
}

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type startupInfoEx struct {
	syscall.StartupInfo
	AttributeList unsafe.Pointer
}

type processTree struct {
	mu  sync.Mutex
	job syscall.Handle
}

func newKillOnCloseJob() (syscall.Handle, error) {
	r, _, err := procCreateJobObjectW.Call(0, 0)
	if r == 0 {
		return 0, fmt.Errorf("CreateJobObjectW: %w", err)
	}
	job := syscall.Handle(r)
	info := jobObjectExtendedLimitInformation{BasicLimitInformation: jobObjectBasicLimitInformation{LimitFlags: jobObjectLimitKillOnJobClose}}
	if r, _, err := procSetInformationJobObject.Call(uintptr(job), jobObjectExtendedLimitInfoClass,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); r == 0 {
		_ = syscall.CloseHandle(job)
		return 0, fmt.Errorf("SetInformationJobObject: %w", err)
	}
	return job, nil
}

func (t *processTree) attach(cmd *exec.Cmd) error {
	job, err := newKillOnCloseJob()
	if err != nil {
		return err
	}
	proc, err := syscall.OpenProcess(processSetQuota|syscall.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = syscall.CloseHandle(job)
		return fmt.Errorf("OpenProcess: %w", err)
	}
	defer syscall.CloseHandle(proc)
	if r, _, err := procAssignProcessToJobObject.Call(uintptr(job), uintptr(proc)); r == 0 {
		_ = syscall.CloseHandle(job)
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.job = job
	return nil
}

func (t *processTree) kill() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_, _, _ = procTerminateJobObject.Call(uintptr(t.job), 1)
	}
}

type ProcessTree struct{ tree processTree }

func (p *ProcessTree) Attach(cmd *exec.Cmd) error { return p.tree.attach(cmd) }

func (p *ProcessTree) Kill() { p.tree.kill() }

func (p *ProcessTree) Release() { p.tree.release() }

func (t *processTree) release() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = syscall.CloseHandle(t.job)
		t.job = 0
	}
}

type pipeCopy struct {
	r    *os.File
	dst  io.Writer
	done chan struct{}
}

type childProcess struct {
	pidNum    int
	mu        sync.Mutex
	proc      syscall.Handle
	tree      processTree
	waitDelay time.Duration
	copies    []pipeCopy
}

func startProcess(cmd *exec.Cmd) (*childProcess, error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	job, err := newKillOnCloseJob()
	if err != nil {
		return nil, err
	}
	return startProcessWithJob(cmd, job)
}

func startProcessWithJob(cmd *exec.Cmd, job syscall.Handle) (*childProcess, error) {
	closeJob := func() {
		if job != 0 && job != syscall.InvalidHandle {
			_ = syscall.CloseHandle(job)
		}
	}
	if cmd.Err != nil {
		closeJob()
		return nil, cmd.Err
	}

	var closeAfterStart []*os.File
	var copies []pipeCopy
	cleanupPipes := func() {
		for _, f := range closeAfterStart {
			_ = f.Close()
		}
		for _, c := range copies {
			_ = c.r.Close()
		}
	}

	openNull := func(flag int) (syscall.Handle, error) {
		f, err := os.OpenFile(os.DevNull, flag, 0)
		if err != nil {
			return 0, err
		}
		closeAfterStart = append(closeAfterStart, f)
		return syscall.Handle(f.Fd()), nil
	}

	var std [3]syscall.Handle
	switch in := cmd.Stdin.(type) {
	case nil:
		h, err := openNull(os.O_RDONLY)
		if err != nil {
			cleanupPipes()
			closeJob()
			return nil, err
		}
		std[0] = h
	case *os.File:
		std[0] = syscall.Handle(in.Fd())
	default:
		cleanupPipes()
		closeJob()
		return nil, fmt.Errorf("unsupported stdin type %T", cmd.Stdin)
	}

	for i, w := range []io.Writer{cmd.Stdout, cmd.Stderr} {
		switch out := w.(type) {
		case nil:
			h, err := openNull(os.O_WRONLY)
			if err != nil {
				cleanupPipes()
				closeJob()
				return nil, err
			}
			std[i+1] = h
		case *os.File:
			std[i+1] = syscall.Handle(out.Fd())
		default:
			r, pw, err := os.Pipe()
			if err != nil {
				cleanupPipes()
				closeJob()
				return nil, err
			}
			closeAfterStart = append(closeAfterStart, pw)
			copies = append(copies, pipeCopy{r: r, dst: out, done: make(chan struct{})})
			std[i+1] = syscall.Handle(pw.Fd())
		}
	}

	prog := cmd.Path
	if cmd.Dir != "" && !filepath.IsAbs(prog) {
		prog = filepath.Join(cmd.Dir, prog)
	}
	argv0p, err := syscall.UTF16PtrFromString(prog)
	if err != nil {
		cleanupPipes()
		closeJob()
		return nil, err
	}
	args := cmd.Args
	if len(args) == 0 {
		args = []string{cmd.Path}
	}
	cmdline := makeWindowsCmdLine(args)
	argvp, err := syscall.UTF16PtrFromString(cmdline)
	if err != nil {
		cleanupPipes()
		closeJob()
		return nil, err
	}
	var dirp *uint16
	if cmd.Dir != "" {
		dirp, err = syscall.UTF16PtrFromString(cmd.Dir)
		if err != nil {
			cleanupPipes()
			closeJob()
			return nil, err
		}
	}
	envBlock, err := makeWindowsEnvBlock(cmd.Environ())
	if err != nil {
		cleanupPipes()
		closeJob()
		return nil, err
	}

	curProc, err := syscall.GetCurrentProcess()
	if err != nil {
		cleanupPipes()
		closeJob()
		return nil, err
	}
	var dup [3]syscall.Handle
	for i, h := range std {
		if err := syscall.DuplicateHandle(curProc, h, curProc, &dup[i], 0, true, syscall.DUPLICATE_SAME_ACCESS); err != nil {
			for j := range i {
				_ = syscall.CloseHandle(dup[j])
			}
			cleanupPipes()
			closeJob()
			return nil, fmt.Errorf("DuplicateHandle: %w", err)
		}
	}
	defer func() {
		for _, h := range dup {
			_ = syscall.CloseHandle(h)
		}
	}()

	var attrSize uintptr
	_, _, _ = procInitializeProcThreadAttributeList.Call(0, 2, 0, uintptr(unsafe.Pointer(&attrSize)))
	if attrSize == 0 {
		cleanupPipes()
		closeJob()
		return nil, fmt.Errorf("InitializeProcThreadAttributeList: returned zero size")
	}
	wordSize := unsafe.Sizeof(uintptr(0))
	attrBuf := make([]uintptr, (attrSize+wordSize-1)/wordSize)
	handles := []syscall.Handle{dup[0], dup[1], dup[2]}
	jobs := []syscall.Handle{job}

	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&attrBuf[0])
	pin.Pin(&handles[0])
	pin.Pin(&jobs[0])

	if r, _, err := procInitializeProcThreadAttributeList.Call(
		uintptr(unsafe.Pointer(&attrBuf[0])), 2, 0, uintptr(unsafe.Pointer(&attrSize)),
	); r == 0 {
		cleanupPipes()
		closeJob()
		return nil, fmt.Errorf("InitializeProcThreadAttributeList: %w", err)
	}
	defer procDeleteProcThreadAttributeList.Call(uintptr(unsafe.Pointer(&attrBuf[0])))

	if r, _, err := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(&attrBuf[0])), 0, procThreadAttributeHandleList,
		uintptr(unsafe.Pointer(&handles[0])), uintptr(len(handles))*unsafe.Sizeof(handles[0]), 0, 0,
	); r == 0 {
		cleanupPipes()
		closeJob()
		return nil, fmt.Errorf("UpdateProcThreadAttribute(HANDLE_LIST): %w", err)
	}
	if r, _, err := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(&attrBuf[0])), 0, procThreadAttributeJobList,
		uintptr(unsafe.Pointer(&jobs[0])), unsafe.Sizeof(jobs[0]), 0, 0,
	); r == 0 {
		cleanupPipes()
		closeJob()
		return nil, fmt.Errorf("UpdateProcThreadAttribute(JOB_LIST): %w", err)
	}

	var si startupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = syscall.STARTF_USESTDHANDLES
	si.StdInput = dup[0]
	si.StdOutput = dup[1]
	si.StdErr = dup[2]
	si.AttributeList = unsafe.Pointer(&attrBuf[0])

	var pi syscall.ProcessInformation
	flags := uint32(syscall.CREATE_NEW_PROCESS_GROUP | createUnicodeEnvironment | extendedStartupInfoPresent)
	err = syscall.CreateProcess(argv0p, argvp, nil, nil, true, flags, &envBlock[0], dirp, &si.StartupInfo, &pi)
	runtime.KeepAlive(handles)
	runtime.KeepAlive(jobs)
	runtime.KeepAlive(attrBuf)
	runtime.KeepAlive(envBlock)
	runtime.KeepAlive(argv0p)
	runtime.KeepAlive(argvp)
	runtime.KeepAlive(dirp)
	if err != nil {
		cleanupPipes()
		closeJob()
		return nil, err
	}
	_ = syscall.CloseHandle(pi.Thread)
	for _, f := range closeAfterStart {
		_ = f.Close()
	}
	for i := range copies {
		c := copies[i]
		go func() {
			_, _ = io.Copy(c.dst, c.r)
			_ = c.r.Close()
			close(c.done)
		}()
	}
	return &childProcess{
		pidNum:    int(pi.ProcessId),
		proc:      pi.Process,
		tree:      processTree{job: job},
		waitDelay: cmd.WaitDelay,
		copies:    copies,
	}, nil
}

func makeWindowsCmdLine(args []string) string {
	var b strings.Builder
	for i, a := range args {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(syscall.EscapeArg(a))
	}
	return b.String()
}

func makeWindowsEnvBlock(env []string) ([]uint16, error) {
	if len(env) == 0 {
		return []uint16{0, 0}, nil
	}
	sorted := slices.Clone(env)
	slices.SortFunc(sorted, func(a, b string) int {
		ak, _, _ := strings.Cut(a, "=")
		bk, _, _ := strings.Cut(b, "=")
		return strings.Compare(strings.ToUpper(ak), strings.ToUpper(bk))
	})
	var length int
	for _, s := range sorted {
		if strings.IndexByte(s, 0) >= 0 {
			return nil, syscall.EINVAL
		}
		length += len(s) + 1
	}
	out := make([]uint16, 0, length+1)
	for _, s := range sorted {
		for _, r := range s {
			out = utf16.AppendRune(out, r)
		}
		out = utf16.AppendRune(out, 0)
	}
	out = utf16.AppendRune(out, 0)
	return out, nil
}

func (p *childProcess) pid() int {
	if p == nil {
		return 0
	}
	return p.pidNum
}

func (p *childProcess) kill() {
	if p == nil {
		return
	}
	p.tree.kill()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.proc != 0 {
		_ = syscall.TerminateProcess(p.proc, 1)
	}
}

func (p *childProcess) wait() error {
	h := p.proc
	_, waitErr := syscall.WaitForSingleObject(h, syscall.INFINITE)
	var code uint32
	if waitErr == nil {
		waitErr = syscall.GetExitCodeProcess(h, &code)
	}
	p.mu.Lock()
	if p.proc != 0 {
		_ = syscall.CloseHandle(p.proc)
		p.proc = 0
	}
	p.mu.Unlock()
	p.tree.release()
	for _, c := range p.copies {
		if p.waitDelay > 0 {
			timer := time.NewTimer(p.waitDelay)
			select {
			case <-c.done:
				timer.Stop()
			case <-timer.C:
				_ = c.r.Close()
				<-c.done
			}
		} else {
			<-c.done
		}
	}
	if waitErr != nil {
		return waitErr
	}
	if code != 0 {
		return fmt.Errorf("exit status %d", code)
	}
	return nil
}
