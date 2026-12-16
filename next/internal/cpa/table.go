package cpa

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
)

const launchdPID = 1

type procEntry struct {
	PID, PPID, UID int
	Started        uint64
}

type processTable interface {
	list() []procEntry
	entry(pid int) (procEntry, bool)
	command(pid int) (exe string, argv []string, ok bool)
	cwd(pid int) (string, bool)
	environ(pid int) []string
}

func tableProcesses(env Env, t processTable) []process {
	var agents []starter
	agentsRead := false
	var out []process
	for _, e := range t.list() {
		if e.PID <= 0 || e.UID != env.UID {
			continue
		}
		p, ok := tableProcess(t, e)
		if !ok {
			continue
		}
		if e.PPID == launchdPID {
			if !agentsRead {
				agents, agentsRead = launchAgentConfigs(env.Home), true
			}
			for _, a := range agents {
				if sameFile(a.config, p.config) {
					p.Unit, p.found = a.name, foundService
					break
				}
			}
		}
		if parent := commandName(t, e.PPID); isEasy(parent) {
			p.App, p.found = parent, foundApp
		}
		out = append(out, p)
	}
	return out
}

func tableProcess(t processTable, e procEntry) (process, bool) {
	exe, argv, ok := t.command(e.PID)
	if !ok || len(argv) == 0 {
		return process{}, false
	}
	name := filepath.Base(argv[0])
	if exe != "" {
		name = filepath.Base(exe)
	}
	if !isProgram(name) {
		return process{}, false
	}
	cwd, haveCwd := t.cwd(e.PID)
	config, ok := configPath(argv[1:], cwd, haveCwd)
	if !ok {
		return process{}, false
	}
	return process{
		Runner: Runner{PID: e.PID, Exe: exe, Args: argv[1:], Cwd: cwd, Started: e.Started},
		config: config,
		found:  foundProcess,
	}, true
}

func commandName(t processTable, pid int) string {
	if pid <= 0 {
		return ""
	}
	exe, argv, ok := t.command(pid)
	switch {
	case !ok:
		return ""
	case exe != "":
		return filepath.Base(exe)
	case len(argv) > 0:
		return filepath.Base(argv[0])
	}
	return ""
}

func tableSame(env Env, t processTable, r *Runner) bool {
	e, ok := t.entry(r.PID)
	if !ok || e.UID != env.UID || r.Started == 0 || e.Started != r.Started {
		return false
	}
	exe, _, ok := t.command(r.PID)
	return ok && exe == r.Exe
}

// Offsets into Darwin's struct kinfo_proc, the same on amd64 and arm64:
// https://github.com/apple-oss-distributions/xnu/blob/main/bsd/sys/sysctl.h
const (
	kinfoProcSize  = 648
	kinfoStartSec  = 0
	kinfoStartUsec = 8
	kinfoPID       = 40
	kinfoUID       = 420
	kinfoPPID      = 560
)

func parseKinfoProcs(b []byte) []procEntry {
	le := binary.LittleEndian
	var out []procEntry
	for off := 0; off+kinfoProcSize <= len(b); off += kinfoProcSize {
		k := b[off : off+kinfoProcSize]
		sec, usec := int64(le.Uint64(k[kinfoStartSec:])), int32(le.Uint32(k[kinfoStartUsec:]))
		var started uint64
		if sec > 0 && usec >= 0 {
			started = uint64(sec)*1_000_000 + uint64(usec)
		}
		out = append(out, procEntry{
			PID:     int(int32(le.Uint32(k[kinfoPID:]))),
			PPID:    int(int32(le.Uint32(k[kinfoPPID:]))),
			UID:     int(le.Uint32(k[kinfoUID:])),
			Started: started,
		})
	}
	return out
}

func parseProcargs(b []byte) (execPath string, argv, env []string, ok bool) {
	if len(b) < 4 {
		return "", nil, nil, false
	}
	argc := int(binary.LittleEndian.Uint32(b))
	rest := b[4:]
	end := bytes.IndexByte(rest, 0)
	if end < 0 || argc <= 0 || argc > len(rest) {
		return "", nil, nil, false
	}
	execPath, rest = string(rest[:end]), bytes.TrimLeft(rest[end:], "\x00")
	for range argc {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return "", nil, nil, false
		}
		argv, rest = append(argv, string(rest[:end])), rest[end+1:]
	}
	for {
		end := bytes.IndexByte(rest, 0)
		if end <= 0 {
			return execPath, argv, env, true
		}
		env, rest = append(env, string(rest[:end])), rest[end+1:]
	}
}

func cString(b []byte) string {
	if end := bytes.IndexByte(b, 0); end >= 0 {
		b = b[:end]
	}
	return string(b)
}
