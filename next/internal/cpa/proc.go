package cpa

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/private"
)

var programNames = map[string]bool{
	"cli-proxy-api":      true,
	"cliproxyapi":        true,
	"cli-proxy-api-plus": true,
	"cliproxyapiplus":    true,
	"cliproxy":           true,
}

func isProgram(base string) bool { return programNames[strings.ToLower(base)] }

func isEasy(name string) bool {
	name = strings.ToLower(name)
	return strings.Contains(name, "easycli") || name == "cpa-gui"
}

type process struct {
	Runner
	config string
	found  string
}

func scanProcesses(env Env) []process {
	if t := env.processTable(); t != nil {
		return tableProcesses(env, t)
	}
	entries, err := os.ReadDir(env.procRoot())
	if err != nil {
		return nil
	}
	var out []process
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		dir := filepath.Join(env.procRoot(), entry.Name())
		if !ownedBy(dir, env.UID) {
			continue
		}
		if p, ok := readProcess(env.procRoot(), pid, dir); ok {
			out = append(out, p)
		}
	}
	return out
}

func readProcess(procRoot string, pid int, dir string) (process, bool) {
	argv := readArgv(dir)
	if len(argv) == 0 {
		return process{}, false
	}
	exe, err := os.Readlink(filepath.Join(dir, "exe"))
	exe = strings.TrimSuffix(exe, " (deleted)")
	name := filepath.Base(argv[0])
	if err == nil {
		name = filepath.Base(exe)
	}
	if !isProgram(name) {
		return process{}, false
	}
	cwd, cwdErr := os.Readlink(filepath.Join(dir, "cwd"))
	config, ok := configPath(argv[1:], cwd, cwdErr == nil)
	if !ok {
		return process{}, false
	}
	p := process{
		Runner: Runner{PID: pid, Exe: exe, Args: argv[1:], Cwd: cwd, Started: startTime(dir)},
		config: config,
		found:  foundProcess,
	}
	if startedBySystemd(procRoot, dir) {
		p.Unit, p.System = cgroupUnit(dir)
	}
	if p.Unit != "" {
		p.found = foundService
	}
	if parent := parentName(procRoot, dir); isEasy(parent) {
		p.App = parent
		p.found = foundApp
	}
	return p, true
}

func readArgv(dir string) []string {
	b, err := private.ReadFile(filepath.Join(dir, "cmdline"))
	if err != nil || len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

func configPath(args []string, cwd string, haveCwd bool) (string, bool) {
	config, _ := configFlag(args)
	switch {
	case config == "":
		if !haveCwd {
			return "", false
		}
		config = filepath.Join(cwd, "config.yaml")
	case !filepath.IsAbs(config):
		if !haveCwd {
			return "", false
		}
		config = filepath.Join(cwd, config)
	}
	return filepath.Clean(config), true
}

func configFlag(args []string) (string, bool) {
	value, found := "", false
	for i := 0; i < len(args); i++ {
		name, ok := strings.CutPrefix(args[i], "--")
		if !ok {
			if name, ok = strings.CutPrefix(args[i], "-"); !ok {
				continue
			}
		}
		name, inline, hasInline := strings.Cut(name, "=")
		if name != "config" {
			continue
		}
		found = true
		switch {
		case hasInline:
			value = inline
		case i+1 < len(args):
			i++
			value = args[i]
		default:
			value = ""
		}
	}
	return value, found
}

func cgroupUnit(dir string) (unit string, system bool) {
	b, err := private.ReadFile(filepath.Join(dir, "cgroup"))
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(b), "\n") {
		path, ok := strings.CutPrefix(line, "0::")
		if !ok {
			continue
		}
		parts := strings.Split(path, "/")
		for i := len(parts) - 1; i >= 0; i-- {
			if strings.HasSuffix(parts[i], ".service") && !strings.HasPrefix(parts[i], "user@") {
				return parts[i], !strings.Contains(path, "/user@")
			}
		}
	}
	return "", false
}

func statFields(dir string) []string {
	b, err := private.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return nil
	}
	s := string(b)
	end := strings.LastIndex(s, ")")
	if end < 0 {
		return nil
	}
	return strings.Fields(s[end+1:])
}

func startTime(dir string) uint64 {
	fields := statFields(dir)
	if len(fields) < 20 {
		return 0
	}
	n, _ := strconv.ParseUint(fields[19], 10, 64)
	return n
}

func Same(env Env, r *Runner) bool {
	if t := env.processTable(); t != nil {
		return tableSame(env, t, r)
	}
	dir := filepath.Join(env.procRoot(), strconv.Itoa(r.PID))
	exe, err := os.Readlink(filepath.Join(dir, "exe"))
	if err != nil || strings.TrimSuffix(exe, " (deleted)") != r.Exe || !ownedBy(dir, env.UID) {
		return false
	}
	return r.Started != 0 && startTime(dir) == r.Started
}

func Environ(env Env, r *Runner) []string {
	if t := env.processTable(); t != nil {
		return t.environ(r.PID)
	}
	b, err := private.ReadFile(filepath.Join(env.procRoot(), strconv.Itoa(r.PID), "environ"))
	if err != nil || len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

func startedBySystemd(procRoot, dir string) bool {
	for range 2 {
		ppid := parentPID(dir)
		if ppid == 1 {
			return true
		}
		switch parentName(procRoot, dir) {
		case "systemd", "init":
			return true
		case "sh", "bash", "dash", "zsh":
			dir = filepath.Join(procRoot, strconv.Itoa(ppid))
		default:
			return false
		}
	}
	return false
}

func parentPID(dir string) int {
	fields := statFields(dir)
	if len(fields) < 2 {
		return 0
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil || ppid <= 0 {
		return 0
	}
	return ppid
}

func parentName(procRoot, dir string) string {
	ppid := parentPID(dir)
	if ppid == 0 {
		return ""
	}
	parent := filepath.Join(procRoot, strconv.Itoa(ppid))
	if exe, err := os.Readlink(filepath.Join(parent, "exe")); err == nil {
		return filepath.Base(strings.TrimSuffix(exe, " (deleted)"))
	}
	if argv := readArgv(parent); len(argv) > 0 {
		return filepath.Base(argv[0])
	}
	return ""
}
