package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/sdk/bounded"
)

const (
	RunStateFile = "service.json"
	OutputFile   = "service.log"
	ProcessFile  = "background.log"
	maxOutput    = 8 << 20
	keptOutput   = 1 << 20
	restartWait  = 2 * time.Second
	stopWait     = 30 * time.Second
)

type RunState struct {
	PID      int       `json:"pid"`
	CorePID  int       `json:"core_pid,omitempty"`
	Since    time.Time `json:"since,omitzero"`
	Restarts int       `json:"restarts"`
	Waiting  bool      `json:"waiting,omitempty"`
}

type Supervisor struct {
	Program     string
	Config      string
	RestartWait time.Duration
	StopWait    time.Duration
}

var ErrAlreadyRunning = errors.New("pluxy's background service already runs")

func (s *Supervisor) Run(ctx context.Context) error {
	dir := LogsDir(s.Config)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, RunStateFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockRunState(f); err != nil {
		return err
	}
	stopReq, release, err := stopRequests(os.Getpid())
	if err != nil {
		return err
	}
	defer release()
	out := &outputLog{path: filepath.Join(dir, OutputFile)}
	st := RunState{PID: os.Getpid()}
	save := func() { _ = writeRunState(f, st) }
	defer func() {
		st.CorePID, st.Waiting = 0, false
		save()
	}()
	save()
	restartWait, stopWait := orDefault(s.RestartWait, restartWait), orDefault(s.StopWait, stopWait)
	for {
		core, err := s.start(out)
		if err != nil {
			out.note("could not start core: %v; trying again in %s", err, restartWait)
		} else {
			st.CorePID, st.Since, st.Waiting = core.pid, time.Now(), false
			save()
			select {
			case err := <-core.exited:
				out.note("core stopped (%v); starting it again in %s", exitText(err), restartWait)
				st.Restarts++
			case <-ctx.Done():
				core.stop(stopWait)
				return nil
			case <-stopReq:
				core.stop(stopWait)
				return nil
			}
		}
		st.CorePID, st.Waiting = 0, true
		save()
		select {
		case <-time.After(restartWait):
		case <-ctx.Done():
			return nil
		case <-stopReq:
			return nil
		}
	}
}

func lockRunState(f *os.File) error {
	deadline := time.Now().Add(2 * time.Second)
	for {
		ok, err := private.TryLock(f)
		switch {
		case err != nil:
			return err
		case ok:
			return nil
		case time.Now().After(deadline):
			return ErrAlreadyRunning
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

func exitText(err error) string {
	if err == nil {
		return "it exited"
	}
	return err.Error()
}

type runningCore struct {
	pid    int
	exited chan error
	stop   func(wait time.Duration)
}

func (s *Supervisor) start(out *outputLog) (*runningCore, error) {
	cmd := exec.Command(s.Program, "serve", "-config", s.Config)
	cmd.Dir = filepath.Dir(s.Config)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	group := prepareGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	release, err := group.attach(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	exited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		release()
		out.flush()
		exited <- err
	}()
	c := &runningCore{pid: cmd.Process.Pid, exited: exited}
	c.stop = func(wait time.Duration) {
		if group.interrupt(cmd) {
			select {
			case <-exited:
				return
			case <-time.After(wait):
				out.note("core did not stop within %s; ending it", wait)
			}
		} else {
			out.note("core could not be asked to stop; ending it")
		}
		group.kill(cmd)
		<-exited
	}
	return c, nil
}

func writeRunState(f *os.File, st RunState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteAt(append(b, '\n'), 0)
	return err
}

func ReadRunState(dir string) (RunState, bool, error) {
	f, err := private.Open(filepath.Join(dir, RunStateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return RunState{}, false, nil
	}
	if err != nil {
		return RunState{}, false, err
	}
	defer f.Close()
	free, err := private.TryLock(f)
	if err != nil || free {
		return RunState{}, false, err
	}
	var st RunState
	for range 5 {
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return RunState{}, true, err
		}
		b, rerr := bounded.ReadAll(f, 1<<16)
		if rerr != nil {
			return RunState{}, true, rerr
		}
		if err = json.Unmarshal(b, &st); err == nil {
			return st, true, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return RunState{}, true, fmt.Errorf("reading %s: %w", RunStateFile, err)
}

type outputLog struct {
	mu      sync.Mutex
	path    string
	partial []byte
	now     func() time.Time
}

const maxLine = 64 << 10

func (o *outputLog) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.partial = append(o.partial, p...)
	end := bytes.LastIndexByte(o.partial, '\n') + 1
	if end == 0 && len(o.partial) < maxLine {
		return len(p), nil
	}
	if end == 0 {
		end = len(o.partial)
	}
	o.append(o.partial[:end])
	o.partial = append(o.partial[:0], o.partial[end:]...)
	return len(p), nil
}

func (o *outputLog) append(text []byte) {
	stamp := o.stamp()
	var b bytes.Buffer
	for line := range bytes.Lines(text) {
		b.WriteString(stamp)
		b.Write(line)
	}
	if !bytes.HasSuffix(text, []byte("\n")) {
		b.WriteByte('\n')
	}
	if st, err := os.Stat(o.path); err == nil && st.Size() > maxOutput {
		o.keepTail()
	}
	f, err := os.OpenFile(o.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(b.Bytes())
}

func (o *outputLog) keepTail() {
	if tail, err := lastOutput(o.path); err == nil {
		_ = private.WritePath(o.path, tail, private.WriteOptions{Mode: 0o600})
	}
}

func lastOutput(path string) ([]byte, error) {
	f, err := private.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err == nil {
		_, err = f.Seek(max(st.Size()-keptOutput, 0), io.SeekStart)
	}
	var tail []byte
	if err == nil {
		tail, err = bounded.ReadAll(f, keptOutput)
	}
	if err != nil {
		return nil, err
	}
	if i := bytes.IndexByte(tail, '\n'); i >= 0 {
		tail = tail[i+1:]
	}
	return tail, nil
}

type processOutput struct {
	mu   sync.Mutex
	f    *os.File
	path string
}

func ProcessOutput(f *os.File, config string) io.Writer {
	return &processOutput{f: f, path: filepath.Join(LogsDir(config), ProcessFile)}
}

func (o *processOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if st, err := o.f.Stat(); err == nil && st.Mode().IsRegular() && st.Size() > maxOutput {
		o.keepTail(st)
	}
	return o.f.Write(p)
}

// A Windows handle opened for appending lacks the access SetEndOfFile needs:
// https://learn.microsoft.com/windows/win32/api/fileapi/nf-fileapi-setendoffile
func (o *processOutput) keepTail(open os.FileInfo) {
	w, err := os.OpenFile(o.path, os.O_WRONLY, 0)
	if err != nil {
		return
	}
	defer w.Close()
	if st, err := w.Stat(); err != nil || !os.SameFile(open, st) {
		return
	}
	tail, err := lastOutput(o.path)
	if err != nil || w.Truncate(0) != nil {
		return
	}
	_, _ = o.f.Seek(0, io.SeekStart)
	_, _ = o.f.Write(tail)
}

func (o *outputLog) flush() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.partial) > 0 {
		o.append(o.partial)
		o.partial = o.partial[:0]
	}
}

func (o *outputLog) stamp() string {
	now := time.Now
	if o.now != nil {
		now = o.now
	}
	return now().Format("2006-01-02 15:04:05 ")
}

func (o *outputLog) note(format string, args ...any) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.append([]byte("pluxy service: " + strings.TrimRight(fmt.Sprintf(format, args...), "\n") + "\n"))
}

func LastLines(path string, n int) string {
	f, err := private.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const tail = 64 << 10
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		_, _ = f.Seek(st.Size()-tail, io.SeekStart)
	}
	b, _ := bounded.ReadAll(f, tail)
	lines := strings.Split(strings.TrimRight(string(bytes.ToValidUTF8(b, nil)), "\r\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, "\r")
	}
	return strings.Join(lines, "\n")
}
